package workspace

import (
	"strings"
	"testing"
)

func TestHasRelativePreviewRasters(t *testing.T) {
	cases := []struct {
		name string
		html string
		want bool
	}{
		{"relative img", `<img src="screen.png">`, true},
		{"relative link", `<a href="./shots/a.webp">shot</a>`, true},
		{"absolute url", `<img src="https://example.com/a.png">`, false},
		{"data uri", `<img src="data:image/png;base64,abc">`, false},
		{"parent escape", `<img src="../outside.png">`, false},
		{"non-raster", `<img src="logo.svg"><a href="next.html">next</a>`, false},
		{"plain", `<p>hello</p>`, false},
	}
	for _, tc := range cases {
		if got := HasRelativePreviewRasters(strings.NewReader(tc.html)); got != tc.want {
			t.Errorf("%s: HasRelativePreviewRasters(%q) = %v, want %v", tc.name, tc.html, got, tc.want)
		}
	}
}

func TestPreviewMediaType(t *testing.T) {
	cases := []struct {
		name, fallback, want string
	}{
		{"index.html", "text/html", "text/html; charset=utf-8"},
		{"shared.css", "application/octet-stream", "text/css; charset=utf-8"},
		{"shared.js", "application/octet-stream", "text/javascript; charset=utf-8"},
		{"mod.mjs", "application/octet-stream", "text/javascript; charset=utf-8"},
		{"data.json", "application/octet-stream", "application/json; charset=utf-8"},
		{"icon.svg", "image/svg+xml", "image/svg+xml"},
		{"font.woff2", "font/woff2", "font/woff2"},
		{"app.wasm", "application/octet-stream", "application/wasm"},
		{"shot.png", "image/png", "image/png"},
		{"unknown.bin", "", "application/octet-stream"},
	}
	for _, tc := range cases {
		if got := PreviewMediaType(tc.name, tc.fallback); got != tc.want {
			t.Errorf("PreviewMediaType(%q, %q) = %q, want %q", tc.name, tc.fallback, got, tc.want)
		}
	}
}
