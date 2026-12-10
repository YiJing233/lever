package httpapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"lever/internal/hub"
	"lever/internal/model"
	"lever/internal/remote"
	p "lever/internal/remoteproto"
	"lever/internal/workspace"
)

func TestHubHTMLPreviewEndToEnd(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	codexHome := filepath.Join(home, ".codex-test")
	t.Setenv("CODEX_HOME", codexHome)
	agProfile := filepath.Join(home, ".gemini-test", "antigravity-cli")
	t.Setenv("ANTIGRAVITY_CLI_CONFIG_DIR", agProfile)
	t.Setenv("GEMINI_HOME", filepath.Join(home, ".gemini-test"))

	h, err := hub.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err = h.Setup("owner", "a test-only password"); err != nil {
		t.Fatal(err)
	}
	handler := h.Handler(fstest.MapFS{"hub.html": {Data: []byte("Lever Hub Shell")}})
	server := httptest.NewServer(handler)
	defer server.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	noRedirectClient := &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	reqJSON := func(method, path string, input any, status int, out any) {
		t.Helper()
		b, _ := json.Marshal(input)
		r, _ := http.NewRequest(method, server.URL+path, bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != status {
			t.Fatalf("%s %s: status=%d want=%d body=%s", method, path, resp.StatusCode, status, raw)
		}
		if out != nil {
			if err = json.Unmarshal(raw, out); err != nil {
				t.Fatal(err)
			}
		}
	}

	reqJSON("POST", "/api/login", map[string]string{"name": "owner", "password": "a test-only password"}, http.StatusOK, nil)
	var account struct{ Spaces []p.Space }
	reqJSON("GET", "/api/me", nil, http.StatusOK, &account)
	space := account.Spaces[0].ID

	var ticket struct{ Code string }
	reqJSON("POST", "/api/spaces/"+space+"/tickets", map[string]p.Role{"role": p.Workstation}, http.StatusOK, &ticket)

	f := newFixture(t)
	defer func() { f.s.Remote.Close() }()

	codexAgent := f.agent("codex")
	codexChat := f.chat(codexAgent)
	codexRun := f.send(codexChat.ID, "main", "", "workspace prototype")
	f.wait(codexRun.ID, "completed")

	agAgent := f.acpAgent(model.Provider{ID: "antigravity", Name: "Antigravity"})
	agChat := f.chat(agAgent)
	agRun := f.send(agChat.ID, "main", "", "antigravity prototype")
	f.wait(agRun.ID, "completed")
	agSession := f.waitNative(agRun.SessionID)

	// Create a Topic with a custom working scope (e.g. a Git worktree outside agent.Profile.Scope).
	var topicView model.SessionView
	f.request("POST", "/chats/"+codexChat.ID+"/topics", map[string]string{"sourceRunId": codexRun.ID}, http.StatusOK, &topicView)
	topicID := topicView.Session.ID
	if topicID == "" {
		t.Fatal("expected topic session id")
	}
	topicDir := filepath.Join(home, "topic-worktree")
	if err := os.MkdirAll(filepath.Join(topicDir, "proto"), 0o700); err != nil {
		t.Fatal(err)
	}
	topicDirCanonical, err := workspace.Canonical(topicDir)
	if err != nil {
		t.Fatal(err)
	}
	topicRootsJSON, _ := json.Marshal([]model.Root{{ID: "topic-root", Path: topicDirCanonical}})
	resExec, err := f.a.Store.DB.Exec(
		`UPDATE sessions SET data=json_set(data,'$.primaryRootId','topic-root','$.roots',json(?)) WHERE id=?`,
		string(topicRootsJSON), topicID,
	)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := resExec.RowsAffected(); n != 1 {
		t.Fatalf("expected 1 updated topic session row, got %d", n)
	}
	topicRun := f.send(codexChat.ID, "reply", topicID, "topic prototype")
	if topicRun.SessionID != topicID {
		t.Fatalf("topicRun.SessionID = %q, want %q", topicRun.SessionID, topicID)
	}
	f.wait(topicRun.ID, "completed")

	var sharedScope model.SharedScope
	f.request("POST", "/remote", remote.Management{
		Action: "pair",
		Pair:   remote.PairConfig{Hub: server.URL, Code: ticket.Code, Role: p.Workstation, Name: "Workstation Preview"},
	}, http.StatusOK, &sharedScope)
	ctx := t.Context()
	requireApproval := false
	for _, m := range []remote.Management{
		{Action: "access", Scope: sharedScope, AccessLevel: p.AccessWorkspace, RequireApproval: &requireApproval},
		{Action: "expose_all", Scope: sharedScope, Enabled: true},
	} {
		if _, err := f.s.Remote.Manage(ctx, m); err != nil {
			t.Fatal(err)
		}
	}

	nodeBase := "/api/nodes/" + f.a.Store.DeviceID
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := client.Get(server.URL + nodeBase + "/overview")
		if err == nil {
			var ov p.NodeOverview
			ok := resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&ov) == nil && len(ov.Agents) >= 2
			resp.Body.Close()
			if ok {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for paired node overview on Hub")
		}
		time.Sleep(30 * time.Millisecond)
	}

	do := func(cl *http.Client, targetURL string, headers map[string]string) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, targetURL, nil)
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		res, err := cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		return res, string(body)
	}

	t.Run("Hub serves SPA shell on /view/ standalone viewer routes and 404 on unknown paths", func(t *testing.T) {
		res, body := do(client, server.URL+"/view/nodes/"+f.a.Store.DeviceID+"/runs/"+codexRun.ID+"/preview?kind=html&path=proto/index.html", nil)
		if res.StatusCode != http.StatusOK || body != "Lever Hub Shell" || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") {
			t.Fatalf("/view/ returned status=%d ct=%q body=%q", res.StatusCode, res.Header.Get("Content-Type"), body)
		}
		miss, _ := do(client, server.URL+"/not-a-hub-route", nil)
		if miss.StatusCode != http.StatusNotFound {
			t.Fatalf("unknown route status=%d, want 404", miss.StatusCode)
		}
	})

	t.Run("Workspace multi-file HTML prototype works with Sec-Fetch-Dest and plain-HTTP Accept fallback", func(t *testing.T) {
		protoDir := filepath.Join(f.root, "prototypes", "原型 demo")
		subDir := filepath.Join(protoDir, "sub")
		if err := os.MkdirAll(subDir, 0o700); err != nil {
			t.Fatal(err)
		}
		const indexHTML = `<!doctype html><link rel="stylesheet" href="./shared.css"><script src="./shared.js"></script><a href="./option-a.html">A</a><a href="./sub">Sub</a>`
		const sharedCSS = `body { color: #222; }`
		const sharedJS = `window.__proto = true;`
		const optionHTML = `<!doctype html><h1>Option A</h1>`
		const subIndexHTML = `<!doctype html><h1>Sub Page</h1>`
		for name, content := range map[string]string{
			filepath.Join(protoDir, "index.html"):    indexHTML,
			filepath.Join(protoDir, "shared.css"):    sharedCSS,
			filepath.Join(protoDir, "shared.js"):     sharedJS,
			filepath.Join(protoDir, "option-a.html"): optionHTML,
			filepath.Join(subDir, "index.html"):      subIndexHTML,
		} {
			if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		entryURL := server.URL + nodeBase + "/runs/" + codexRun.ID + "/preview?kind=html&path=" + url.QueryEscape("prototypes/原型 demo/index.html")

		// 1. Standard browser iframe load (Sec-Fetch-Dest: iframe).
		redir, _ := do(noRedirectClient, entryURL, map[string]string{"Sec-Fetch-Dest": "iframe"})
		if redir.StatusCode != http.StatusFound || !strings.HasPrefix(redir.Header.Get("Location"), "preview/fs/w0/") {
			t.Fatalf("iframe redirect failed: status=%d loc=%q", redir.StatusCode, redir.Header.Get("Location"))
		}
		res, body := do(client, entryURL, map[string]string{"Sec-Fetch-Dest": "iframe"})
		if res.StatusCode != http.StatusOK || body != indexHTML || res.Header.Get("Content-Security-Policy") != "" {
			t.Fatalf("iframe HTML failed: status=%d csp=%q body=%q", res.StatusCode, res.Header.Get("Content-Security-Policy"), body)
		}

		// Relative CSS, JS, sibling HTML, and directory redirect ./sub -> sub/ -> sub/index.html.
		for _, tc := range []struct {
			rel, wantCT, wantBody string
		}{
			{"./shared.css", "text/css; charset=utf-8", sharedCSS},
			{"./shared.js", "text/javascript; charset=utf-8", sharedJS},
			{"./option-a.html", "text/html; charset=utf-8", optionHTML},
			{"./sub", "text/html; charset=utf-8", subIndexHTML},
		} {
			u, err := res.Request.URL.Parse(tc.rel)
			if err != nil {
				t.Fatal(err)
			}
			assetRes, assetBody := do(client, u.String(), nil)
			if assetRes.StatusCode != http.StatusOK || assetRes.Header.Get("Content-Type") != tc.wantCT || assetBody != tc.wantBody || assetRes.Header.Get("Content-Security-Policy") != "" {
				t.Fatalf("relative asset %s failed: status=%d ct=%q csp=%q body=%q", tc.rel, assetRes.StatusCode, assetRes.Header.Get("Content-Type"), assetRes.Header.Get("Content-Security-Policy"), assetBody)
			}
		}

		// 2. Plain-HTTP non-localhost browser omits Sec-Fetch-Dest but sends Accept: text/html.
		httpRedir, _ := do(noRedirectClient, entryURL, map[string]string{"Accept": "text/html,application/xhtml+xml,*/*;q=0.8"})
		if httpRedir.StatusCode != http.StatusFound || !strings.HasPrefix(httpRedir.Header.Get("Location"), "preview/fs/w0/") {
			t.Fatalf("plain-HTTP Accept fallback redirect failed: status=%d loc=%q", httpRedir.StatusCode, httpRedir.Header.Get("Location"))
		}

		// 3. Mobile/API binary fetch sends neither Sec-Fetch-Dest nor Accept: text/html -> direct 200 HTML.
		mobileRes, mobileBody := do(noRedirectClient, entryURL, nil)
		if mobileRes.StatusCode != http.StatusOK || mobileBody != indexHTML {
			t.Fatalf("mobile direct HTML fetch failed: status=%d body=%q", mobileRes.StatusCode, mobileBody)
		}
	})

	t.Run("Topic custom scope and ~/ path resolve via Hub runs preview and agent file preview", func(t *testing.T) {
		const topicHTML = `<!doctype html><link rel="stylesheet" href="./style.css"><h1>Topic Worktree</h1>`
		const topicCSS = `h1 { font-weight: 700; }`
		if err := os.WriteFile(filepath.Join(topicDir, "proto", "index.html"), []byte(topicHTML), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(topicDir, "proto", "style.css"), []byte(topicCSS), 0o600); err != nil {
			t.Fatal(err)
		}

		// Run preview using ~/ home-relative path inside topic's custom scope.
		runURL := server.URL + nodeBase + "/runs/" + topicRun.ID + "/preview?kind=html&path=" + url.QueryEscape("~/topic-worktree/proto/index.html")
		res, body := do(client, runURL, map[string]string{"Sec-Fetch-Dest": "iframe"})
		if res.StatusCode != http.StatusOK || body != topicHTML {
			t.Fatalf("topic run ~/ preview failed: status=%d body=%q", res.StatusCode, body)
		}
		cssURL, _ := res.Request.URL.Parse("./style.css")
		cssRes, cssBody := do(client, cssURL.String(), nil)
		if cssRes.StatusCode != http.StatusOK || cssBody != topicCSS {
			t.Fatalf("topic run sibling CSS failed: status=%d body=%q", cssRes.StatusCode, cssBody)
		}

		// Files view HTML preview with sessionId=topicID and empty root (defaults to scope primaryRootId).
		fileURL := server.URL + nodeBase + "/agents/" + codexAgent.ID + "/file?sessionId=" + url.QueryEscape(topicID) + "&path=" + url.QueryEscape("proto/index.html") + "&preview=html"
		fileRes, fileBody := do(client, fileURL, map[string]string{"Sec-Fetch-Dest": "iframe"})
		if fileRes.StatusCode != http.StatusOK || fileBody != topicHTML || !strings.Contains(fileRes.Request.URL.Path, "/file-preview/") {
			t.Fatalf("topic agent file preview failed: status=%d url=%s body=%q", fileRes.StatusCode, fileRes.Request.URL.Path, fileBody)
		}
		fileCSSURL, _ := fileRes.Request.URL.Parse("./style.css")
		fileCSSRes, fileCSSBody := do(client, fileCSSURL.String(), nil)
		if fileCSSRes.StatusCode != http.StatusOK || fileCSSBody != topicCSS {
			t.Fatalf("topic agent file sibling CSS failed: status=%d body=%q", fileCSSRes.StatusCode, fileCSSBody)
		}
	})

	t.Run("Antigravity brain artifact HTML prototype works remotely while blocking credentials and symlinks", func(t *testing.T) {
		convDir := filepath.Join(agProfile, "brain", agSession.NativeID)
		scratchDir := filepath.Join(convDir, "scratch")
		if err := os.MkdirAll(scratchDir, 0o700); err != nil {
			t.Fatal(err)
		}
		const reportHTML = `<!doctype html><link rel="stylesheet" href="./app.css"><img src="./shot.png">`
		const appCSS = `.card { padding: 8px; }`
		reportPath := filepath.Join(scratchDir, "report #1.html")
		if err := os.WriteFile(reportPath, []byte(reportHTML), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(scratchDir, "app.css"), []byte(appCSS), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(scratchDir, "shot.png"), []byte("\x89PNG\r\n\x1a\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		credPath := filepath.Join(agProfile, "settings.json")
		if err := os.WriteFile(credPath, []byte(`{"secret":true}`), 0o600); err != nil {
			t.Fatal(err)
		}
		tokenPath := filepath.Join(agProfile, "antigravity-oauth-token")
		if err := os.WriteFile(tokenPath, []byte("secret-token"), 0o600); err != nil {
			t.Fatal(err)
		}
		outsideHTML := filepath.Join(home, "outside.html")
		if err := os.WriteFile(outsideHTML, []byte("<h1>outside</h1>"), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Symlink(outsideHTML, filepath.Join(scratchDir, "escape.html"))
		_ = os.Symlink(tokenPath, filepath.Join(scratchDir, "token.txt"))

		entryBase := server.URL + nodeBase + "/runs/" + agRun.ID + "/preview?kind=html&path="
		// info=true returns host path for toolbar actions.
		var info struct{ Path string }
		reqJSON("GET", nodeBase+"/runs/"+agRun.ID+"/preview?kind=html&info=true&path="+url.QueryEscape(reportPath), nil, http.StatusOK, &info)
		wantReport, _ := filepath.EvalSymlinks(reportPath)
		if info.Path != wantReport {
			t.Fatalf("antigravity info path = %q, want %q", info.Path, wantReport)
		}

		// Preview HTML + sibling CSS + sibling PNG.
		res, body := do(client, entryBase+url.QueryEscape(reportPath), map[string]string{"Sec-Fetch-Dest": "iframe"})
		if res.StatusCode != http.StatusOK || body != reportHTML || !strings.Contains(res.Request.URL.Path, "/preview/fs/a0/") {
			t.Fatalf("antigravity HTML preview failed: status=%d url=%s body=%q", res.StatusCode, res.Request.URL.Path, body)
		}
		cssURL, _ := res.Request.URL.Parse("./app.css")
		cssRes, cssBody := do(client, cssURL.String(), nil)
		if cssRes.StatusCode != http.StatusOK || cssBody != appCSS {
			t.Fatalf("antigravity sibling CSS failed: status=%d body=%q", cssRes.StatusCode, cssBody)
		}
		imgURL, _ := res.Request.URL.Parse("./shot.png")
		imgRes, imgBody := do(client, imgURL.String(), nil)
		if imgRes.StatusCode != http.StatusOK || imgRes.Header.Get("Content-Type") != "image/png" || len(imgBody) == 0 {
			t.Fatalf("antigravity sibling PNG failed: status=%d ct=%q", imgRes.StatusCode, imgRes.Header.Get("Content-Type"))
		}

		// Credentials, symlinks, and outside HTML must stay blocked.
		credRes, _ := do(client, server.URL+nodeBase+"/host-file?path="+url.QueryEscape(credPath), nil)
		if credRes.StatusCode != http.StatusNotFound && credRes.StatusCode != http.StatusForbidden {
			t.Fatalf("antigravity credential file exposed via host-file: status=%d", credRes.StatusCode)
		}
		tokenLinkURL, _ := res.Request.URL.Parse("./token.txt")
		tokenLinkRes, _ := do(client, tokenLinkURL.String(), nil)
		if tokenLinkRes.StatusCode != http.StatusNotFound && tokenLinkRes.StatusCode != http.StatusForbidden {
			t.Fatalf("antigravity oauth token symlink exposed: status=%d", tokenLinkRes.StatusCode)
		}
		escURL, _ := res.Request.URL.Parse("./escape.html")
		escRes, _ := do(client, escURL.String(), nil)
		if escRes.StatusCode != http.StatusNotFound && escRes.StatusCode != http.StatusForbidden {
			t.Fatalf("antigravity symlink escape status=%d", escRes.StatusCode)
		}
		outsideRes, _ := do(client, entryBase+url.QueryEscape(outsideHTML), map[string]string{"Sec-Fetch-Dest": "iframe"})
		if outsideRes.StatusCode != http.StatusNotFound {
			t.Fatalf("outside HTML file status=%d, want 404", outsideRes.StatusCode)
		}
	})

	t.Run("Codex visualizations work remotely via /visualizations and /runs/{id}/preview", func(t *testing.T) {
		vizDir := filepath.Join(codexHome, "visualizations")
		if err := os.MkdirAll(vizDir, 0o700); err != nil {
			t.Fatal(err)
		}
		const vizHTML = `<!doctype html><link rel="stylesheet" href="./viz.css"><div id="chart">Chart</div>`
		const vizCSS = `#chart { height: 240px; }`
		vizPath := filepath.Join(vizDir, "Chart #1.HTML")
		if err := os.WriteFile(vizPath, []byte(vizHTML), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(vizDir, "viz.css"), []byte(vizCSS), 0o600); err != nil {
			t.Fatal(err)
		}
		largePath := filepath.Join(vizDir, "large.html")
		if err := os.WriteFile(largePath, bytes.Repeat([]byte("a"), workspace.MaxFileBytes+1), 0o600); err != nil {
			t.Fatal(err)
		}

		// 1. Standalone /visualizations endpoint.
		vizURL := server.URL + nodeBase + "/visualizations?path=" + url.QueryEscape(vizPath)
		res, body := do(client, vizURL, map[string]string{"Sec-Fetch-Dest": "iframe"})
		if res.StatusCode != http.StatusOK || !strings.Contains(body, "lever:visualization-height") || !strings.Contains(body, vizHTML) || !strings.Contains(res.Request.URL.Path, "/visualizations/fs/") {
			t.Fatalf("remote /visualizations failed: status=%d url=%s", res.StatusCode, res.Request.URL.Path)
		}
		cssURL, _ := res.Request.URL.Parse("./viz.css")
		cssRes, cssBody := do(client, cssURL.String(), nil)
		if cssRes.StatusCode != http.StatusOK || cssBody != vizCSS || strings.Contains(cssBody, "lever:visualization-height") {
			t.Fatalf("remote visualization sibling CSS failed: status=%d body=%q", cssRes.StatusCode, cssBody)
		}

		// 2. Run-scoped visualization preview.
		runVizURL := server.URL + nodeBase + "/runs/" + codexRun.ID + "/preview?kind=visualization&path=" + url.QueryEscape(vizPath)
		runVizRes, runVizBody := do(client, runVizURL, map[string]string{"Sec-Fetch-Dest": "iframe"})
		if runVizRes.StatusCode != http.StatusOK || !strings.Contains(runVizBody, "lever:visualization-height") || !strings.Contains(runVizBody, vizHTML) || !strings.Contains(runVizRes.Request.URL.Path, "/preview/viz/") {
			t.Fatalf("remote run visualization failed: status=%d url=%s", runVizRes.StatusCode, runVizRes.Request.URL.Path)
		}

		// 3. Oversized visualization returns 413.
		largeRes, _ := do(client, server.URL+nodeBase+"/visualizations?path="+url.QueryEscape(largePath), map[string]string{"Sec-Fetch-Dest": "iframe"})
		if largeRes.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("large visualization status=%d, want 413", largeRes.StatusCode)
		}
	})
}
