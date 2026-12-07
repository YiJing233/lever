package workspace

import (
	"bytes"
	"image"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRewriteHTMLPreviewLinksAndImages(t *testing.T) {
	root := t.TempDir()
	mockups := filepath.Join(root, "docs", "mockups")
	if err := os.MkdirAll(mockups, 0o700); err != nil {
		t.Fatal(err)
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 1))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mockups, "screen.png"), picture.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	const untouched = "<!-- <a href=\"option-2.html\">comment</a> -->\n<script>const html = '<a href=\"option-2.html\">js</a>';</script>\n"
	doc := untouched +
		`<!doctype html><html><body>` +
		`<a class="active" href="option-1.html">一</a>` +
		`<a href="./option%20%232.html?v=1#tab=2">二</a>` +
		`<a href="sub/detail.HTM">三</a>` +
		`<a href="../index.html">上级</a>` +
		`<a href="../../../outside.html">越界</a>` +
		`<a href="/abs.html">绝对</a>` +
		`<a href="https://example.com/a.html">外链</a>` +
		`<a href="//example.com/a.html">协议相对</a>` +
		`<a href="javascript:alert(1)">脚本</a>` +
		`<a href="#local">锚点</a>` +
		`<a href="?filter=1">参数</a>` +
		`<a href="option-2.html" download>下载</a>` +
		`<a href="dir.html/">目录</a>` +
		`<a href="notes.txt">文本</a>` +
		`<a href="screen.png"><img src="screen.png"></a>` +
		`</body></html>`

	got := string(RewriteHTMLPreview([]byte(doc), HTMLPreviewOptions{
		Root:            root,
		Relative:        "docs/mockups/option-1.html",
		RawPath:         "docs/mockups/option-1.html",
		Query:           url.Values{"kind": {"html"}},
		PreserveAbsPath: true,
		InlineImages:    true,
		InjectNavScript: true,
	}))

	if !strings.HasPrefix(got, untouched) {
		t.Fatalf("comments or script text were altered:\n%s", got)
	}
	for _, want := range []string{
		`href="?kind=html&amp;path=docs%2Fmockups%2Foption-1.html" data-lever-preview-link=""`,
		`href="?kind=html&amp;path=docs%2Fmockups%2Foption+%232.html#tab=2" data-lever-preview-link=""`,
		`href="?kind=html&amp;path=docs%2Fmockups%2Fsub%2Fdetail.HTM" data-lever-preview-link=""`,
		`href="?kind=html&amp;path=docs%2Findex.html" data-lever-preview-link=""`,
		`<a href="../../../outside.html">越界</a>`,
		`<a href="/abs.html">绝对</a>`,
		`<a href="https://example.com/a.html">外链</a>`,
		`<a href="//example.com/a.html">协议相对</a>`,
		`<a href="javascript:alert(1)">脚本</a>`,
		`<a href="#local">锚点</a>`,
		`<a href="?filter=1">参数</a>`,
		`<a href="option-2.html" download>下载</a>`,
		`<a href="dir.html/">目录</a>`,
		`<a href="notes.txt">文本</a>`,
		htmlPreviewNavScript + `</body></html>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing expected snippet %q in:\n%s", want, got)
		}
	}
	if strings.Count(got, "data:image/png;base64,") != 2 {
		t.Errorf("expected 2 inlined raster images, got:\n%s", got)
	}
}

func TestRewriteHTMLPreviewPreservesUnchangedDocument(t *testing.T) {
	const raw = `<!doctype html><button>No links</button><a href="#top">Top</a>`
	got := RewriteHTMLPreview([]byte(raw), HTMLPreviewOptions{
		Root:            t.TempDir(),
		Relative:        "page.html",
		RawPath:         "page.html",
		Query:           url.Values{"kind": {"html"}},
		PreserveAbsPath: true,
		InlineImages:    true,
		InjectNavScript: true,
	})
	if string(got) != raw {
		t.Fatalf("unchanged document was modified: %q", got)
	}
}

func TestRewriteHTMLPreviewModes(t *testing.T) {
	t.Run("attachment only rewrites self link", func(t *testing.T) {
		doc := `<a href="./report.html#s1">self</a><a href="other.html">other</a>`
		got := string(RewriteHTMLPreview([]byte(doc), HTMLPreviewOptions{
			Root:            t.TempDir(),
			Relative:        "report.html",
			RawPath:         "report.html",
			Query:           url.Values{"kind": {"html"}},
			OnlySelfLink:    true,
			InjectNavScript: false,
		}))
		if !strings.Contains(got, `href="?kind=html&amp;path=report.html#s1" data-lever-preview-link=""`) {
			t.Fatalf("self link not rewritten: %s", got)
		}
		if !strings.Contains(got, `<a href="other.html">other</a>`) {
			t.Fatalf("sibling attachment link should not be rewritten: %s", got)
		}
		if strings.Contains(got, "<script>") {
			t.Fatalf("nav script should not be injected when disabled: %s", got)
		}
	})

	t.Run("absolute path stays inside symlinked dir prefix and falls back on parent traversal", func(t *testing.T) {
		base := t.TempDir()
		realDir := filepath.Join(base, "real", "sub")
		if err := os.MkdirAll(realDir, 0o700); err != nil {
			t.Fatal(err)
		}
		canonicalRoot, err := Canonical(filepath.Join(base, "real"))
		if err != nil {
			t.Fatal(err)
		}
		alias := filepath.Join(base, "alias")
		rawPath := filepath.Join(base, "real", "sub", "option-1.html")
		if err := os.Symlink(realDir, alias); err == nil {
			rawPath = filepath.Join(alias, "option-1.html")
		}
		doc := `<a href="option-2.html">sibling</a><a href="../index.html">parent</a>`
		got := string(RewriteHTMLPreview([]byte(doc), HTMLPreviewOptions{
			Root:            canonicalRoot,
			Relative:        "sub/option-1.html",
			RawPath:         rawPath,
			Query:           url.Values{"kind": {"html"}},
			PreserveAbsPath: true,
		}))
		wantSibling := url.Values{"kind": {"html"}, "path": {filepath.ToSlash(filepath.Join(filepath.Dir(rawPath), "option-2.html"))}}.Encode()
		wantParent := url.Values{"kind": {"html"}, "path": {filepath.ToSlash(filepath.Join(canonicalRoot, "index.html"))}}.Encode()
		if !strings.Contains(got, strings.ReplaceAll(wantSibling, "&", "&amp;")) {
			t.Fatalf("expected sibling path %q in %s", wantSibling, got)
		}
		if !strings.Contains(got, strings.ReplaceAll(wantParent, "&", "&amp;")) {
			t.Fatalf("expected canonical parent path %q in %s", wantParent, got)
		}
	})

	t.Run("overlapping multi-root falls back to canonical absolute path", func(t *testing.T) {
		root, err := Canonical(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		doc := `<a href="option-2.html">next</a>`
		got := string(RewriteHTMLPreview([]byte(doc), HTMLPreviewOptions{
			Root:            root,
			Relative:        "sub/docs/option-1.html",
			RawPath:         "docs/option-1.html",
			Query:           url.Values{"kind": {"html"}},
			PreserveAbsPath: true,
		}))
		want := url.Values{"kind": {"html"}, "path": {filepath.ToSlash(filepath.Join(root, "sub", "docs", "option-2.html"))}}.Encode()
		if !strings.Contains(got, strings.ReplaceAll(want, "&", "&amp;")) {
			t.Fatalf("expected canonical path %q in %s", want, got)
		}
	})

	t.Run("scoped file query keeps root-relative path", func(t *testing.T) {
		query := PreviewLinkQuery(url.Values{
			"preview":       {"html"},
			"root":          {"root-1"},
			"rootPath":      {"/repo"},
			"sessionId":     {"sess-1"},
			"workingCopyId": {"wc-1"},
			"path":          {"docs/option-1.html"},
			"revision":      {"3"},
			"version":       {"v9"},
			"download":      {"true"},
		}, "preview", "root", "rootPath", "sessionId", "workingCopyId")
		doc := `<a href="option-2.html">next</a>`
		got := string(RewriteHTMLPreview([]byte(doc), HTMLPreviewOptions{
			Root:            t.TempDir(),
			Relative:        "docs/option-1.html",
			RawPath:         "docs/option-1.html",
			Query:           query,
			PreserveAbsPath: false,
		}))
		if strings.Contains(got, "revision") || strings.Contains(got, "version") || strings.Contains(got, "download") {
			t.Fatalf("volatile query params leaked: %s", got)
		}
		if !strings.Contains(got, "path=docs%2Foption-2.html") || !strings.Contains(got, "preview=html") || !strings.Contains(got, "root=root-1") {
			t.Fatalf("expected scoped file query params in: %s", got)
		}
	})

	t.Run("rejects malformed paths and encoding tricks", func(t *testing.T) {
		for _, raw := range []string{
			"", "   ", "#hash", "?q=1", "/abs.html", "//host/a.html",
			"https://example.com/a.html", "file:///a.html", "mailto:a@example.com/a.html",
			"%2e%2e/outside.html", `sub\a.html`, "sub%5ca.html", "C:/a.html",
			"a.html%00", "a\nb.html", "a%0ab.html", "a.html/", "image.png", "script.js",
		} {
			if _, target, _ := relativeHTMLLink(raw, "page.html"); target != "" {
				t.Errorf("unexpected target for %q: %q", raw, target)
			}
		}
	})
}

func TestPreviewImages(t *testing.T) {
	root := t.TempDir()
	report := filepath.Join(root, "report")
	if err := os.Mkdir(report, 0o700); err != nil {
		t.Fatal(err)
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 1))); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"report/screen #1.png": picture.Bytes(), "outside.png": picture.Bytes(), "report/text.png": []byte("not a picture"),
	} {
		if err := os.WriteFile(filepath.Join(root, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const untouched = "<!-- preserve -->\n<script>const text = '<img src=outside.png>'</script>\n"
	doc := untouched + `<a href="./screen%20%231.png"><img alt="actual" src="screen%20%231.png?v=1"></a>` +
		`<img src="../outside.png"><img src="missing.png"><img src="text.png"><a href="#notes">notes</a>`
	result := string(RewriteHTMLPreview([]byte(doc), HTMLPreviewOptions{
		Root:         root,
		Relative:     "report/compare.html",
		InlineImages: true,
	}))
	if !strings.HasPrefix(result, untouched) || strings.Count(result, "data:image/png;base64,") != 2 ||
		!strings.HasSuffix(result, doc[strings.Index(doc, `<img src="../outside`):]) {
		t.Fatalf("unexpected preview: %s", result)
	}
	if err := os.Symlink(filepath.Join(root, "outside.png"), filepath.Join(report, "link.png")); err == nil {
		const link = `<img src="link.png">`
		if got := string(RewriteHTMLPreview([]byte(link), HTMLPreviewOptions{
			Root:         root,
			Relative:     "report/compare.html",
			InlineImages: true,
		})); got != link {
			t.Fatal("image outside the HTML directory was embedded")
		}
	}
	for _, raw := range []string{"file:///picture.png", "https://example.org/picture.png", "/absolute.png", "%2e%2e/outside.png", "//server/share.png", "page.html", "icon.svg", "file.png%00"} {
		if got := relativeRasterPath(raw); got != "" {
			t.Errorf("unexpected local raster for %q: %q", raw, got)
		}
	}
	dir, err := os.OpenRoot(report)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if got := readPreviewRaster(dir, "screen #1.png", 16); got != "" {
		t.Fatal("embedded image exceeded the preview byte budget")
	}
}

