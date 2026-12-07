package remoteproto

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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
	src.Set("Sec-WebSocket-Protocol", "binary")
	src.Set("Cookie", "session=secret")

	dst := http.Header{}
	CopyPeerRequest(dst, src, "ports/3000/connect")
	if dst.Get("Upgrade") != "websocket" || dst.Get("Sec-WebSocket-Key") == "" || dst.Get("Sec-WebSocket-Protocol") != "binary" {
		t.Fatalf("expected websocket upgrade headers forwarded on ports/3000/connect, got %v", dst)
	}
	if dst.Get("Cookie") != "" {
		t.Fatalf("expected Cookie stripped across peer boundary, got %q", dst.Get("Cookie"))
	}
}

func TestCopyPeerHeadersPreservesValidatedTransferMetadata(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	src := http.Header{}
	src.Set("Content-Type", "application/zip")
	src.Set("X-Lever-Kind", "dir")
	src.Set("X-Lever-Name", "bundle")
	src.Set("X-Lever-Sha256", sum)

	dst := http.Header{}
	copyPeerHeaders(dst, src, false)
	if dst.Get("Content-Type") != "application/zip" {
		t.Fatalf("Content-Type = %q, want application/zip", dst.Get("Content-Type"))
	}
	if dst.Get("X-Lever-Kind") != "dir" || dst.Get("X-Lever-Name") != "bundle" || dst.Get("X-Lever-Sha256") != sum {
		t.Fatalf("transfer headers lost: %v", dst)
	}

	// Malformed or path-traversing metadata must be dropped.
	badSrc := http.Header{}
	badSrc.Set("X-Lever-Kind", "symlink")
	badSrc.Set("X-Lever-Name", "../evil")
	badSrc.Set("X-Lever-Sha256", "not-hex")
	badDst := http.Header{}
	copyPeerHeaders(badDst, badSrc, false)
	if badDst.Get("X-Lever-Kind") != "" || badDst.Get("X-Lever-Name") != "" || badDst.Get("X-Lever-Sha256") != "" {
		t.Fatalf("expected invalid transfer metadata stripped, got %v", badDst)
	}
}

func TestProxyPeerHostFileAssetHeaders(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/nodes/n1/host-file?path=%2Ftmp%2Fdemo.html&raw=true", nil)
	w := httptest.NewRecorder()
	ProxyPeer(w, req, "host-file", func(out *http.Request) (*http.Response, error) {
		if out.URL.Path != "/peer/v1/host-file" {
			t.Fatalf("forwarded path = %q, want /peer/v1/host-file", out.URL.Path)
		}
		h := http.Header{}
		h.Set("Content-Type", "text/html")
		h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     h,
			Body:       io.NopCloser(strings.NewReader("<h1>ok</h1>")),
		}, nil
	})
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "text/html" {
		t.Fatalf("unexpected proxied host-file response: %d headers=%v", w.Code, w.Header())
	}
}
