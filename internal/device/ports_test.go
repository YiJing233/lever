package device

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/coder/websocket"
)

func TestProbeHTTPPortAndBridge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, "<html><head><title>  Vite Dev App </title></head><body>ok</body></html>")
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}

	probe := ProbeHTTPPort(t.Context(), port)
	if !probe.HTTP {
		t.Fatalf("expected HTTP=true for port %d", port)
	}
	if probe.Title != "Vite Dev App" {
		t.Fatalf("Title = %q, want %q", probe.Title, "Vite Dev App")
	}

	// End-to-end WebSocket <-> Loopback TCP tunnel test.
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	echoPort := ln.Addr().(*net.TCPAddr).Port
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 64)
		n, err := conn.Read(buf)
		if err == nil && n > 0 {
			_, _ = conn.Write(append([]byte("echo:"), buf[:n]...))
		}
	}()

	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer ws.CloseNow()
		_ = BridgeWebSocketToLoopback(r.Context(), ws, echoPort)
	}))
	defer wsSrv.Close()

	wsURL := "ws" + wsSrv.URL[len("http"):]
	ws, _, err := websocket.Dial(t.Context(), wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}
	defer ws.CloseNow()

	if err := ws.Write(t.Context(), websocket.MessageBinary, []byte("ping-tunnel")); err != nil {
		t.Fatalf("ws.Write: %v", err)
	}
	_, got, err := ws.Read(t.Context())
	if err != nil {
		t.Fatalf("ws.Read: %v", err)
	}
	if string(got) != "echo:ping-tunnel" {
		t.Fatalf("tunnel payload = %q, want %q", string(got), "echo:ping-tunnel")
	}
}

func TestReadLaunchConfigs(t *testing.T) {
	root := t.TempDir()
	webDir := filepath.Join(root, "web")
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".lever"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(webDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape-link")); err != nil {
		t.Fatal(err)
	}

	leverJSON := `{
		"configurations": [
			{
				"name": "Web Dev",
				"runtimeExecutable": "pnpm",
				"runtimeArgs": ["run", "dev", "--title", "hello world"],
				"cwd": "${workspaceFolder}/web",
				"port": 5173,
				"env": {"NODE_ENV": "development", "APP_NAME": "my app"}
			},
			{
				"name": "Injected",
				"command": "echo ok\nrm -rf /"
			},
			{
				"name": "EscapeRel",
				"command": "echo bad",
				"cwd": "../outside"
			},
			{
				"name": "EscapeSymlink",
				"command": "echo bad",
				"cwd": "escape-link"
			},
			{
				"name": "BadEnv",
				"command": "echo bad",
				"env": {"BAD;KEY": "1"}
			},
			{
				"name": "PortOnly",
				"port": 9000
			}
		]
	}`
	claudeJSON := `{
		"configurations": [
			{
				"name": "Web Dev",
				"command": "npm run old"
			},
			{
				"name": "API",
				"command": "go run ./cmd/lever",
				"port": 4778
			}
		]
	}`
	if err := os.WriteFile(filepath.Join(root, ".lever", "launch.json"), []byte(leverJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".claude", "launch.json"), []byte(claudeJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	got := readLaunchConfigsForOS([]string{root}, root, "darwin")
	if len(got) != 2 {
		t.Fatalf("got %d launch configs (%+v), want 2", len(got), got)
	}
	if got[0].Name != "Web Dev" || got[0].Port != 5173 || got[0].Cwd != "web" || got[0].Source != ".lever/launch.json" {
		t.Fatalf("unexpected first config: %+v", got[0])
	}
	wantCmd := "cd web && env APP_NAME='my app' NODE_ENV=development pnpm run dev --title 'hello world'"
	if got[0].Command != wantCmd {
		t.Fatalf("got command %q, want %q", got[0].Command, wantCmd)
	}
	if got[1].Name != "API" || got[1].Command != "go run ./cmd/lever" || got[1].Port != 4778 || got[1].Source != ".claude/launch.json" {
		t.Fatalf("unexpected second config: %+v", got[1])
	}

	win := readLaunchConfigsForOS([]string{root}, root, "windows")
	if len(win) != 2 {
		t.Fatalf("got %d windows configs, want 2", len(win))
	}
	wantWin := "Set-Location web; $env:APP_NAME='my app'; $env:NODE_ENV=development; pnpm run dev --title 'hello world'"
	if win[0].Command != wantWin {
		t.Fatalf("got windows command %q, want %q", win[0].Command, wantWin)
	}

	// Port-only entries remain visible to port discovery.
	ports := readLaunchConfigPorts([]string{root})
	foundPortOnly := false
	for _, p := range ports {
		if p.Port == 9000 && p.Title == "PortOnly" {
			foundPortOnly = true
		}
	}
	if !foundPortOnly {
		t.Fatalf("expected PortOnly (9000) in discovered ports: %+v", ports)
	}
}
