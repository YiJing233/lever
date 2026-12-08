package browseruse

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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

func TestPerTabOwnerIsolationAndIdleEviction(t *testing.T) {
	mgr := New(filepath.Join(t.TempDir(), "profile"), nil, nil)
	defer mgr.Close()

	_, epochB0 := mgr.TabOwnerSnapshot("tab-b")
	ownerA, epochA1, err := mgr.SetTabOwner("tab-a", OwnerHuman)
	if err != nil || ownerA != OwnerHuman || epochA1 == 0 {
		t.Fatalf("SetTabOwner(tab-a, human) = (%q, %d, %v)", ownerA, epochA1, err)
	}
	ownerB, epochB1 := mgr.TabOwnerSnapshot("tab-b")
	if ownerB != OwnerAgent || epochB1 != epochB0 {
		t.Fatalf("taking over tab-a leaked to tab-b: (%q, %d) want (%q, %d)", ownerB, epochB1, OwnerAgent, epochB0)
	}

	// Eviction skips human-owned, live-streamed, and active-session tabs, picking oldest LRU idle tab.
	mgr.SetSessionActiveFunc(func(sessionID string) bool { return sessionID == "sess-active" })
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	mgr.mu.Lock()
	mgr.tabStreams["tab-stream"] = 1
	mgr.sessionTabs["sess-active"] = "tab-active"
	mgr.sessionTabs["sess-idle-old"] = "tab-idle-old"
	mgr.sessionTabs["sess-idle-new"] = "tab-idle-new"
	mgr.tabLastUsed["tab-a"] = base.Add(1 * time.Second)        // human-owned
	mgr.tabLastUsed["tab-stream"] = base.Add(2 * time.Second)   // live-streamed
	mgr.tabLastUsed["tab-active"] = base.Add(3 * time.Second)   // active session
	mgr.tabLastUsed["tab-idle-old"] = base.Add(4 * time.Second) // oldest evictable
	mgr.tabLastUsed["tab-idle-new"] = base.Add(5 * time.Second) // newer evictable
	mgr.mu.Unlock()

	targets := []pageTarget{
		{ID: "tab-a", Type: "page"},
		{ID: "tab-stream", Type: "page"},
		{ID: "tab-active", Type: "page"},
		{ID: "tab-idle-new", Type: "page"},
		{ID: "tab-idle-old", Type: "page"},
	}
	victim, ok := mgr.pickIdleTabForEviction(targets)
	if !ok || victim != "tab-idle-old" {
		t.Fatalf("pickIdleTabForEviction = (%q, %v), want (%q, true)", victim, ok, "tab-idle-old")
	}

	// When every tab is protected, eviction refuses cleanly.
	if victim, ok := mgr.pickIdleTabForEviction(targets[:3]); ok {
		t.Fatalf("expected no evictable tab among protected targets, got %q", victim)
	}
}

