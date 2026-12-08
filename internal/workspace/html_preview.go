package workspace

import (
	"io"
	"io/fs"
	"net/url"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/net/html"
)

// HasRelativePreviewRasters reports whether an HTML document contains at least
// one relative raster image reference in <img src> or <a href>.
func HasRelativePreviewRasters(reader io.Reader) bool {
	tokens := html.NewTokenizer(reader)
	for {
		kind := tokens.Next()
		if kind == html.ErrorToken {
			return false
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		token := tokens.Token()
		key := previewRefAttr(token.Data)
		if key == "" {
			continue
		}
		for _, attr := range token.Attr {
			if attr.Key != key {
				continue
			}
			if relativeRasterPath(attr.Val) != "" {
				return true
			}
			break
		}
	}
}

func previewRefAttr(tag string) string {
	switch tag {
	case "img":
		return "src"
	case "a":
		return "href"
	default:
		return ""
	}
}

func relativeRasterPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) == 0 || len(raw) > 4096 {
		return ""
	}
	link, err := url.Parse(raw)
	if err != nil || link.IsAbs() || link.Host != "" || strings.ContainsAny(link.Path, `\:`) {
		return ""
	}
	name := path.Clean(link.Path)
	if !fs.ValidPath(name) {
		return ""
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".ico":
		local, _ := filepath.Localize(name)
		return local
	}
	return ""
}
