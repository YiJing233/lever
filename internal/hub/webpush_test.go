package hub

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebPushLifecycleAndEncryption(t *testing.T) {
	h, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err := h.Setup("owner", "a fixture password"); err != nil {
		t.Fatal(err)
	}
	h.allowLoopbackWebPush = true
	var userID string
	if err := h.db.QueryRow("SELECT id FROM users LIMIT 1").Scan(&userID); err != nil {
		t.Fatal(err)
	}

	// Browser login to obtain a session cookie.
	srv := httptest.NewServer(h.Handler(nil))
	defer srv.Close()

	loginBody, _ := json.Marshal(map[string]string{
		"name":     "owner",
		"password": "a fixture password",
	})
	resp, err := http.Post(srv.URL+"/api/login", "application/json", bytes.NewReader(loginBody))
	if err != nil {
		t.Fatal(err)
	}
	cookies := resp.Cookies()
	resp.Body.Close()
	if resp.StatusCode != 200 || len(cookies) == 0 {
		t.Fatalf("login status=%d cookies=%d", resp.StatusCode, len(cookies))
	}

	doJSON := func(method, path string, body any) (*http.Response, []byte) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, srv.URL+path, rdr)
		if err != nil {
			t.Fatal(err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res, out
	}

	// 1. VAPID public key is generated and persisted identically across calls.
	res, out := doJSON("GET", "/api/push/web/vapid-key", nil)
	if res.StatusCode != 200 {
		t.Fatalf("GET vapid-key status=%d body=%s", res.StatusCode, out)
	}
	var vapid1 struct {
		Available bool   `json:"available"`
		PublicKey string `json:"publicKey"`
	}
	if err := json.Unmarshal(out, &vapid1); err != nil || !vapid1.Available || vapid1.PublicKey == "" {
		t.Fatalf("unexpected vapid-key response: %s", out)
	}
	rawPub, err := base64.RawURLEncoding.DecodeString(vapid1.PublicKey)
	if err != nil || len(rawPub) != 65 || rawPub[0] != 0x04 {
		t.Fatalf("invalid uncompressed P-256 public key len=%d", len(rawPub))
	}
	_, out2 := doJSON("GET", "/api/push/web/vapid-key", nil)
	if string(out) != string(out2) {
		t.Fatalf("VAPID key not persisted stably: %s vs %s", out, out2)
	}

	// 2. Register a browser subscription pointing at a mock Web Push endpoint.
	var gotEncoding, gotAuth, gotTTL string
	var gotCiphertext []byte
	pushSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotEncoding = r.Header.Get("Content-Encoding")
		gotAuth = r.Header.Get("Authorization")
		gotTTL = r.Header.Get("TTL")
		gotCiphertext, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
	}))
	defer pushSrv.Close()

	clientPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	authSecret := make([]byte, 16)
	_, _ = rand.Read(authSecret)

	res, out = doJSON("PUT", "/api/push/web", map[string]any{
		"endpoint": pushSrv.URL + "/push/test-sub",
		"keys": map[string]string{
			"p256dh": base64.RawURLEncoding.EncodeToString(clientPriv.PublicKey().Bytes()),
			"auth":   base64.RawURLEncoding.EncodeToString(authSecret),
		},
		"notifyRequests": true,
		"notifyResults":  true,
		"notifyFailures": true,
	})
	if res.StatusCode != 200 {
		t.Fatalf("PUT /api/push/web status=%d body=%s", res.StatusCode, out)
	}

	// 3. GET reflects enabled subscription.
	res, out = doJSON("GET", "/api/push/web", nil)
	if res.StatusCode != 200 || !strings.Contains(string(out), `"enabled":true`) {
		t.Fatalf("GET /api/push/web status=%d body=%s", res.StatusCode, out)
	}

	// 4. Test push encrypts with RFC 8291 aes128gcm and VAPID ES256 header.
	res, out = doJSON("POST", "/api/push/web/test", nil)
	if res.StatusCode != 200 {
		t.Fatalf("POST /api/push/web/test status=%d body=%s", res.StatusCode, out)
	}
	if gotEncoding != "aes128gcm" {
		t.Fatalf("Content-Encoding = %q, want aes128gcm", gotEncoding)
	}
	if !strings.HasPrefix(gotAuth, "vapid t=") || !strings.Contains(gotAuth, ", k="+vapid1.PublicKey) {
		t.Fatalf("Authorization header malformed: %q", gotAuth)
	}
	if gotTTL == "" {
		t.Fatal("missing TTL header")
	}
	// RFC 8291 header: 16B salt + 4B rs + 1B idlen(65) + 65B uncompressed P-256 ephemeral pubkey = 86 bytes + ciphertext.
	if len(gotCiphertext) <= 86 || gotCiphertext[20] != 65 || gotCiphertext[21] != 0x04 {
		t.Fatalf("unexpected aes128gcm body header: len=%d", len(gotCiphertext))
	}

	// 5. Delete subscription cleanly disables Web Push.
	res, out = doJSON("DELETE", "/api/push/web", nil)
	if res.StatusCode != 200 {
		t.Fatalf("DELETE /api/push/web status=%d body=%s", res.StatusCode, out)
	}
	res, out = doJSON("GET", "/api/push/web", nil)
	if res.StatusCode != 200 || !strings.Contains(string(out), `"enabled":false`) {
		t.Fatalf("expected enabled=false after delete, got %s", out)
	}

	// 6. Re-register then verify logout cleans up webpush_subscriptions, and
	// verify SSRF guard blocks loopback/non-HTTPS when allowLoopbackWebPush=false.
	res, _ = doJSON("PUT", "/api/push/web", map[string]any{
		"endpoint": pushSrv.URL + "/push/logout-sub",
		"keys": map[string]string{
			"p256dh": base64.RawURLEncoding.EncodeToString(clientPriv.PublicKey().Bytes()),
			"auth":   base64.RawURLEncoding.EncodeToString(authSecret),
		},
	})
	if res.StatusCode != 200 {
		t.Fatalf("re-register status=%d", res.StatusCode)
	}
	h.allowLoopbackWebPush = false
	for _, badEndpoint := range []string{
		"http://fcm.googleapis.com/fcm/send/abc",
		"https://127.0.0.1:8443/push",
		"https://[::1]:8443/push",
		"https://[fe80::1]:8443/push",
	} {
		badRes, _ := doJSON("PUT", "/api/push/web", map[string]any{
			"endpoint": badEndpoint,
			"keys": map[string]string{
				"p256dh": base64.RawURLEncoding.EncodeToString(clientPriv.PublicKey().Bytes()),
				"auth":   base64.RawURLEncoding.EncodeToString(authSecret),
			},
		})
		if badRes.StatusCode != 400 {
			t.Errorf("expected 400 for SSRF endpoint %q, got %d", badEndpoint, badRes.StatusCode)
		}
	}

	logoutRes, _ := doJSON("POST", "/api/logout", map[string]any{})
	if logoutRes.StatusCode != 200 {
		t.Fatalf("POST /api/logout status=%d", logoutRes.StatusCode)
	}
	var remaining int
	if err := h.db.QueryRow("SELECT count(*) FROM webpush_subscriptions WHERE user_id=?", userID).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("expected 0 webpush_subscriptions after logout, got %d", remaining)
	}
}
