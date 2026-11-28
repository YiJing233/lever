package hub

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"

	p "lever/internal/remoteproto"
)

func TestTrustedProxiesUniversalTicketAndMemoryNonce(t *testing.T) {
	h, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err := h.Setup("admin", "strong-admin-password"); err != nil {
		t.Fatal(err)
	}
	h.SetTrustedProxies("127.0.0.1, ::1, 198.51.100.192/26")

	// Verify right-to-left non-trusted X-Forwarded-For extraction.
	r := httptest.NewRequest("POST", "/api/login", nil)
	r.RemoteAddr = "127.0.0.1:45678"
	r.Header.Set("X-Forwarded-For", "198.51.100.9, 203.0.113.42, 198.51.100.211")
	if got, shared := h.clientIP(r); got != "203.0.113.42" || shared {
		t.Fatalf("expected rightmost untrusted client IP 203.0.113.42 (shared=false), got %q (%v)", got, shared)
	}

	// Verify HSTS header on TLS requests.
	tlsReq := httptest.NewRequest("GET", "/healthz", nil)
	tlsReq.TLS = &tls.ConnectionState{}
	tlsRec := httptest.NewRecorder()
	h.Handler(nil).ServeHTTP(tlsRec, tlsReq)
	if tlsRec.Header().Get("Strict-Transport-Security") == "" {
		t.Fatal("missing Strict-Transport-Security header on TLS response")
	}

	server := httptest.NewServer(h.Handler(nil))
	defer server.Close()

	// Exhausting login attempts from one forwarded client IP must not block another client IP behind the same reverse proxy.
	for i := range 13 {
		body, _ := json.Marshal(map[string]string{"name": "nobody", "password": "wrong"})
		req, _ := http.NewRequest("POST", server.URL+"/api/login", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", "203.0.113.77")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if i == 12 && resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("expected 429 on 13th attempt from 203.0.113.77, got %d", resp.StatusCode)
		}
	}

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	loginBody, _ := json.Marshal(map[string]string{"name": "admin", "password": "strong-admin-password"})
	loginReq, _ := http.NewRequest("POST", server.URL+"/api/login", bytes.NewReader(loginBody))
	loginReq.Header.Set("Content-Type", "application/json")
	loginReq.Header.Set("X-Forwarded-For", "198.51.100.88")
	loginResp, err := client.Do(loginReq)
	if err != nil || loginResp.StatusCode != http.StatusOK {
		t.Fatalf("second client behind proxy was blocked: status=%v err=%v", loginResp.StatusCode, err)
	}
	loginResp.Body.Close()

	// Fetch space and issue a default-role ticket (omitting "role" defaults to universal workstation).
	meResp, err := client.Get(server.URL + "/api/me")
	if err != nil {
		t.Fatal(err)
	}
	var me struct{ Spaces []p.Space }
	_ = json.NewDecoder(meResp.Body).Decode(&me)
	meResp.Body.Close()
	spaceID := me.Spaces[0].ID

	tResp, err := client.Post(server.URL+"/api/spaces/"+spaceID+"/tickets", "application/json", bytes.NewReader([]byte(`{}`)))
	if err != nil || tResp.StatusCode != http.StatusOK {
		t.Fatalf("universal ticket creation failed: %v", err)
	}
	var ticket struct{ Code string }
	_ = json.NewDecoder(tResp.Body).Decode(&ticket)
	tResp.Body.Close()

	// Universal default ticket allows pairing a controller (or executor/workstation) cleanly.
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	st, err := p.Pair(t.Context(), server.URL, p.PairInput{
		Identity: p.Identity{ID: p.NewID(), PublicKey: pub},
		Code:     ticket.Code,
		Name:     "iPhone",
		Platform: "ios",
		Role:     p.Controller,
	}, priv)
	if err != nil {
		t.Fatalf("pairing controller with universal ticket failed: %v", err)
	}

	// Authenticated request uses in-memory nonce replay cache and rejects exact replay.
	signedReq, err := st.Request(t.Context(), "GET", "/api/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	res1, err := http.DefaultClient.Do(signedReq)
	if err != nil || res1.StatusCode != http.StatusOK {
		t.Fatalf("first signed request failed: %v", err)
	}
	res1.Body.Close()

	replayReq := signedReq.Clone(t.Context())
	res2, err := http.DefaultClient.Do(replayReq)
	if err != nil {
		t.Fatal(err)
	}
	res2.Body.Close()
	if res2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on replayed signed request, got %d", res2.StatusCode)
	}
}