func TestReadTextSelectorReloadPasswordMaskAndHumanSkip(t *testing.T) {
	if workspace.FindHeadlessBrowser() == "" {
		t.Skip("no local Chrome/Chromium installed")
	}
	var hits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		n := hits.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html>
<html>
<head><title>Pipeline #%d</title></head>
<body>
  <div class="stage">Build: passed</div>
  <div class="stage">Deploy: attempt %d</div>
  <input type="password" value="super-secret-99" />
</body>
</html>`, n, n)
	}))
	defer ts.Close()

	mgr := New(filepath.Join(t.TempDir(), "profile"), nil, nil)
	defer mgr.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	// NoLaunch returns ErrBrowserNotRunning before Chrome starts.
	if _, err := mgr.ReadText(ctx, ReadTextOptions{SessionID: "s-watch", NoLaunch: true}); !errors.Is(err, ErrBrowserNotRunning) {
		t.Fatalf("ReadText(NoLaunch) err = %v, want ErrBrowserNotRunning", err)
	}

	// Opens URL on blank session tab and joins all matching selector nodes.
	first, err := mgr.ReadText(ctx, ReadTextOptions{
		SessionID: "s-watch",
		URL:       ts.URL + "/",
		Selector:  ".stage",
	})
	if err != nil {
		t.Fatalf("initial ReadText: %v", err)
	}
	if !first.SelectorMatched || !strings.Contains(first.Text, "Build: passed") || !strings.Contains(first.Text, "Deploy: attempt 1") {
		t.Fatalf("unexpected initial ReadText: %+v", first)
	}

	// Body read never leaks password input values.
	bodyRes, err := mgr.ReadText(ctx, ReadTextOptions{SessionID: "s-watch"})
	if err != nil {
		t.Fatalf("body ReadText: %v", err)
	}
	if strings.Contains(bodyRes.Text, "super-secret-99") {
		t.Fatalf("password input value leaked into ReadText: %q", bodyRes.Text)
	}

	// Reload picks up updated page state.
	reloaded, err := mgr.ReadText(ctx, ReadTextOptions{
		SessionID: "s-watch",
		Selector:  ".stage",
		Reload:    true,
	})
	if err != nil {
		t.Fatalf("reload ReadText: %v", err)
	}
	if !strings.Contains(reloaded.Text, "Deploy: attempt 2") {
		t.Fatalf("expected reloaded text attempt 2, got %+v", reloaded)
	}

	// Missing selector reports SelectorMatched=false; invalid selector errors.
	miss, err := mgr.ReadText(ctx, ReadTextOptions{SessionID: "s-watch", Selector: "#does-not-exist"})
	if err != nil || miss.SelectorMatched {
		t.Fatalf("missing selector = (%+v, %v), want matched=false nil err", miss, err)
	}
	if _, err := mgr.ReadText(ctx, ReadTextOptions{SessionID: "s-watch", Selector: "[["}); err == nil {
		t.Fatal("expected error for invalid CSS selector")
	}

	// Human takeover skips reload and reports HumanControlled=true without hitting the server.
	hitsBefore := hits.Load()
	if _, _, err := mgr.SetTabOwner(first.TabID, OwnerHuman); err != nil {
		t.Fatalf("SetTabOwner: %v", err)
	}
	skipped, err := mgr.ReadText(ctx, ReadTextOptions{SessionID: "s-watch", Reload: true})
	if err != nil || !skipped.HumanControlled {
		t.Fatalf("human ReadText = (%+v, %v), want HumanControlled=true", skipped, err)
	}
	if got := hits.Load(); got != hitsBefore {
		t.Fatalf("ReadText reloaded human-owned tab: hits=%d want=%d", got, hitsBefore)
	}
}

func TestParseKeyChordAndViewportPreset(t *testing.T) {
	k, mods := parseKeyChord("Cmd+Shift+k")
	if k != "k" || mods != (4|8) {
		t.Fatalf("parseKeyChord(Cmd+Shift+k) = (%q, %d), want (k, %d)", k, mods, 4|8)
	}
	k2, mods2 := parseKeyChord("Control+Alt+ArrowLeft")
	if k2 != "ArrowLeft" || mods2 != (2|1) {
		t.Fatalf("parseKeyChord(Control+Alt+ArrowLeft) = (%q, %d)", k2, mods2)
	}
	vp, err := resolveViewportSpec("mobile", 0, 0, nil)
	if err != nil || vp.Width != 390 || vp.Height != 844 || !vp.Mobile {
		t.Fatalf("resolveViewportSpec(mobile) = (%+v, %v)", vp, err)
	}
	if _, err := resolveViewportSpec("unknown", 0, 0, nil); err == nil {
		t.Fatal("expected error for unknown preset")
	}
}

func TestBrowserUseP0AXTreeIframesActionsNetworkDownloadsAndAnnotations(t *testing.T) {
	if workspace.FindHeadlessBrowser() == "" {
		t.Skip("no local Chrome/Chromium installed")
	}

	// Cross-origin server to test genuine OOPIF iframe penetration.
	crossSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html>
<html><body style="margin:0;padding:8px;">
  <input id="oopif-input" aria-label="Cross Input" type="text" />
  <button id="oopif-btn" type="button" onclick="this.textContent='Cross Done:' + document.getElementById('oopif-input').value">Cross Submit</button>
  <div id="oopif-out">idle</div>
</body></html>`)
	}))
	defer crossSrv.Close()

	crossURL := strings.Replace(crossSrv.URL, "127.0.0.1", "localhost", 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/same-frame", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html>
<html><body style="margin:0;padding:8px;">
  <button id="same-btn" type="button" onclick="window.parent.document.getElementById('iframe-log').textContent='same-clicked'">Same Frame Button</button>
</body></html>`)
	})
	mux.HandleFunc("/popup", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><title>Popup Target</title></head><body><h1>Popup Opened</h1></body></html>`)
	})
	mux.HandleFunc("/api/ok", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true}`)
	})
	mux.HandleFunc("/api/fail", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	mux.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Content-Disposition", `attachment; filename="lever-report.txt"`)
		fmt.Fprint(w, "downloaded payload ok")
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html>
<html>
<head><meta name="viewport" content="width=device-width, initial-scale=1" /><title>P0 Feature Bench</title></head>
<body style="margin:12px;font-family:sans-serif;">
  <div role="dialog" aria-label="Confirm Box">
    <button id="dlg-btn" type="button" onclick="const v = prompt('Enter code'); document.getElementById('prompt-out').textContent = String(v);">Ask Prompt</button>
    <span id="prompt-out"></span>
  </div>

  <div id="hover-target" role="button" tabindex="0" style="display:inline-block;padding:6px;border:1px solid #888;"
       onmouseenter="document.getElementById('evt-log').textContent+='hover;'"
       ondblclick="document.getElementById('evt-log').textContent+='dbl;'"
       oncontextmenu="event.preventDefault();document.getElementById('evt-log').textContent+='rclick;'">Event Target</div>
  <div id="evt-log"></div>

  <div id="custom-div" style="display:inline-block;padding:6px;cursor:pointer;" onclick="document.getElementById('div-out').textContent='div-clicked'">Custom Div Action</div>
  <div id="div-out"></div>

  <div id="drag-src" role="button" tabindex="0" style="display:inline-block;width:60px;height:30px;background:#ddd;"
       onmousedown="window._dragging=true">Drag Me</div>
  <div id="drag-dst" role="button" tabindex="0" style="display:inline-block;width:60px;height:30px;background:#eee;margin-left:40px;"
       onmouseup="if(window._dragging){window._dragging=false;document.getElementById('drag-out').textContent='dropped';}">Drop Here</div>
  <div id="drag-out"></div>

  <input id="file-up" type="file" style="opacity:0;width:1px;height:1px;" onchange="document.getElementById('file-out').textContent=this.files[0]?this.files[0].name:'none'" />
  <div id="file-out"></div>

  <input id="key-box" aria-label="Shortcut Box" type="text" onkeydown="if(event.ctrlKey && event.key.toLowerCase()==='k'){event.preventDefault();this.value='ctrl-k';}" />

  <a id="dl-link" href="/download" download="lever-report.txt">Download Report</a>
  <a id="pop-link" href="/popup" target="_blank">Open Popup</a>

  <div id="hscroll" style="width:120px;height:60px;overflow:auto;white-space:nowrap;border:1px solid #999;">
    <div style="width:800px;height:20px;">Wide content for horizontal scrolling test</div>
  </div>

  <button id="delayed-btn" type="button" onclick="setTimeout(()=>{const d=document.createElement('div');d.id='late-el';d.textContent='ready-now';document.body.appendChild(d);},120)">Spawn Delayed</button>

  <div id="iframe-log"></div>
  <iframe id="f-same" name="SameFrame" src="/same-frame" style="width:240px;height:60px;border:1px solid #ccc;"></iframe>
  <iframe id="f-cross" name="CrossFrame" src="%s/" style="width:260px;height:70px;border:1px solid #ccc;"></iframe>

  <script>
    console.log("p0-debug-log-entry");
    console.error("p0-error-entry");
    fetch("/api/ok");
    fetch("/api/fail");
  </script>
</body>
</html>`, crossURL)
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	mgr := New(filepath.Join(t.TempDir(), "profile"), nil, nil)
	defer mgr.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()

	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "open", URL: ts.URL + "/"}); err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "wait", NetworkIdle: true, WaitMs: 5000}); err != nil {
		t.Fatalf("wait networkIdle: %v", err)
	}

	look, err := mgr.Look(ctx, LookOptions{
		SessionID:      "s1",
		Annotate:       true,
		IncludeNetwork: true,
		IncludeConsole: true,
	})
	if err != nil {
		t.Fatalf("Look: %v", err)
	}
	if len(look.ScreenshotJPEG) < 100 {
		t.Fatalf("expected annotated JPEG screenshot, got %d bytes", len(look.ScreenshotJPEG))
	}
	// Verify annotation overlay was cleaned up immediately.
	ovRes, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "eval", Script: `!!document.getElementById("__lever_ref_annotations")`})
	if err != nil || ovRes.Value != "false" {
		t.Fatalf("annotation overlay remained: val=%q err=%v", ovRes.Value, err)
	}

	// Verify network errors & full network list & console logs.
	foundFail := false
	for _, ne := range look.NetworkErrors {
		if strings.Contains(ne.URL, "/api/fail") && ne.Status == 500 {
			foundFail = true
		}
	}
	if !foundFail {
		t.Fatalf("expected /api/fail 500 in NetworkErrors, got %+v", look.NetworkErrors)
	}
	foundOK := false
	for _, nr := range look.NetworkRequests {
		if strings.Contains(nr.URL, "/api/ok") && nr.Status == 200 {
			foundOK = true
		}
	}
	if !foundOK {
		t.Fatalf("expected /api/ok 200 in NetworkRequests, got %+v", look.NetworkRequests)
	}
	foundDebugLog := false
	for _, l := range look.ConsoleLogs {
		if strings.Contains(l, "p0-debug-log-entry") {
			foundDebugLog = true
		}
	}
	if !foundDebugLog {
		t.Fatalf("expected console.log in ConsoleLogs, got %+v", look.ConsoleLogs)
	}

	refs := map[string]LookElement{}
	for _, el := range look.Elements {
		refs[el.Name] = el
		if el.Type == "file" {
			refs["__file"] = el
		}
	}

	// 1. Verify AX container context on dialog button.
	dlgEl, ok := refs["Ask Prompt"]
	if !ok || !strings.Contains(dlgEl.Context, "Confirm Box") {
		t.Fatalf("expected Ask Prompt inside Confirm Box dialog context, got %+v (all: %+v)", dlgEl, look.Elements)
	}

	// 2. Dialog arming + accept with prompt text.
	accept := true
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "dialog", Accept: &accept, Text: "confirmed-42"}); err != nil {
		t.Fatalf("arm dialog: %v", err)
	}
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "click", Ref: dlgEl.Ref}); err != nil {
		t.Fatalf("click Ask Prompt: %v", err)
	}
	if res, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "eval", Script: `document.getElementById("prompt-out").textContent`}); err != nil || res.Value != "confirmed-42" {
		t.Fatalf("prompt output = %q (err=%v), want confirmed-42", res.Value, err)
	}

	// 3. Hover, dblclick, right_click.
	evtEl, ok := refs["Event Target"]
	if !ok {
		t.Fatalf("missing Event Target in %+v", look.Elements)
	}
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "hover", Ref: evtEl.Ref}); err != nil {
		t.Fatalf("hover: %v", err)
	}
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "dblclick", Ref: evtEl.Ref}); err != nil {
		t.Fatalf("dblclick: %v", err)
	}
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "right_click", Ref: evtEl.Ref}); err != nil {
		t.Fatalf("right_click: %v", err)
	}
	evtLog, _ := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "eval", Script: `document.getElementById("evt-log").textContent`})
	if !strings.Contains(evtLog.Value, "hover;") || !strings.Contains(evtLog.Value, "dbl;") || !strings.Contains(evtLog.Value, "rclick;") {
		t.Fatalf("event log = %q, want hover; + dbl; + rclick;", evtLog.Value)
	}

	// 4. Non-semantic clickable div discovery & click.
	divEl, ok := refs["Custom Div Action"]
	if !ok {
		t.Fatalf("missing Custom Div Action in %+v", look.Elements)
	}
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "click", Ref: divEl.Ref}); err != nil {
		t.Fatalf("click custom div: %v", err)
	}
	if res, _ := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "eval", Script: `document.getElementById("div-out").textContent`}); res.Value != "div-clicked" {
		t.Fatalf("custom div out = %q, want div-clicked", res.Value)
	}

	// 5. Drag between two refs.
	dragSrc, ok1 := refs["Drag Me"]
	dragDst, ok2 := refs["Drop Here"]
	if !ok1 || !ok2 {
		t.Fatalf("missing drag refs in %+v", look.Elements)
	}
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "drag", Ref: dragSrc.Ref, TargetRef: dragDst.Ref}); err != nil {
		t.Fatalf("drag: %v", err)
	}
	if res, _ := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "eval", Script: `document.getElementById("drag-out").textContent`}); res.Value != "dropped" {
		t.Fatalf("drag out = %q, want dropped", res.Value)
	}

	// 6. Hidden <input type="file"> upload.
	fileEl, ok := refs["__file"]
	if !ok {
		t.Fatalf("missing file input ref in %+v", look.Elements)
	}
	samplePath := filepath.Join(t.TempDir(), "hello.txt")
	if err := os.WriteFile(samplePath, []byte("file-body"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "upload", Ref: fileEl.Ref, Files: []string{samplePath}}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	if res, _ := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "eval", Script: `document.getElementById("file-out").textContent`}); res.Value != "hello.txt" {
		t.Fatalf("upload file-out = %q, want hello.txt", res.Value)
	}

	// 7. Modifier key chord (Control+k).
	keyEl, ok := refs["Shortcut Box"]
	if !ok {
		t.Fatalf("missing Shortcut Box in %+v", look.Elements)
	}
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "click", Ref: keyEl.Ref}); err != nil {
		t.Fatalf("click Shortcut Box: %v", err)
	}
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "press", Key: "Control+k"}); err != nil {
		t.Fatalf("press Control+k: %v", err)
	}
	if res, _ := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "eval", Script: `document.getElementById("key-box").value`}); res.Value != "ctrl-k" {
		t.Fatalf("shortcut box value = %q, want ctrl-k", res.Value)
	}

	// 8. Same-origin iframe AND cross-origin OOPIF click/fill!
	sameBtn, ok := refs["Same Frame Button"]
	if !ok || sameBtn.Frame == "" {
		t.Fatalf("missing Same Frame Button with Frame label in %+v", look.Elements)
	}
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "click", Ref: sameBtn.Ref}); err != nil {
		t.Fatalf("click same-origin iframe button: %v", err)
	}
	if res, _ := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "eval", Script: `document.getElementById("iframe-log").textContent`}); res.Value != "same-clicked" {
		t.Fatalf("same-origin iframe click result = %q, want same-clicked", res.Value)
	}

	crossIn, okIn := refs["Cross Input"]
	crossBtn, okBtn := refs["Cross Submit"]
	if !okIn || !okBtn {
		t.Fatalf("missing cross-origin OOPIF elements (okIn=%v okBtn=%v) in %+v", okIn, okBtn, look.Elements)
	}
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "fill", Ref: crossIn.Ref, Text: "hello-oopif"}); err != nil {
		t.Fatalf("fill OOPIF input: %v", err)
	}
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "click", Ref: crossBtn.Ref}); err != nil {
		t.Fatalf("click OOPIF button: %v", err)
	}
	// Verify the OOPIF click really executed inside the cross-origin frame!
	crossCheck, err := mgr.Look(ctx, LookOptions{SessionID: "s1"})
	if err != nil {
		t.Fatalf("Look after OOPIF click: %v", err)
	}
	foundOOPIFClick := false
	for _, el := range crossCheck.Elements {
		refs[el.Name] = el
		if el.Name == "Cross Done:hello-oopif" {
			foundOOPIFClick = true
		}
	}
	if !foundOOPIFClick {
		t.Fatalf("expected OOPIF button label 'Cross Done:hello-oopif' after OOPIF fill+click, got %+v", crossCheck.Elements)
	}

	// 8b. Horizontal scroll targeted at a scrollable element via x/y coordinates.
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "eval", Script: `(() => { const r = document.getElementById("hscroll").getBoundingClientRect(); window.__hx = r.left + 20; window.__hy = r.top + 20; return "ok"; })()`}); err != nil {
		t.Fatalf("prep hscroll: %v", err)
	}
	hxRaw, _ := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "eval", Script: `String(window.__hx)`})
	hyRaw, _ := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "eval", Script: `String(window.__hy)`})
	var hx, hy float64
	fmt.Sscanf(hxRaw.Value, "%f", &hx)
	fmt.Sscanf(hyRaw.Value, "%f", &hy)
	dx := 200.0
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "scroll", X: &hx, Y: &hy, DeltaX: &dx}); err != nil {
		t.Fatalf("horizontal scroll: %v", err)
	}
	if slRes, _ := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "eval", Script: `String(document.getElementById("hscroll").scrollLeft > 0)`}); slRes.Value != "true" {
		t.Fatalf("expected #hscroll.scrollLeft > 0 after horizontal scroll, got %q", slRes.Value)
	}

	// 9. Wait for selector.
	spawnBtn := refs["Spawn Delayed"]
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "click", Ref: spawnBtn.Ref}); err != nil {
		t.Fatalf("click Spawn Delayed: %v", err)
	}
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "wait", Selector: "#late-el", WaitMs: 3000}); err != nil {
		t.Fatalf("wait selector #late-el: %v", err)
	}

	// 10. Download tracking.
	dlEl := refs["Download Report"]
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "click", Ref: dlEl.Ref}); err != nil {
		t.Fatalf("click Download Report: %v", err)
	}
	sleepCtx(ctx, 500*time.Millisecond)
	lookAfterDL, err := mgr.Look(ctx, LookOptions{SessionID: "s1"})
	if err != nil {
		t.Fatalf("Look after download: %v", err)
	}
	foundDL := false
	for _, d := range lookAfterDL.Downloads {
		if d.Filename == "lever-report.txt" && d.State == "completed" {
			foundDL = true
		}
	}
	if !foundDL {
		t.Fatalf("expected completed download lever-report.txt, got %+v", lookAfterDL.Downloads)
	}

	// 11. Popup / target="_blank" detection.
	var popRef string
	for _, el := range lookAfterDL.Elements {
		if el.Name == "Open Popup" {
			popRef = el.Ref
			break
		}
	}
	popRes, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "click", Ref: popRef})
	if err != nil {
		t.Fatalf("click Open Popup: %v", err)
	}
	if popRes.OpenedTabID == "" {
		t.Fatalf("expected OpenedTabID for target=_blank popup, got %+v", popRes)
	}

	// 12. Resize viewport preset to mobile.
	resVP, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "resize", Preset: "mobile"})
	if err != nil || resVP.Viewport == nil || resVP.Viewport.Width != 390 || !resVP.Viewport.Mobile {
		t.Fatalf("resize mobile = (%+v, %v)", resVP, err)
	}
	if wRes, _ := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "eval", Script: `String(window.innerWidth)`}); wRes.Value != "390" {
		t.Fatalf("window.innerWidth after resize = %q, want 390", wRes.Value)
	}

	// 13. Wait for URL substring.
	if _, err := mgr.Act(ctx, ActOptions{SessionID: "s1", Action: "wait", URL: "127.0.0.1", WaitMs: 2000}); err != nil {
		t.Fatalf("wait url: %v", err)
	}

	// 14. Stream protocol enhancements: screenshot (in agent watch mode) and resize (in human mode).
	if _, _, err := mgr.SetTabOwner(look.TabID, OwnerHuman); err != nil {
		t.Fatalf("SetTabOwner(human): %v", err)
	}
	streamSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer ws.CloseNow()
		_ = mgr.ServeStream(r.Context(), ws, look.TabID, 1280, 800)
	}))
	defer streamSrv.Close()
	cws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(streamSrv.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial stream: %v", err)
	}
	defer cws.CloseNow()
	cws.SetReadLimit(16 << 20)

	// Request PNG screenshot and desktop resize over the live stream.
	if err := cws.Write(ctx, websocket.MessageText, []byte(`{"type":"screenshot"}`)); err != nil {
		t.Fatalf("write screenshot msg: %v", err)
	}
	if err := cws.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","width":1280,"height":800,"mobile":false}`)); err != nil {
		t.Fatalf("write resize msg: %v", err)
	}
	gotShot := false
	gotResized := false
	readCtx, readCancel := context.WithTimeout(ctx, 10*time.Second)
	defer readCancel()
	for !gotShot || !gotResized {
		typ, data, err := cws.Read(readCtx)
		if err != nil {
			t.Fatalf("stream read failed (gotShot=%v gotResized=%v): %v", gotShot, gotResized, err)
		}
		if typ != websocket.MessageText {
			continue
		}
		s := string(data)
		if strings.Contains(s, `"type":"screenshot"`) && strings.Contains(s, `data:image/png;base64,`) {
			gotShot = true
		}
		if strings.Contains(s, `"type":"location"`) && strings.Contains(s, `"width":1280`) {
			gotResized = true
		}
	}
}
