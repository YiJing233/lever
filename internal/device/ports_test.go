package device

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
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
