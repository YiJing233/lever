package workspace

import (
	"bytes"
	"encoding/base64"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/net/html"
)

const previewLinkAttr = "data-lever-preview-link"

// htmlPreviewNavScript forwards clicks on server-rewritten relative HTML links
// to the host frame so parent-initiated navigation preserves same-site auth
// cookies across browsers and keeps preview titles/actions in sync.
const htmlPreviewNavScript = `<script>(function(){if(window.parent===window)return;document.addEventListener("click",function(e){if(e.defaultPrevented||e.button!==0||e.metaKey||e.ctrlKey||e.shiftKey||e.altKey)return;var a=e.target&&e.target.closest&&e.target.closest("a[` + previewLinkAttr + `][href]");if(!a||a.hasAttribute("download"))return;var h=a.getAttribute("href");if(!h||h[0]!=="?")return;var t=(a.getAttribute("target")||"").toLowerCase();if(t&&t!=="_self")return;e.preventDefault();window.parent.postMessage({type:"lever:html-preview-navigate",href:h},"*");});})();</script>`

// HTMLPreviewOptions controls non-destructive rewriting of HTML documents for
// sandboxed preview endpoints.
type HTMLPreviewOptions struct {
	Root            string
	Relative        string
	RawPath         string
	Query           url.Values // preserved base query params (excluding "path"); nil disables HTML link rewriting
	PreserveAbsPath bool       // keep absolute or ~/ raw path form for /preview, /visualizations, and /host-file
	OnlySelfLink    bool       // restrict rewritten HTML links to the current file (e.g. single HTML attachments)
	InlineImages    bool       // inline relative raster images under the HTML file's directory as data: URIs
	InjectNavScript bool       // append htmlPreviewNavScript when at least one relative HTML link is rewritten
}

// PreviewLinkQuery copies only the explicitly listed non-empty query values.
func PreviewLinkQuery(raw url.Values, keep ...string) url.Values {
	out := make(url.Values, len(keep)+1)
	for _, key := range keep {
		if value := raw.Get(key); value != "" {
			out.Set(key, value)
		}
	}
	return out
}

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

