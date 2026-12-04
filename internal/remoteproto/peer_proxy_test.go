package remoteproto

import (
	"net/http"
	"testing"
)

func TestPeerWebSocketRoutesAndHeaderForwarding(t *testing.T) {
	allowed := []string{
		"agents/ag-1/terminal",
		"/peer/v1/agents/ag-1/terminal",
		"ports/3000/connect",
		"/peer/v1/ports/5173/connect",
		"preview/connect",
		"/peer/v1/preview/connect",
	}
	for _, p := range allowed {
		if !peerWebSocketRoute(p) {
			t.Errorf("expected peerWebSocketRoute(%q) = true", p)
		}
	}

	blocked := []string{
		"overview",
		"ports/3000",
		"ports//connect",
		"preview/other",
		"transfer/read",
	}
	for _, p := range blocked {
		if peerWebSocketRoute(p) {
			t.Errorf("expected peerWebSocketRoute(%q) = false", p)
		}
	}

	src := http.Header{}
	src.Set("Upgrade", "websocket")
	src.Set("Connection", "Upgrade")
	src.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	src.Set("Sec-WebSocket-Version", "13")
	src.Set("Cookie", "session=secret")

	dst := http.Header{}
	CopyPeerRequest(dst, src, "ports/3000/connect")
	if dst.Get("Upgrade") != "websocket" || dst.Get("Sec-WebSocket-Key") == "" {
		t.Fatalf("expected websocket upgrade headers forwarded on ports/3000/connect, got %v", dst)
	}
	if dst.Get("Cookie") != "" {
		t.Fatalf("expected Cookie stripped across peer boundary, got %q", dst.Get("Cookie"))
	}
}