func TestRewriteHTMLPreviewIframesInteractive(t *testing.T) {
	root := t.TempDir()
	doc := `<!doctype html><html><body>` +
		`<iframe id="a" src="option-a.html#s1" src="https://evil.example/x.html" title="A"></iframe>` +
		`<iframe id="inline" src="option-a.html" srcdoc="<p>preset</p>"></iframe>` +
		`<iframe id="ext" src="https://example.com/a.html"></iframe>` +
		`<iframe id="esc" src="../../../outside.html"></iframe>` +
		`</body></html>`

	got := string(RewriteHTMLPreview([]byte(doc), HTMLPreviewOptions{
		Root:            root,
		Relative:        "docs/mockups/index.html",
		RawPath:         "docs/mockups/index.html",
		Query:           url.Values{"kind": {"html"}},
		PreserveAbsPath: true,
		AllowFrames:     true,
		InjectNavScript: true,
	}))

	for _, want := range []string{
		`<iframe id="a" title="A" data-lever-preview-frame="?kind=html&amp;path=docs%2Fmockups%2Foption-a.html#s1" data-lever-preview-src="option-a.html#s1"></iframe>`,
		`<iframe id="inline" src="option-a.html" srcdoc="<p>preset</p>"></iframe>`,
		`<iframe id="ext" src="https://example.com/a.html"></iframe>`,
		`<iframe id="esc" src="../../../outside.html"></iframe>`,
		htmlPreviewNavScript + htmlPreviewFrameScript + `</body></html>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "evil.example") {
		t.Fatalf("duplicate iframe src was not stripped:\n%s", got)
	}

	// Empty iframe and script mentioning iframe still receive the dynamic bridge,
	// while unrelated scripts remain byte-for-byte untouched.
	emptyFrame := `<!doctype html><html><body><iframe id="frame"></iframe></body></html>`
	gotEmpty := string(RewriteHTMLPreview([]byte(emptyFrame), HTMLPreviewOptions{
		Relative:        "index.html",
		Query:           url.Values{"kind": {"html"}},
		AllowFrames:     true,
		InjectNavScript: true,
	}))
	if !strings.Contains(gotEmpty, htmlPreviewFrameScript) {
		t.Fatalf("expected frame script for empty iframe: %s", gotEmpty)
	}

	scriptFrame := `<!doctype html><html><body><script>document.createElement("IFRAME")</script></body></html>`
	gotScript := string(RewriteHTMLPreview([]byte(scriptFrame), HTMLPreviewOptions{
		Relative:        "index.html",
		Query:           url.Values{"kind": {"html"}},
		AllowFrames:     true,
		InjectNavScript: true,
	}))
	if !strings.Contains(gotScript, htmlPreviewFrameScript) {
		t.Fatalf("expected frame script for script creating iframe: %s", gotScript)
	}

	plainScript := `<!doctype html><html><body><script>console.log("hi")</script></body></html>`
	gotPlain := string(RewriteHTMLPreview([]byte(plainScript), HTMLPreviewOptions{
		Relative:        "index.html",
		Query:           url.Values{"kind": {"html"}},
		AllowFrames:     true,
		InjectNavScript: true,
	}))
	if gotPlain != plainScript {
		t.Fatalf("unrelated script was modified: %s", gotPlain)
	}
}

func TestRewriteHTMLPreviewIframesStaticInline(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	dir := filepath.Join(root, "mockups")
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(p, content string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(outside, "secret.html"), "<h1>SECRET</h1>")
	write(filepath.Join(sub, "shared.html"), `<p data-q="a&b">shared</p>`)
	write(filepath.Join(dir, "child-a.html"), `<a href="child-b.html">B</a><iframe src="sub/shared.html"></iframe>`)
	write(filepath.Join(dir, "child-b.html"), `<iframe src="sub/shared.html"></iframe><iframe src="index.html"></iframe>`)
	write(filepath.Join(dir, "deep1.html"), `<iframe src="deep2.html"></iframe>`)
	write(filepath.Join(dir, "deep2.html"), `<iframe src="deep3.html"></iframe>`)
	write(filepath.Join(dir, "deep3.html"), `<iframe src="deep4.html"></iframe>`)
	write(filepath.Join(dir, "deep4.html"), `<p>TOO_DEEP</p>`)
	_ = os.Symlink(filepath.Join(outside, "secret.html"), filepath.Join(dir, "escape.html"))

	index := `<!doctype html><html><body>` +
		`<iframe id="a" src="child-a.html"></iframe>` +
		`<iframe id="b" src="child-b.html"></iframe>` +
		`<iframe id="self" src="index.html"></iframe>` +
		`<iframe id="sym" src="escape.html"></iframe>` +
		`<iframe id="missing" src="missing.html"></iframe>` +
		`</body></html>`

	got := string(RewriteHTMLPreview([]byte(index), HTMLPreviewOptions{
		Root:         root,
		Relative:     "mockups/index.html",
		RawPath:      "mockups/index.html",
		Query:        url.Values{"kind": {"html"}},
		InlineFrames: true,
	}))
	if strings.Contains(got, "<script>") {
		t.Fatalf("static inline preview must not inject scripts:\n%s", got)
	}
	if strings.Count(got, "shared") != 2 {
		t.Fatalf("expected diamond shared iframe to be inlined twice, got:\n%s", got)
	}
	if !strings.Contains(got, "path=mockups%2Fchild-b.html") {
		t.Fatalf("expected links inside inlined iframe to be rewritten:\n%s", got)
	}
	if !strings.Contains(got, `<iframe id="self" src="index.html"></iframe>`) {
		t.Fatalf("self-embed cycle should not be inlined:\n%s", got)
	}
	if strings.Contains(got, "SECRET") {
		t.Fatalf("symlink outside root was inlined:\n%s", got)
	}
	if !strings.Contains(got, `<iframe id="missing" src="missing.html"></iframe>`) {
		t.Fatalf("missing iframe should stay untouched:\n%s", got)
	}

	// Depth limit stops past maxInlineFrameDepth (3).
	deepDoc := `<iframe src="deep1.html"></iframe>`
	gotDeep := string(RewriteHTMLPreview([]byte(deepDoc), HTMLPreviewOptions{
		Root:         root,
		Relative:     "mockups/index.html",
		Query:        url.Values{"kind": {"html"}},
		InlineFrames: true,
	}))
	if strings.Contains(gotDeep, "TOO_DEEP") || !strings.Contains(gotDeep, "deep4.html") {
		t.Fatalf("depth limit did not stop nested iframe expansion:\n%s", gotDeep)
	}

	// Tight byte budget skips frames whose escaped srcdoc exceeds MaxFrameBytes.
	budgetDoc := `<iframe src="sub/shared.html"></iframe>`
	gotTiny := string(RewriteHTMLPreview([]byte(budgetDoc), HTMLPreviewOptions{
		Root:          root,
		Relative:      "mockups/index.html",
		Query:         url.Values{"kind": {"html"}},
		InlineFrames:  true,
		MaxFrameBytes: 8,
	}))
	if gotTiny != budgetDoc {
		t.Fatalf("expected iframe to be skipped when exceeding byte budget, got: %s", gotTiny)
	}
}
