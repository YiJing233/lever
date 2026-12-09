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

func TestIsIgnoredPortProcess(t *testing.T) {
	ignored := []string{
		"ControlCenter",
		"rapportd",
		"cupsd",
		"agy",
		"AGY",
		"agy.exe",
		"antigravity",
		"agy_acp_server",
		"agy_acp_server.par",
		"agy_acp_server.exe",
		"agy_acp_server.", // Linux TASK_COMM_LEN 15-char truncation
		"localharness_external",
		"localharness_external.exe",
		"localharness_ex", // Linux TASK_COMM_LEN 15-char truncation
		"claude",
		"claude.exe",
		"codex",
		"dsh",
		"traex",
	}
	for _, proc := range ignored {
		if !isIgnoredPortProcess(proc) {
			t.Errorf("isIgnoredPortProcess(%q) = false, want true", proc)
		}
	}
	kept := []string{
		"",
		"node",
		"Python",
		"vite",
		"go",
		"ruby",
		"lever",
		"Google Chrome",
	}
	for _, proc := range kept {
		if isIgnoredPortProcess(proc) {
			t.Errorf("isIgnoredPortProcess(%q) = true, want false", proc)
		}
	}
}

func TestParseListeningPortsLsof(t *testing.T) {
	raw := "" +
		"p100\n" +
		"clever\n" +
		"f10\n" +
		"n127.0.0.1:4778\n" +
		"f11\n" +
		"n127.0.0.1:54171\n" +
		"p200\n" +
		"cagy\n" +
		"f11\n" +
		"n127.0.0.1:54174\n" +
		"p300\n" +
		"cnode\n" +
		"f12\n" +
		"n127.0.0.1:53905\n"
	got := parseListeningPortsLsof([]byte(raw), 100)
	if len(got) != 2 {
		t.Fatalf("got %d ports (%+v), want 2 (self PID 100 excluded)", len(got), got)
	}
	if got[0].PID != 200 || got[0].Process != "agy" || got[0].Port != 54174 {
		t.Fatalf("unexpected first entry: %+v", got[0])
	}
	if got[1].PID != 300 || got[1].Process != "node" || got[1].Port != 53905 {
		t.Fatalf("unexpected second entry: %+v", got[1])
	}
}

func TestListListeningPortsProcFrom(t *testing.T) {
	procRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(procRoot, "net"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Ports in hex: 4778 = 12AA, 54174 = D39E, 53905 = D291
	tcp := "" +
		"  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
		"   0: 0100007F:12AA 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 10001 1 0\n" +
		"   1: 0100007F:D39E 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 10002 1 0\n" +
		"   2: 0100007F:D291 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 10003 1 0\n"
	if err := os.WriteFile(filepath.Join(procRoot, "net", "tcp"), []byte(tcp), 0o600); err != nil {
		t.Fatal(err)
	}
	addProc := func(pid, comm, inode string) {
		fdDir := filepath.Join(procRoot, pid, "fd")
		if err := os.MkdirAll(fdDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(procRoot, pid, "comm"), []byte(comm+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("socket:["+inode+"]", filepath.Join(fdDir, "3")); err != nil {
			t.Fatal(err)
		}
	}
	addProc("100", "lever", "10001")
	addProc("200", "agy", "10002")
	addProc("300", "node", "10003")

	got := listListeningPortsProcFrom(procRoot, 100)
	if len(got) != 2 {
		t.Fatalf("got %d ports (%+v), want 2 (self PID 100 excluded)", len(got), got)
	}
	if got[0].PID != 200 || got[0].Process != "agy" || got[0].Port != 54174 {
		t.Fatalf("unexpected first entry: %+v", got[0])
	}
	if !isIgnoredPortProcess(got[0].Process) {
		t.Fatalf("expected agy to be ignored")
	}
	if got[1].PID != 300 || got[1].Process != "node" || got[1].Port != 53905 {
		t.Fatalf("unexpected second entry: %+v", got[1])
	}
	if isIgnoredPortProcess(got[1].Process) {
		t.Fatalf("expected node not to be ignored")
	}
}