// RewriteHTMLPreview inlines local raster images and/or rewrites relative
// .html/.htm links to query-relative URLs targeting the active preview endpoint.
// Documents without matching references are returned unmodified.
func RewriteHTMLPreview(document []byte, opts HTMLPreviewOptions) []byte {
	const maxFiles = 64
	const maxEmbeddedBytes = 16 << 20

	rel := path.Clean(strings.ReplaceAll(opts.Relative, "\\", "/"))
	validRel := fs.ValidPath(rel) && rel != "."

	var directory *os.Root
	if opts.InlineImages && validRel && opts.Root != "" {
		if parent, err := os.OpenRoot(opts.Root); err == nil {
			defer parent.Close()
			if dir, err := parent.OpenRoot(filepath.Dir(filepath.FromSlash(rel))); err == nil {
				defer dir.Close()
				directory = dir
			}
		}
	}

	canRewriteLinks := opts.Query != nil && validRel
	if directory == nil && !canRewriteLinks {
		return document
	}

	var rawDirChecked, rawDirMatches bool
	cache := make(map[string]string)
	remaining := maxEmbeddedBytes
	var out bytes.Buffer
	unchanged := 0
	rewroteLinks := false
	bodyClose := -1
	htmlClose := -1

	tokens := html.NewTokenizer(bytes.NewReader(document))
	offset := 0
	for {
		kind := tokens.Next()
		start := offset
		offset += len(tokens.Raw())
		if kind == html.ErrorToken {
			break
		}
		if kind == html.EndTagToken {
			name, _ := tokens.TagName()
			switch string(name) {
			case "body":
				bodyClose = start
			case "html":
				htmlClose = start
			}
			continue
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		token := tokens.Token()
		key := previewRefAttr(token.Data)
		if key == "" {
			continue
		}
		for index, attr := range token.Attr {
			if attr.Key != key {
				continue
			}
			if directory != nil && remaining > 0 {
				if name := relativeRasterPath(attr.Val); name != "" {
					data, seen := cache[name]
					if !seen && len(cache) < maxFiles {
						data = readPreviewRaster(directory, name, remaining)
						cache[name] = data
					}
					if data != "" && len(data) <= remaining {
						remaining -= len(data)
						token.Attr[index].Val = data
						out.Write(document[unchanged:start])
						out.WriteString(token.String())
						unchanged = offset
					}
					break
				}
			}
			if token.Data == "a" && canRewriteLinks && !hasHTMLAttr(token, "download") {
				cleanLink, targetRel, fragment := relativeHTMLLink(attr.Val, rel)
				if targetRel != "" && (!opts.OnlySelfLink || targetRel == rel) {
					targetPath := resolvePreviewTargetPath(opts, rel, cleanLink, targetRel, &rawDirChecked, &rawDirMatches)
					query := maps.Clone(opts.Query)
					if query == nil {
						query = make(url.Values, 1)
					}
					query.Set("path", targetPath)
					token.Attr[index].Val = "?" + query.Encode() + fragment
					if !hasHTMLAttr(token, previewLinkAttr) {
						token.Attr = append(token.Attr, html.Attribute{Key: previewLinkAttr})
					}
					out.Write(document[unchanged:start])
					out.WriteString(token.String())
					unchanged = offset
					rewroteLinks = true
				}
			}
			break
		}
	}

	if unchanged == 0 {
		return document
	}
	if rewroteLinks && opts.InjectNavScript {
		insertAt := len(document)
		if bodyClose >= unchanged {
			insertAt = bodyClose
		} else if htmlClose >= unchanged {
			insertAt = htmlClose
		}
		out.Write(document[unchanged:insertAt])
		out.WriteString(htmlPreviewNavScript)
		out.Write(document[insertAt:])
		return out.Bytes()
	}
	out.Write(document[unchanged:])
	return out.Bytes()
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

func hasHTMLAttr(token html.Token, key string) bool {
	for _, attr := range token.Attr {
		if attr.Key == key {
			return true
		}
	}
	return false
}

func relativeHTMLLink(raw, currentRel string) (cleanLink, targetRel, fragment string) {
	raw = strings.TrimSpace(raw)
	if len(raw) == 0 || len(raw) > 4096 || strings.ContainsAny(raw, "\x00\r\n") {
		return "", "", ""
	}
	link, err := url.Parse(raw)
	if err != nil || link.IsAbs() || link.Host != "" || link.Path == "" ||
		strings.HasPrefix(link.Path, "/") || strings.HasSuffix(link.Path, "/") ||
		strings.ContainsAny(link.Path, "\\:\x00\r\n") {
		return "", "", ""
	}
	cleanLink = path.Clean(link.Path)
	joined := path.Clean(path.Join(path.Dir(currentRel), link.Path))
	if !fs.ValidPath(joined) || joined == "." {
		return "", "", ""
	}
	switch strings.ToLower(path.Ext(joined)) {
	case ".html", ".htm":
	default:
		return "", "", ""
	}
	if link.Fragment != "" {
		fragment = "#" + link.EscapedFragment()
	}
	return cleanLink, joined, fragment
}

func resolvePreviewTargetPath(opts HTMLPreviewOptions, currentRel, cleanLink, targetRel string, rawDirChecked, rawDirMatches *bool) string {
	if !opts.PreserveAbsPath {
		return targetRel
	}
	raw := strings.TrimSpace(opts.RawPath)
	isHome := strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, `~\`)
	isAbs := isHome || filepath.IsAbs(raw) || windowsDrivePrefix(strings.ReplaceAll(raw, "\\", "/")) != ""
	if !isAbs {
		if raw == "" || path.Clean(strings.ReplaceAll(raw, "\\", "/")) == currentRel {
			return targetRel
		}
		return filepath.ToSlash(filepath.Join(opts.Root, filepath.FromSlash(targetRel)))
	}
	// Preserve the request's ~/ or uncanonicalized directory prefix (e.g. /var vs /private/var)
	// only when the link stays within the current directory and both point to the same canonical dir.
	if fs.ValidPath(cleanLink) && cleanLink != "." {
		if !*rawDirChecked {
			*rawDirChecked = true
			*rawDirMatches = sameCanonicalDir(raw, isHome, opts.Root, currentRel)
		}
		if *rawDirMatches {
			if isHome {
				sub := strings.ReplaceAll(raw[2:], "\\", "/")
				joinedSub := path.Clean(path.Join(path.Dir(sub), cleanLink))
				if fs.ValidPath(joinedSub) && joinedSub != "." {
					return "~/" + joinedSub
				}
			} else {
				slashRaw := strings.ReplaceAll(raw, "\\", "/")
				drive := windowsDrivePrefix(slashRaw)
				rest := slashRaw[len(drive):]
				return drive + path.Clean(path.Join(path.Dir(rest), cleanLink))
			}
		}
	}
	return filepath.ToSlash(filepath.Join(opts.Root, filepath.FromSlash(targetRel)))
}

func sameCanonicalDir(raw string, isHome bool, root, currentRel string) bool {
	expanded := raw
	if isHome {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return false
		}
		expanded = filepath.Join(home, filepath.FromSlash(strings.ReplaceAll(raw[2:], "\\", "/")))
	} else {
		expanded = filepath.FromSlash(strings.ReplaceAll(raw, "\\", "/"))
	}
	rawDir, err := filepath.EvalSymlinks(filepath.Dir(expanded))
	if err != nil {
		return false
	}
	targetDir, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(path.Dir(currentRel))))
	if err != nil {
		return false
	}
	return rawDir == targetDir
}

func windowsDrivePrefix(slashPath string) string {
	if len(slashPath) >= 3 &&
		((slashPath[0] >= 'a' && slashPath[0] <= 'z') || (slashPath[0] >= 'A' && slashPath[0] <= 'Z')) &&
		slashPath[1] == ':' && slashPath[2] == '/' {
		return slashPath[:2]
	}
	return ""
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

func readPreviewRaster(directory *os.Root, name string, remaining int) string {
	limit := int64(remaining / 4 * 3)
	info, err := directory.Stat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return ""
	}
	file, err := directory.Open(name)
	if err != nil {
		return ""
	}
	defer file.Close()
	if opened, err := file.Stat(); err != nil || !os.SameFile(info, opened) {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) > limit {
		return ""
	}
	mime := http.DetectContentType(data)
	if !strings.HasPrefix(mime, "image/") || len("data:;base64,")+len(mime)+base64.StdEncoding.EncodedLen(len(data)) > remaining {
		return ""
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
}
