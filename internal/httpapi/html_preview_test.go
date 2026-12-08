package httpapi_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lever/internal/model"
	"lever/internal/workspace"
)

func TestVisualizationPreview(t *testing.T) {
	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	root := filepath.Join(codexHome, "visualizations")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	f := newFixture(t)
	const fragment = `<button onclick="this.textContent='Done'">Toggle</button>`
	write := func(path, data string) string {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	artifact := write(filepath.Join(root, "Report #1.HTML"), fragment)
	wrongType := write(filepath.Join(root, "notes.txt"), fragment)
	outside := write(filepath.Join(codexHome, "private.html"), "private")
	workspacePath := write(filepath.Join(f.root, "page.htm"), fragment)
	large := write(filepath.Join(root, "large.html"), strings.Repeat("x", workspace.MaxFileBytes+1))
	agent := f.agent("codex")
	chat := f.chat(agent)
	run := f.send(chat.ID, "main", "", "HTML preview fixture")
	f.wait(run.ID, "completed")

	request := func(path, runID string, paired bool, want int) {
		t.Helper()
		query := url.Values{"path": {path}, "run": {runID}}
		req, err := http.NewRequest(http.MethodGet, f.s.URL+"/api/visualizations?"+query.Encode(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if paired {
			req.Header.Set("Authorization", "Bearer "+f.s.Token)
		}
		req.Header.Set("Sec-Fetch-Dest", "iframe")
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != want {
			t.Fatalf("status %d, want %d", response.StatusCode, want)
		}
		if want != http.StatusOK {
			return
		}
		body, err := io.ReadAll(response.Body)
		if err != nil || !strings.Contains(string(body), fragment) ||
			!strings.Contains(string(body), "lever:visualization-height") ||
			response.Header.Get("Content-Type") != "text/html; charset=utf-8" ||
			response.Header.Get("Content-Security-Policy") != "" ||
			!strings.Contains(response.Request.URL.Path, "/api/visualizations/fs/") {
			t.Fatalf("unexpected HTML preview response: url=%s headers=%v readErr=%v", response.Request.URL.Path, response.Header, err)
		}
	}
	request(artifact, "", true, http.StatusOK)
	request(artifact, "", false, http.StatusUnauthorized)
	request(wrongType, "", true, http.StatusNotFound)
	request(outside, run.ID, true, http.StatusNotFound)
	request(filepath.Base(artifact), "", true, http.StatusNotFound)
	request(workspacePath, "", true, http.StatusNotFound)
	request(workspacePath, run.ID, true, http.StatusOK)
	request(large, "", true, http.StatusRequestEntityTooLarge)
	if link := filepath.Join(root, "escape.html"); os.Symlink(outside, link) == nil {
		request(link, "", true, http.StatusNotFound)
	}
}

func TestChatPreviewFiles(t *testing.T) {
	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	f := newFixture(t)
	const html = "<!doctype html><button>Preview</button>"
	const svg = "<svg xmlns='http://www.w3.org/2000/svg'/>"
	const page = "page #1.html"
	temp := t.TempDir()
	screenshot := filepath.ToSlash(filepath.Join(temp, "screen #1.png"))
	unlinkedScreenshot := filepath.ToSlash(filepath.Join(temp, "screen #10.png"))
	tempPage := filepath.ToSlash(filepath.Join(temp, "preview.html"))
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	generated := filepath.Join(codexHome, "generated_images")
	if err := os.Mkdir(generated, 0700); err != nil {
		t.Fatal(err)
	}
	generatedImage := filepath.Join(generated, "result.svg")
	outside := filepath.Join(codexHome, "other.svg")
	for path, content := range map[string]string{
		filepath.Join(f.root, page): html, filepath.Join(f.root, "drawing.svg"): svg,
		generatedImage: svg, outside: svg,
		screenshot: pngData.String(), unlinkedScreenshot: pngData.String(), tempPage: html,
	} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	chat := f.chat(f.agent("codex"))
	screenshotURL := (&url.URL{Path: screenshot}).EscapedPath()
	tempPageURL := (&url.URL{Path: tempPage}).EscapedPath()
	reply := "[Screenshot](" + screenshotURL + ")\n\n[HTML](" + tempPageURL + ")"
	run := f.send(chat.ID, "main", "", reply)
	f.wait(run.ID, "completed")
	t.Run("HTML attachment preview uses only the uploaded file", func(t *testing.T) {
		file := f.upload(chat.ID, page, []byte(html))
		preview := "/attachments/" + file.ID + "/preview?kind=html&path="
		var info struct{ Path string }
		f.request("GET", preview+url.QueryEscape(page)+"&info=true", nil, http.StatusOK, &info)
		if info.Path != f.a.AttachmentPath(file) {
			t.Fatalf("attachment path = %s", info.Path)
		}
		report := f.upload(chat.ID, "compare.html", []byte(`<img src="screen.png">`))
		var reportInfo struct{ NeedsImages bool }
		f.request("GET", "/attachments/"+report.ID+"/preview?kind=html&path=compare.html&info=true", nil, http.StatusOK, &reportInfo)
		if !reportInfo.NeedsImages {
			t.Fatal("missing attachment companion images were not reported")
		}
		f.request("GET", preview+"another.html&info=true", nil, http.StatusNotFound, nil)
		f.request("GET", "/attachments/"+file.ID+"/preview?kind=image&path="+url.QueryEscape(page), nil, http.StatusNotFound, nil)
	})
	t.Run("file manager receives only a scoped regular HTML file", func(t *testing.T) {
		endpoint := "/runs/" + run.ID + "/preview?kind=html&info=true&path="
		var info struct{ Path string }
		f.request("GET", endpoint+url.QueryEscape(page), nil, http.StatusOK, &info)
		want, err := filepath.EvalSymlinks(filepath.Join(f.root, page))
		if err != nil || info.Path != want {
			t.Fatalf("resolved file = %q, want %q: %v", info.Path, want, err)
		}
		for _, path := range []string{tempPage, "drawing.svg", "missing.html"} {
			f.request("GET", endpoint+url.QueryEscape(path), nil, http.StatusNotFound, nil)
		}
		if err := os.Symlink(tempPage, filepath.Join(f.root, "outside.html")); err == nil {
			f.request("GET", endpoint+"outside.html", nil, http.StatusNotFound, nil)
		}
		res, err := http.Get(f.s.URL + "/api" + endpoint + url.QueryEscape(page))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("unpaired metadata status = %d", res.StatusCode)
		}
	})
	for _, tc := range []struct {
		kind, path, mime, content string
		status                    int
	}{
		{"html", page, "text/html; charset=utf-8", html, http.StatusOK},
		{"image", "drawing.svg", "image/svg+xml", svg, http.StatusOK},
		{"image", generatedImage, "image/svg+xml", svg, http.StatusOK},
		{"image", screenshot, "image/png", pngData.String(), http.StatusOK},
		{"image", unlinkedScreenshot, "", "", http.StatusNotFound},
		{"image", outside, "", "", http.StatusNotFound},
		{"html", generatedImage, "", "", http.StatusNotFound},
		{"html", tempPage, "", "", http.StatusNotFound},
		{"image", tempPage, "", "", http.StatusBadRequest},
		{"image", page, "", "", http.StatusBadRequest},
	} {
		query := url.Values{"kind": {tc.kind}, "path": {tc.path}}
		req, _ := http.NewRequest(http.MethodGet, f.s.URL+"/api/runs/"+run.ID+"/preview?"+query.Encode(), nil)
		req.Header.Set("Authorization", "Bearer "+f.s.Token)
		req.Header.Set("Sec-Fetch-Dest", "iframe")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != tc.status {
			t.Fatalf("%s %s: status %d, want %d, read error %v", tc.kind, tc.path, res.StatusCode, tc.status, err)
		}
		if tc.status == http.StatusOK {
			if string(body) != tc.content || res.Header.Get("Content-Type") != tc.mime || res.Header.Get("X-Content-Type-Options") != "nosniff" {
				t.Fatalf("incorrect %s preview: %s %q", tc.kind, res.Header, body)
			}
			if tc.kind == "html" && res.Header.Get("Content-Security-Policy") != "" {
				t.Fatalf("HTML preview should not send restrictive CSP: %s", res.Header.Get("Content-Security-Policy"))
			}
			if tc.kind == "image" && !strings.HasPrefix(res.Header.Get("Content-Security-Policy"), "sandbox") {
				t.Fatalf("image preview should stay sandboxed: %s", res.Header)
			}
		}
	}
}

func TestAntigravityHTMLPreview(t *testing.T) {
	profile := t.TempDir()
	t.Setenv("ANTIGRAVITY_CLI_CONFIG_DIR", profile)
	t.Setenv("GEMINI_HOME", t.TempDir())
	f := newFixture(t)
	chat := f.chat(f.acpAgent(model.Provider{ID: "antigravity", Name: "Antigravity"}))
	run := f.send(chat.ID, "main", "", "HTML report")
	f.wait(run.ID, "completed")
	session := f.waitNative(run.SessionID)
	brain := filepath.Join(profile, "brain")
	const name = "report #1.html"
	const document = `<!doctype html><img src="screen.png"><button id="part">Try</button>`
	writeReport := func(directory string) string {
		t.Helper()
		if err := os.MkdirAll(directory, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(directory, name)
		if err := os.WriteFile(path, []byte(document), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	report := writeReport(filepath.Join(brain, session.NativeID, "scratch"))
	if err := os.WriteFile(filepath.Join(filepath.Dir(report), "screen.png"), []byte("\x89PNG\r\n\x1a\n"), 0600); err != nil {
		t.Fatal(err)
	}
	endpoint := "/runs/" + run.ID + "/preview?kind=html&path="
	var info struct{ Path string }
	f.request("GET", endpoint+url.QueryEscape(report)+"&info=true", nil, http.StatusOK, &info)
	want, err := filepath.EvalSymlinks(report)
	if err != nil || info.Path != want {
		t.Fatalf("original path = %q, want %q (%v)", info.Path, want, err)
	}
	for _, download := range []bool{false, true} {
		address := f.s.URL + "/api" + endpoint + url.QueryEscape(report)
		if download {
			address += "&download=true"
		}
		req, err := http.NewRequest(http.MethodGet, address, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+f.s.Token)
		req.Header.Set("Sec-Fetch-Dest", "iframe")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("read report (download=%t): %d, %v", download, res.StatusCode, err)
		}
		if download {
			disposition, params, err := mime.ParseMediaType(res.Header.Get("Content-Disposition"))
			if err != nil || string(body) != document || disposition != "attachment" || params["filename"] != name {
				t.Fatalf("download did not return the original file: %v, %q", res.Header, body)
			}
		} else {
			if string(body) != document || res.Header.Get("Content-Type") != "text/html; charset=utf-8" ||
				res.Header.Get("Content-Security-Policy") != "" || !strings.Contains(res.Request.URL.Path, "/preview/fs/a0/") {
				t.Fatalf("report preview unexpected: url=%s headers=%v body=%q", res.Request.URL.Path, res.Header, body)
			}
			imgURL, err := res.Request.URL.Parse("screen.png")
			if err != nil {
				t.Fatal(err)
			}
			imgReq, _ := http.NewRequest(http.MethodGet, imgURL.String(), nil)
			imgReq.Header.Set("Authorization", "Bearer "+f.s.Token)
			imgRes, err := http.DefaultClient.Do(imgReq)
			if err != nil {
				t.Fatal(err)
			}
			imgBody, _ := io.ReadAll(imgRes.Body)
			imgRes.Body.Close()
			if imgRes.StatusCode != http.StatusOK || imgRes.Header.Get("Content-Type") != "image/png" || len(imgBody) == 0 {
				t.Fatalf("sibling screen.png failed: %d %v", imgRes.StatusCode, imgRes.Header)
			}
		}
	}
	other := writeReport(filepath.Join(brain, "another-session", "scratch"))
	denied := func(path string) {
		t.Helper()
		for _, suffix := range []string{"", "&info=true", "&download=true"} {
			f.request("GET", endpoint+url.QueryEscape(path)+suffix, nil, http.StatusNotFound, nil)
		}
	}
	denied(other)
	if err := os.Symlink(other, filepath.Join(filepath.Dir(report), "linked.html")); err == nil {
		denied(filepath.Join(filepath.Dir(report), "linked.html"))
	}
	nativeDir := filepath.Join(brain, session.NativeID)
	if err := os.Rename(nativeDir, nativeDir+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(brain, "another-session"), nativeDir); err == nil {
		denied(report)
	}
}

func TestGeneratedImagePreview(t *testing.T) {
	codexHome := t.TempDir()
	shadowHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	f := newFixture(t)

	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}

	agent := f.agent("codex")
	if _, err := f.a.Store.DB.Exec(`UPDATE providers SET data=json_set(data,'$.shadowHome',?) WHERE id='codex'`, shadowHome); err != nil {
		t.Fatal(err)
	}
	chat := f.chat(agent)
	run1 := f.send(chat.ID, "main", "", "First image run")
	f.wait(run1.ID, "completed")
	run2 := f.send(chat.ID, "main", "", "Second image run")
	f.wait(run2.ID, "completed")

	// 1. Run-scoped materialized image inside Store.Dir/sessions/<sid>/generated-images/<runID>/.
	genDir := filepath.Join(f.a.Store.Dir, "sessions", run1.SessionID, "generated-images", run1.ID)
	if err := os.MkdirAll(genDir, 0o700); err != nil {
		t.Fatal(err)
	}
	materialized := filepath.Join(genDir, "tool-1.png")
	if err := os.WriteFile(materialized, pngData.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	// Secret session relay file must stay blocked even though generated-images is allowed.
	mcpSecret := filepath.Join(f.a.Store.Dir, "sessions", run1.SessionID, ".pi-mcp-1", "token.png")
	if err := os.MkdirAll(filepath.Dir(mcpSecret), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mcpSecret, pngData.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. Codex ShadowHome generated_images directory.
	shadowGen := filepath.Join(shadowHome, "generated_images", "shadow.png")
	if err := os.MkdirAll(filepath.Dir(shadowGen), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shadowGen, pngData.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. Host image referenced only via Item.ImageFiles (e.g. tool/subagent card without Markdown link in text).
	hostDir := t.TempDir()
	itemOnlyImage := filepath.Join(hostDir, "child-out.png")
	unreferencedImage := filepath.Join(hostDir, "sibling.png")
	for _, p := range []string{itemOnlyImage, unreferencedImage} {
		if err := os.WriteFile(p, pngData.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	itemsJSON, err := json.Marshal([]model.Item{
		{
			ID:         "sub-img",
			Kind:       "subagent",
			Title:      "Image generator",
			Status:     "completed",
			ImageFiles: []model.ImageFile{{Path: itemOnlyImage, Name: "child-out.png"}},
		},
		{
			ID:     "txt-1",
			Kind:   "text",
			Text:   "Done.",
			Status: "completed",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.a.Store.DB.Exec(`UPDATE runs SET data=json_set(data,'$.items',json(?)) WHERE id=?`, string(itemsJSON), run1.ID); err != nil {
		t.Fatal(err)
	}

	check := func(runID, path string, want int) {
		t.Helper()
		query := url.Values{"kind": {"image"}, "path": {path}}
		req, err := http.NewRequest(http.MethodGet, f.s.URL+"/api/runs/"+runID+"/preview?"+query.Encode(), nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+f.s.Token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("run=%s path=%s: status %d, want %d (body=%q)", runID, path, res.StatusCode, want, string(body))
		}
		if want == http.StatusOK && !bytes.Equal(body, pngData.Bytes()) {
			t.Fatalf("run=%s path=%s: unexpected image body", runID, path)
		}
	}

	check(run1.ID, materialized, http.StatusOK)
	check(run2.ID, materialized, http.StatusNotFound)
	check(run1.ID, mcpSecret, http.StatusNotFound)
	check(run1.ID, shadowGen, http.StatusOK)
	check(run1.ID, itemOnlyImage, http.StatusOK)
	check(run1.ID, unreferencedImage, http.StatusNotFound)
}

func TestHTMLPreviewStaticAssetsAndBoundaries(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Join(f.root, "prototypes", "larkx")
	subDir := filepath.Join(dir, "sub")
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	const indexHTML = `<!doctype html><html><head><link rel="stylesheet" href="./shared.css"></head><body><a href="./option-a.html#s2">A</a><script src="./shared.js"></script></body></html>`
	const optHTML = `<!doctype html><html><body><h1>方案 A</h1></body></html>`
	const subIndexHTML = `<!doctype html><html><body><h2>Sub Index</h2></body></html>`
	const sharedCSS = `:root { --fg: #171717; }`
	const sharedJS = `window.LarkxProto = { ok: true };`
	const dataJSON = `{"ok":true}`
	for name, content := range map[string]string{
		filepath.Join(dir, "index.html"):       indexHTML,
		filepath.Join(dir, "option-a.html"):    optHTML,
		filepath.Join(dir, "shared.css"):       sharedCSS,
		filepath.Join(dir, "shared.js"):        sharedJS,
		filepath.Join(dir, "data.json"):        dataJSON,
		filepath.Join(subDir, "index.html"):    subIndexHTML,
	} {
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(outside, filepath.Join(dir, "escape.txt"))

	agent := f.agent("codex")
	chat := f.chat(agent)
	run := f.send(chat.ID, "main", "", "[index](prototypes/larkx/index.html)")
	f.wait(run.ID, "completed")

	noRedirectClient := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	do := func(client *http.Client, rawURL, dest string) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, rawURL, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+f.s.Token)
		if dest != "" {
			req.Header.Set("Sec-Fetch-Dest", dest)
		}
		res, err := client.Do(req)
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

	// 1. Run preview emits a relative 302 redirect so it works behind local, node, and Hub prefixes.
	entryURL := f.s.URL + "/api/runs/" + run.ID + "/preview?kind=html&path=" + url.QueryEscape("prototypes/larkx/index.html")
	redirRes, _ := do(noRedirectClient, entryURL, "iframe")
	if redirRes.StatusCode != http.StatusFound || redirRes.Header.Get("Location") != "preview/fs/w0/prototypes/larkx/index.html" {
		t.Fatalf("unexpected run preview redirect: status=%d location=%q", redirRes.StatusCode, redirRes.Header.Get("Location"))
	}

	// Following the redirect returns exact HTML without CSP/sandbox restrictions.
	res, body := do(http.DefaultClient, entryURL, "iframe")
	if res.StatusCode != http.StatusOK || body != indexHTML || res.Header.Get("Content-Type") != "text/html; charset=utf-8" || res.Header.Get("Content-Security-Policy") != "" {
		t.Fatalf("unexpected run preview HTML: status=%d headers=%v body=%q", res.StatusCode, res.Header, body)
	}

	// Relative CSS, JS, JSON, sibling HTML, and subdirectory index.html resolve naturally.
	for _, tc := range []struct {
		rel, wantCT, wantBody string
	}{
		{"./shared.css", "text/css; charset=utf-8", sharedCSS},
		{"./shared.js", "text/javascript; charset=utf-8", sharedJS},
		{"./data.json", "application/json; charset=utf-8", dataJSON},
		{"./option-a.html", "text/html; charset=utf-8", optHTML},
		{"./sub/", "text/html; charset=utf-8", subIndexHTML},
	} {
		target, err := res.Request.URL.Parse(tc.rel)
		if err != nil {
			t.Fatal(err)
		}
		assetRes, assetBody := do(http.DefaultClient, target.String(), "")
		if assetRes.StatusCode != http.StatusOK || assetRes.Header.Get("Content-Type") != tc.wantCT || assetBody != tc.wantBody {
			t.Fatalf("relative asset %s: status=%d ct=%q body=%q", tc.rel, assetRes.StatusCode, assetRes.Header.Get("Content-Type"), assetBody)
		}
	}

	// Missing HTML returns 404 with an accessible alert paragraph; symlink escape returns 404.
	missingURL, _ := res.Request.URL.Parse("./missing.html")
	missingRes, missingBody := do(http.DefaultClient, missingURL.String(), "iframe")
	if missingRes.StatusCode != http.StatusNotFound || !strings.Contains(missingBody, `role="alert"`) {
		t.Fatalf("missing HTML unexpected: status=%d body=%q", missingRes.StatusCode, missingBody)
	}
	escapeURL, _ := res.Request.URL.Parse("./escape.txt")
	escapeRes, _ := do(http.DefaultClient, escapeURL.String(), "")
	if escapeRes.StatusCode != http.StatusNotFound {
		t.Fatalf("symlink escape status=%d, want 404", escapeRes.StatusCode)
	}

	// Download preserves original HTML bytes without redirect.
	dlRes, dlBody := do(noRedirectClient, f.s.URL+"/api/runs/"+run.ID+"/preview?kind=html&download=true&path="+url.QueryEscape("prototypes/larkx/index.html"), "")
	if dlRes.StatusCode != http.StatusOK || dlBody != indexHTML {
		t.Fatalf("download altered HTML: status=%d body=%q", dlRes.StatusCode, dlBody)
	}

	// 2. Workspace file preview endpoint redirects to file-preview and serves sibling CSS/JS.
	fileURL := f.s.URL + "/api/agents/" + agent.ID + "/file?root=root&preview=html&revision=2&version=v1&path=" + url.QueryEscape("prototypes/larkx/index.html")
	fileRes, fileBody := do(http.DefaultClient, fileURL, "iframe")
	if fileRes.StatusCode != http.StatusOK || fileBody != indexHTML || !strings.Contains(fileRes.Request.URL.Path, "/file-preview/") {
		t.Fatalf("unexpected workspace file preview: status=%d url=%s", fileRes.StatusCode, fileRes.Request.URL.Path)
	}
	fileCSS, _ := fileRes.Request.URL.Parse("./shared.css")
	fileCSSRes, fileCSSBody := do(http.DefaultClient, fileCSS.String(), "")
	if fileCSSRes.StatusCode != http.StatusOK || fileCSSRes.Header.Get("Content-Type") != "text/css; charset=utf-8" || fileCSSBody != sharedCSS {
		t.Fatalf("workspace file preview CSS failed: status=%d ct=%q", fileCSSRes.StatusCode, fileCSSRes.Header.Get("Content-Type"))
	}

	// 3. Host file preview redirects to host-file-preview, serves sibling CSS, and confines outside files.
	hostDir := t.TempDir()
	hostIndex := filepath.Join(hostDir, "index.html")
	if err := os.WriteFile(hostIndex, []byte(indexHTML), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hostDir, "shared.css"), []byte(sharedCSS), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(outside, filepath.Join(hostDir, "escape.txt"))
	hostRes, hostBody := do(http.DefaultClient, f.s.URL+"/api/host-file?preview=html&path="+url.QueryEscape(hostIndex), "iframe")
	if hostRes.StatusCode != http.StatusOK || hostBody != indexHTML || !strings.Contains(hostRes.Request.URL.Path, "/api/host-file-preview/") {
		t.Fatalf("unexpected host file preview: status=%d url=%s", hostRes.StatusCode, hostRes.Request.URL.Path)
	}
	hostCSS, _ := hostRes.Request.URL.Parse("./shared.css")
	hostCSSRes, hostCSSBody := do(http.DefaultClient, hostCSS.String(), "")
	if hostCSSRes.StatusCode != http.StatusOK || hostCSSRes.Header.Get("Content-Type") != "text/css; charset=utf-8" || hostCSSBody != sharedCSS {
		t.Fatalf("host file preview CSS failed: status=%d ct=%q", hostCSSRes.StatusCode, hostCSSRes.Header.Get("Content-Type"))
	}
	hostEscape, _ := hostRes.Request.URL.Parse("./escape.txt")
	hostEscapeRes, _ := do(http.DefaultClient, hostEscape.String(), "")
	if hostEscapeRes.StatusCode != http.StatusNotFound {
		t.Fatalf("host file preview symlink escape status=%d, want 404", hostEscapeRes.StatusCode)
	}

	// 4. Visualization preview serves sibling CSS/JS while prepending visualizationHead only to HTML.
	vizRes, vizBody := do(http.DefaultClient, f.s.URL+"/api/visualizations?run="+run.ID+"&path="+url.QueryEscape("prototypes/larkx/index.html"), "iframe")
	if vizRes.StatusCode != http.StatusOK || !strings.Contains(vizBody, "lever:visualization-height") || !strings.Contains(vizBody, indexHTML) {
		t.Fatalf("unexpected visualization preview: status=%d", vizRes.StatusCode)
	}
	vizCSS, _ := vizRes.Request.URL.Parse("./shared.css")
	vizCSSRes, vizCSSBody := do(http.DefaultClient, vizCSS.String(), "")
	if vizCSSRes.StatusCode != http.StatusOK || vizCSSBody != sharedCSS {
		t.Fatalf("visualization sibling CSS failed: status=%d body=%q", vizCSSRes.StatusCode, vizCSSBody)
	}

	// 5. Attachment preview serves only the uploaded HTML file.
	att := f.upload(chat.ID, "index.html", []byte(indexHTML))
	attRes, attBody := do(http.DefaultClient, f.s.URL+"/api/attachments/"+att.ID+"/preview?kind=html&path=index.html", "iframe")
	if attRes.StatusCode != http.StatusOK || attBody != indexHTML {
		t.Fatalf("unexpected attachment preview: status=%d", attRes.StatusCode)
	}
	attOther, _ := attRes.Request.URL.Parse("./shared.css")
	attOtherRes, _ := do(http.DefaultClient, attOther.String(), "")
	if attOtherRes.StatusCode != http.StatusNotFound {
		t.Fatalf("attachment preview served non-attachment asset: status=%d", attOtherRes.StatusCode)
	}
}
