package hub

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"lever/internal/multinode"
	p "lever/internal/remoteproto"
)

func TestSelfSignedHubTLSPinningEndToEnd(t *testing.T) {
	dir := t.TempDir()
	h, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Setup("admin", "very-strong-password-123"); err != nil {
		t.Fatal(err)
	}
	getCert, pin, err := h.SelfSignedTLS()
	if err != nil {
		t.Fatal(err)
	}
	if !p.ValidTLSPin(pin) {
		t.Fatalf("invalid pin: %q", pin)
	}

	// Verify the ECDSA TLS key survives close/reopen and backup/restore with identical SPKI pin.
	snap := filepath.Join(t.TempDir(), "hub.tar.gz")
	if err := Backup(dir, snap); err != nil {
		t.Fatalf("Backup: %v", err)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	restoredDir := t.TempDir()
	if err := Restore(restoredDir, snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	h, err = Open(restoredDir)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	getCert, pin2, err := h.SelfSignedTLS()
	if err != nil {
		t.Fatal(err)
	}
	if pin2 != pin {
		t.Fatalf("pin changed across backup/restore: %q != %q", pin2, pin)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tlsLn := tls.NewListener(ln, &tls.Config{
		MinVersion:     tls.VersionTLS12,
		GetCertificate: getCert,
		NextProtos:     []string{"http/1.1"},
	})
	srv := &http.Server{Handler: h.Handler(nil)}
	go srv.Serve(tlsLn)
	defer srv.Close()
	srvURL := "https://" + ln.Addr().String()

	// IssueTicket must work concurrently while the Hub holds its directory lock.
	code, expires, ticketPin, err := IssueTicket(restoredDir, "admin", p.Workstation)
	if err != nil {
		t.Fatalf("IssueTicket: %v", err)
	}
	if code == "" || expires <= time.Now().Unix() || ticketPin != pin {
		t.Fatalf("unexpected ticket: code=%q expires=%d pin=%q", code, expires, ticketPin)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 1. Standard unpinned Pair MUST fail on self-signed cert.
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pi := p.PairInput{
		Code:     code,
		Identity: p.Identity{ID: p.NewID(), PublicKey: pub},
		Name:     "devbox",
		Platform: "linux",
		Role:     p.Workstation,
	}
	if _, err := p.Pair(ctx, srvURL, pi, priv); err == nil {
		t.Fatal("expected unpinned Pair to reject self-signed Hub certificate")
	}

	// 2. Wrong pin MUST fail before transmitting credentials.
	wrongPin := strings.Repeat("A", 43)
	if wrongPin == pin {
		wrongPin = strings.Repeat("B", 43)
	}
	if _, err := p.PairWithPin(ctx, srvURL, wrongPin, pi, priv); err == nil {
		t.Fatal("expected mismatched pin to reject Hub certificate")
	}

	// 3. Correct pin succeeds and persists TLSPin on Membership.
	st, err := p.PairWithPin(ctx, srvURL, pin, pi, priv)
	if err != nil {
		t.Fatalf("PairWithPin: %v", err)
	}
	if st.Membership.TLSPin != pin {
		t.Fatalf("Membership.TLSPin=%q, want %q", st.Membership.TLSPin, pin)
	}

	// 4. Subsequent HTTP requests and HSTS suppression work as expected.
	req, err := st.Request(ctx, http.MethodGet, "/api/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := st.HTTPClient().Do(req)
	if err != nil {
		t.Fatalf("GET /api/me with pinned client: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("GET /api/me status=%d", resp.StatusCode)
	}
	if hsts := resp.Header.Get("Strict-Transport-Security"); hsts != "" {
		t.Fatalf("self-signed Hub must not set HSTS, got %q", hsts)
	}

	// 5. WebSocket /ws/tunnel dial succeeds using st.TLSConfig().
	wsReq, err := st.Request(ctx, http.MethodGet, "/ws/tunnel", nil)
	if err != nil {
		t.Fatal(err)
	}
	wsURL := "wss" + strings.TrimPrefix(wsReq.URL.String(), "https")
	ws, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPClient: st.HTTPClient(),
		HTTPHeader: wsReq.Header,
	})
	if err != nil {
		t.Fatalf("WebSocket /ws/tunnel with pinned TLS: %v", err)
	}
	_ = ws.Close(websocket.StatusNormalClosure, "")

	// 6. Mobile Accounts.Pair end-to-end with HubPairLinkURL (including &tls=...).
	mobileCode, _, mobilePin, err := IssueTicket(restoredDir, "admin", p.Controller)
	if err != nil {
		t.Fatalf("IssueTicket controller: %v", err)
	}
	var accounts multinode.Accounts
	pairLink := p.HubPairLinkURL(srvURL, mobileCode, mobilePin)
	if err := accounts.Pair(ctx, pairLink, "iPhone", "ios"); err != nil {
		t.Fatalf("Accounts.Pair: %v", err)
	}
	if accounts.ClientState.Membership.TLSPin != pin {
		t.Fatalf("Accounts TLSPin=%q, want %q", accounts.ClientState.Membership.TLSPin, pin)
	}
	var me map[string]any
	if err := accounts.ClientState.Do(ctx, http.MethodGet, "/api/me", nil, &me); err != nil {
		t.Fatalf("mobile /api/me: %v", err)
	}
	if me["tlsPin"] != pin {
		t.Fatalf("/api/me tlsPin=%v, want %q", me["tlsPin"], pin)
	}
}
