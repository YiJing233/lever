package browseruse

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"lever/internal/workspace"
)

func TestValidateURL(t *testing.T) {
	allowed := []struct {
		raw        string
		allowBlank bool
		want       string
	}{
		{"https://example.com/path?q=1", false, "https://example.com/path?q=1"},
		{"http://127.0.0.1:3000/app", false, "http://127.0.0.1:3000/app"},
		{"http://localhost:5173/", false, "http://localhost:5173/"},
		{"about:blank", true, "about:blank"},
	}
	for _, tc := range allowed {
		got, err := ValidateURL(tc.raw, tc.allowBlank, 9999, 10001)
		if err != nil {
			t.Errorf("ValidateURL(%q) unexpected error: %v", tc.raw, err)
		}
		if got != tc.want {
			t.Errorf("ValidateURL(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	blocked := []struct {
		raw        string
		allowBlank bool
	}{
		{"", false},
		{"about:blank", false},
		{"file:///etc/passwd", false},
		{"chrome://settings", false},
		{"javascript:alert(1)", false},
		{"data:text/html,<h1>x</h1>", false},
		{"https://user:pass@example.com/", false},
		{"http://127.0.0.1:9999/api/overview", false},
		{"http://localhost:9999/api/overview", false},
		{"http://[::1]:10001/json/list", false},
	}
	for _, tc := range blocked {
		if got, err := ValidateURL(tc.raw, tc.allowBlank, 9999, 10001); err == nil {
			t.Errorf("ValidateURL(%q) expected error, got %q", tc.raw, got)
		}
	}
}

func TestOwnerTakeoverEpochBumps(t *testing.T) {
	mgr := New(filepath.Join(t.TempDir(), "profile"), nil, nil)
	defer mgr.Close()

	owner, epoch0 := mgr.OwnerSnapshot()
	if owner != OwnerAgent {
		t.Fatalf("initial owner = %q, want %q", owner, OwnerAgent)
	}
	if _, _, err := mgr.SetOwner("bogus"); err == nil {
		t.Fatalf("expected error for invalid owner")
	}
	gotOwner, epoch1, err := mgr.SetOwner(OwnerHuman)
	if err != nil || gotOwner != OwnerHuman || epoch1 <= epoch0 {
		t.Fatalf("SetOwner(human) = (%q, %d, %v), want (%q, >%d, nil)", gotOwner, epoch1, err, OwnerHuman, epoch0)
	}
	// Re-setting the same owner keeps epoch unchanged.
	gotSame, epochSame, err := mgr.SetOwner(OwnerHuman)
	if err != nil || gotSame != OwnerHuman || epochSame != epoch1 {
		t.Fatalf("idempotent SetOwner(human) = (%q, %d, %v), want (%q, %d, nil)", gotSame, epochSame, err, OwnerHuman, epoch1)
	}
	gotBack, epoch2, err := mgr.SetOwner(OwnerAgent)
	if err != nil || gotBack != OwnerAgent || epoch2 <= epoch1 {
		t.Fatalf("SetOwner(agent) = (%q, %d, %v), want (%q, >%d, nil)", gotBack, epoch2, err, OwnerAgent, epoch1)
	}
}

func TestSharedBrowserLiveLifecycleCookiesMaskingTakeoverAndStream(t *testing.T) {
	if workspace.FindHeadlessBrowser() == "" {
		t.Skip("no local Chrome/Chromium installed")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		cookieVal := "none"
		if c, err := r.Cookie("lever_demo"); err == nil {
			cookieVal = c.Value
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html>
<html>
<head><title>Lever Demo Page</title></head>
<body>
  <h1 id="heading">Hello Shared Browser</h1>
  <div id="cookie-val">cookie=%s</div>
  <label for="user">Username</label>
  <input id="user" type="text" placeholder="enter name" />
  <label for="pwd">Password</label>
  <input id="pwd" type="password" value="top-secret-password-42" />
  <label for="role">Role</label>
  <select id="role">
    <option value="viewer">Viewer</option>
    <option value="admin">Admin</option>
  </select>
  <button id="go" type="button" onclick="document.getElementById('result').textContent = document.getElementById('user').value + ':' + document.getElementById('role').value">Submit</button>
  <div id="result"></div>
</body>
</html>`, cookieVal)
	})
	mux.HandleFunc("/set-cookie", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{
			Name:     "lever_demo",
			Value:    "persisted-token-77",
			Path:     "/",
			MaxAge:   3600,
			HttpOnly: false,
		})
		http.Redirect(w, r, "/", http.StatusFound)
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	profileDir := filepath.Join(t.TempDir(), "profile")
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	mgr := New(profileDir, nil, nil)
	defer mgr.Close()

	// Session A opens /set-cookie -> sets persistent cookie and redirects to /.
	openRes, err := mgr.Act(ctx, ActOptions{
		SessionID: "sess-a",
		Action:    "open",
		URL:       ts.URL + "/set-cookie",
	})
	if err != nil {
		t.Fatalf("open failed: %v", err)
	}
	if openRes.TabID == "" {
		t.Fatalf("expected non-empty tabId: %+v", openRes)
	}

	lookA, err := mgr.Look(ctx, LookOptions{
		SessionID:  "sess-a",
		Screenshot: true,
	})
	if err != nil {
		t.Fatalf("Look(sess-a) failed: %v", err)
	}
	if lookA.Title != "Lever Demo Page" {
		t.Fatalf("title = %q, want Lever Demo Page", lookA.Title)
	}
	if len(lookA.ScreenshotJPEG) < 100 {
		t.Fatalf("expected JPEG screenshot bytes, got %d", len(lookA.ScreenshotJPEG))
	}
	if !strings.Contains(lookA.TextExcerpt, "cookie=persisted-token-77") {
		t.Fatalf("expected cookie in text excerpt, got %q", lookA.TextExcerpt)
	}

	var userRef, pwdValue, roleRef, submitRef string
	for _, el := range lookA.Elements {
		if strings.Contains(el.Value, "top-secret-password-42") {
			t.Fatalf("password value leaked in element snapshot: %+v", el)
		}
		switch {
		case el.Name == "Username":
			userRef = el.Ref
		case el.Name == "Password":
			pwdValue = el.Value
		case el.Name == "Role":
			roleRef = el.Ref
		case el.Name == "Submit":
			submitRef = el.Ref
		}
	}
	if pwdValue != "••••" {
		t.Fatalf("password element value = %q, want masked ••••", pwdValue)
	}
	if userRef == "" || roleRef == "" || submitRef == "" {
		t.Fatalf("missing refs in snapshot: %+v", lookA.Elements)
	}

	// Fill, select, and click using discovered refs.
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "sess-a", Action: "fill", Ref: userRef, Text: "alice"}); err != nil {
		t.Fatalf("fill failed: %v", err)
	}
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "sess-a", Action: "select", Ref: roleRef, Value: "admin"}); err != nil {
		t.Fatalf("select failed: %v", err)
	}
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "sess-a", Action: "click", Ref: submitRef}); err != nil {
		t.Fatalf("click failed: %v", err)
	}
	evalRes, err := mgr.Act(ctx, ActOptions{
		SessionID: "sess-a",
		Action:    "eval",
		Script:    `document.getElementById("result").textContent`,
	})
	if err != nil {
		t.Fatalf("eval failed: %v", err)
	}
	if evalRes.Value != "alice:admin" {
		t.Fatalf("eval result = %q, want alice:admin", evalRes.Value)
	}

	// Session B gets its own dedicated tab while sharing the persistent cookie!
	openB, err := mgr.Act(ctx, ActOptions{
		SessionID: "sess-b",
		Action:    "open",
		URL:       ts.URL + "/",
	})
	if err != nil {
		t.Fatalf("open sess-b failed: %v", err)
	}
	if openB.TabID == openRes.TabID {
		t.Fatalf("expected separate tab for sess-b, both got %q", openB.TabID)
	}
	lookB, err := mgr.Look(ctx, LookOptions{SessionID: "sess-b"})
	if err != nil {
		t.Fatalf("Look(sess-b) failed: %v", err)
	}
	if !strings.Contains(lookB.TextExcerpt, "cookie=persisted-token-77") {
		t.Fatalf("expected sess-b to share cookie, got %q", lookB.TextExcerpt)
	}

	// Human takeover blocks Agent Act and bumps epoch so old refs become stale.
	if _, _, err := mgr.SetOwner(OwnerHuman); err != nil {
		t.Fatalf("SetOwner(human) failed: %v", err)
	}
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "sess-a", Action: "click", Ref: submitRef}); !errors.Is(err, ErrHumanControl) {
		t.Fatalf("expected ErrHumanControl while human owns browser, got %v", err)
	}
	if _, _, err := mgr.SetOwner(OwnerAgent); err != nil {
		t.Fatalf("SetOwner(agent) failed: %v", err)
	}
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "sess-a", Action: "click", Ref: submitRef}); err == nil || !strings.Contains(err.Error(), "stale ref") {
		t.Fatalf("expected stale ref error after takeover epoch bump, got %v", err)
	}

	// Live CDP screencast returns at least one binary 0x01 + JPEG frame.
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer ws.CloseNow()
		_ = mgr.ServeStream(r.Context(), ws, openRes.TabID, 640, 400)
	}))
	defer wsSrv.Close()
	wsURL := "ws" + strings.TrimPrefix(wsSrv.URL, "http")
	clientWS, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial stream failed: %v", err)
	}
	gotFrame := false
	readCtx, readCancel := context.WithTimeout(ctx, 10*time.Second)
	for !gotFrame {
		typ, data, err := clientWS.Read(readCtx)
		if err != nil {
			readCancel()
			clientWS.CloseNow()
			t.Fatalf("waiting for binary screencast frame failed: %v", err)
		}
		if typ == websocket.MessageBinary && len(data) > 10 && data[0] == 0x01 {
			gotFrame = true
		}
	}
	readCancel()
	_ = clientWS.Close(websocket.StatusNormalClosure, "done")

	// Restarting a fresh Manager on the same profileDir preserves the cookie!
	mgr.Close()
	mgr2 := New(profileDir, nil, nil)
	defer mgr2.Close()
	if _, err := mgr2.Act(ctx, ActOptions{
		SessionID: "sess-c",
		Action:    "open",
		URL:       ts.URL + "/",
	}); err != nil {
		t.Fatalf("restart open failed: %v", err)
	}
	lookC, err := mgr2.Look(ctx, LookOptions{SessionID: "sess-c"})
	if err != nil {
		t.Fatalf("restart look failed: %v", err)
	}
	if !strings.Contains(lookC.TextExcerpt, "cookie=persisted-token-77") {
		t.Fatalf("expected persistent cookie across restart, got %q", lookC.TextExcerpt)
	}
}
