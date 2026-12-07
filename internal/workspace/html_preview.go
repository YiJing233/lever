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

const (
	previewLinkAttr     = "data-lever-preview-link"
	previewFrameAttr    = "data-lever-preview-frame"
	previewFrameRawAttr = "data-lever-preview-src"

	maxInlineFrameDepth = 3
	maxInlineFrames     = 8
	defaultFrameBudget  = 8 << 20
)

// htmlPreviewNavScript forwards clicks on server-rewritten and dynamic relative
// HTML links to the host frame (or parent preview frame / named sibling iframe)
// so parent-initiated navigation preserves same-site auth cookies across
// browsers and keeps preview titles/actions in sync.
const htmlPreviewNavScript = `<script>(function(){if(window.parent===window)return;function isRelHtml(raw){if(typeof raw!=="string")return false;var s=raw.trim();if(!s||s.length>4096||/[\u0000-\u001f\u007f]/.test(s))return false;if(s[0]==="?"||s[0]==="#"||s[0]==="/"||s.indexOf("\\")>=0||s.indexOf(":")>=0)return false;var p=s.split("#",1)[0].split("?",1)[0];return p.length>0&&p[p.length-1]!=="/"&&/\.html?$/i.test(p);}document.addEventListener("click",function(e){if(e.defaultPrevented||e.button!==0||e.metaKey||e.ctrlKey||e.shiftKey||e.altKey)return;var a=e.target&&e.target.closest&&e.target.closest("a[href]");if(!a||a.hasAttribute("download"))return;var h=a.getAttribute("href");if(!h)return;var rewritten=a.hasAttribute("` + previewLinkAttr + `")&&h[0]==="?";if(!rewritten&&!isRelHtml(h))return;var t=(a.getAttribute("target")||"").trim();var tl=t.toLowerCase();if(tl&&tl!=="_self"&&tl!=="_parent"&&tl!=="_top"&&tl!=="_blank"){var load=window.__leverLoadPreviewFrame;if(typeof load!=="function")return;var list=document.getElementsByTagName("iframe");for(var i=0;i<list.length;i++){if(list[i].getAttribute("name")===t){e.preventDefault();load(list[i],h);return;}}return;}e.preventDefault();var msg={type:"lever:html-preview-navigate",href:h};if(tl&&tl!=="_self")msg.target=tl;window.parent.postMessage(msg,"*");});})();</script>`

// htmlPreviewFrameScript resolves static and dynamic relative HTML <iframe src>
// references via the authenticated parent frame and loads them into srcdoc,
// preserving the opaque sandbox origin and strict default-src 'none' CSP.
const htmlPreviewFrameScript = `<script>(function(){if(window.parent===window)return;var NAV="lever:html-preview-navigate",REQ="lever:html-preview-frame",RES="lever:html-preview-frame-result",HASH="lever:html-preview-hash",FA="` + previewFrameAttr + `",RA="` + previewFrameRawAttr + `",MAX_DEPTH=4;var srcDesc=Object.getOwnPropertyDescriptor(HTMLIFrameElement.prototype,"src"),srcdocDesc=Object.getOwnPropertyDescriptor(HTMLIFrameElement.prototype,"srcdoc");var nSrcGet=srcDesc&&srcDesc.get,nSrcSet=srcDesc&&srcDesc.set,nSrcdocSet=srcdocDesc&&srcdocDesc.set;var nSetAttr=Element.prototype.setAttribute,nGetAttr=Element.prototype.getAttribute,nRemAttr=Element.prototype.removeAttribute;var seq=0,pending=Object.create(null),latest=new WeakMap(),bases=new WeakMap(),rawSrcs=new WeakMap();function isRelHtml(raw){if(typeof raw!=="string")return false;var s=raw.trim();if(!s||s.length>4096||/[\u0000-\u001f\u007f]/.test(s))return false;if(s[0]==="?"||s[0]==="#"||s[0]==="/"||s.indexOf("\\")>=0||s.indexOf(":")>=0)return false;var p=s.split("#",1)[0].split("?",1)[0];return p.length>0&&p[p.length-1]!=="/"&&/\.html?$/i.test(p);}function findFrame(win){if(!win)return null;var list=document.getElementsByTagName("iframe");for(var i=0;i<list.length;i++)if(list[i].contentWindow===win)return list[i];return null;}function applySrcdoc(frame,html,hash,reqId){if(hash){frame.addEventListener("load",function onLoad(){frame.removeEventListener("load",onLoad);if(latest.get(frame)!==reqId)return;try{if(frame.contentWindow)frame.contentWindow.postMessage({type:HASH,hash:hash},"*");}catch(_){}});}if(nSrcdocSet)nSrcdocSet.call(frame,html);else nSetAttr.call(frame,"srcdoc",html);}function clearManaged(frame,dropSrcdoc){latest.set(frame,"c"+(++seq));rawSrcs.delete(frame);bases.delete(frame);nRemAttr.call(frame,FA);nRemAttr.call(frame,RA);if(dropSrcdoc)nRemAttr.call(frame,"srcdoc");}function requestFrame(frame,href,base){var id="f"+(++seq);latest.set(frame,id);pending[id]={frame:frame};var msg={type:REQ,id:id,href:href,depth:1};if(base)msg.base=base;window.parent.postMessage(msg,"*");}function setManagedSrc(frame,val,isAttr){var s=String(val==null?"":val);if(isRelHtml(s)){rawSrcs.set(frame,s);nRemAttr.call(frame,"src");nRemAttr.call(frame,FA);nSetAttr.call(frame,RA,s);requestFrame(frame,s);return;}clearManaged(frame,true);if(isAttr)nSetAttr.call(frame,"src",s);else if(nSrcSet)nSrcSet.call(frame,val);}if(srcDesc&&srcDesc.configurable&&nSrcSet){Object.defineProperty(HTMLIFrameElement.prototype,"src",{configurable:true,enumerable:srcDesc.enumerable,get:function(){if(rawSrcs.has(this))return rawSrcs.get(this);var raw=nGetAttr.call(this,RA);if(raw!==null)return raw;return nSrcGet?nSrcGet.call(this):"";},set:function(val){setManagedSrc(this,val,false);}});}if(srcdocDesc&&srcdocDesc.configurable&&nSrcdocSet){Object.defineProperty(HTMLIFrameElement.prototype,"srcdoc",{configurable:true,enumerable:srcdocDesc.enumerable,get:srcdocDesc.get,set:function(val){clearManaged(this,false);nSrcdocSet.call(this,val);}});}Element.prototype.setAttribute=function(name,val){if(this instanceof HTMLIFrameElement&&typeof name==="string"){var low=name.toLowerCase();if(low==="src"){setManagedSrc(this,val,true);return;}if(low==="srcdoc"){clearManaged(this,false);}}return nSetAttr.call(this,name,val);};Element.prototype.removeAttribute=function(name){if(this instanceof HTMLIFrameElement&&typeof name==="string"&&name.toLowerCase()==="src"){if(rawSrcs.has(this)||this.hasAttribute(FA)||this.hasAttribute(RA))clearManaged(this,true);}return nRemAttr.call(this,name);};window.addEventListener("message",function(e){var d=e.data;if(!d||typeof d!=="object")return;if(e.source===window.parent){if(d.type===RES&&typeof d.id==="string"){var entry=pending[d.id];if(!entry)return;delete pending[d.id];if(entry.source){try{entry.source.postMessage({type:RES,id:entry.origId,ok:!!d.ok,html:typeof d.html==="string"?d.html:"",base:typeof d.base==="string"?d.base:"",hash:typeof d.hash==="string"?d.hash:""},"*");}catch(_){}return;}var f=entry.frame;if(!f||latest.get(f)!==d.id)return;if(d.ok&&typeof d.html==="string"){if(typeof d.base==="string"&&d.base)bases.set(f,d.base);else bases.delete(f);applySrcdoc(f,d.html,typeof d.hash==="string"?d.hash:"",d.id);}else{bases.delete(f);if(typeof d.html==="string"&&d.html)applySrcdoc(f,d.html,"",d.id);}}return;}var child=findFrame(e.source);if(!child)return;if(d.type===REQ&&typeof d.id==="string"&&typeof d.href==="string"){var nextDepth=(typeof d.depth==="number"&&d.depth>=1?Math.floor(d.depth):1)+1;if(nextDepth>MAX_DEPTH+1){try{e.source.postMessage({type:RES,id:d.id,ok:false,html:""},"*");}catch(_){}return;}var fid="f"+(++seq);pending[fid]={source:e.source,origId:d.id};var fwd={type:REQ,id:fid,href:d.href,depth:nextDepth};var b=typeof d.base==="string"&&d.base?d.base:bases.get(child);if(b)fwd.base=b;window.parent.postMessage(fwd,"*");return;}if(d.type===NAV&&typeof d.href==="string"){var t=typeof d.target==="string"?d.target.toLowerCase():"";var childBase=typeof d.base==="string"&&d.base?d.base:bases.get(child);if(!t||t==="_self"){if(d.href[0]!=="?"){rawSrcs.set(child,d.href);nSetAttr.call(child,RA,d.href);}requestFrame(child,d.href,childBase);return;}var navMsg={type:NAV,href:d.href};if(t==="_top"||t==="_blank")navMsg.target=t;if(childBase)navMsg.base=childBase;window.parent.postMessage(navMsg,"*");}});function inspect(f){if(f.hasAttribute("srcdoc"))return;var pf=nGetAttr.call(f,FA);if(pf){var raw=nGetAttr.call(f,RA);if(raw)rawSrcs.set(f,raw);nRemAttr.call(f,FA);requestFrame(f,pf);return;}var s=nGetAttr.call(f,"src");if(s&&isRelHtml(s)){rawSrcs.set(f,s);nRemAttr.call(f,"src");nSetAttr.call(f,RA,s);requestFrame(f,s);}}function scan(root){if(!root)return;if(root instanceof HTMLIFrameElement){inspect(root);return;}if(!root.getElementsByTagName)return;var list=root.getElementsByTagName("iframe");for(var i=0;i<list.length;i++)inspect(list[i]);}try{Object.defineProperty(window,"__leverLoadPreviewFrame",{value:function(f,h){if(h[0]!=="?"){rawSrcs.set(f,h);nSetAttr.call(f,RA,h);}requestFrame(f,h);}});}catch(_){}scan(document);if(typeof MutationObserver==="function"&&document.documentElement){new MutationObserver(function(muts){for(var i=0;i<muts.length;i++){var m=muts[i];if(m.type==="attributes"){if(m.target instanceof HTMLIFrameElement)inspect(m.target);continue;}var added=m.addedNodes;for(var j=0;j<added.length;j++)if(added[j]&&added[j].nodeType===1)scan(added[j]);}}).observe(document.documentElement,{childList:true,subtree:true,attributes:true,attributeFilter:["src"]});}})();</script>`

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
	AllowFrames     bool       // rewrite relative .html/.htm <iframe src> for host-mediated srcdoc loading when InjectNavScript is set
	InlineFrames    bool       // inline static relative .html/.htm <iframe src> into srcdoc for no-script previews
	MaxFrameBytes   int        // total byte-growth budget for InlineFrames (0 uses defaultFrameBudget)
	OpenFrame       func(targetRel string) (*os.File, string, error)
	InjectNavScript bool // append htmlPreviewNavScript (and htmlPreviewFrameScript when AllowFrames is active)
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

type inlineFrameState struct {
	depth     int
	count     int
	remaining int
	seen      map[string]bool
}

// RewriteHTMLPreview inlines local raster images, rewrites relative .html/.htm
// links and <iframe> embeds to query-relative URLs targeting the active preview
// endpoint, or inlines static relative <iframe> documents into srcdoc when
// scripts are disabled. Documents without matching references are returned
// unmodified.
func RewriteHTMLPreview(document []byte, opts HTMLPreviewOptions) []byte {
	var frameState *inlineFrameState
	if opts.InlineFrames && !opts.InjectNavScript && !opts.OnlySelfLink && (opts.OpenFrame != nil || opts.Root != "") {
		budget := opts.MaxFrameBytes
		if budget == 0 {
			budget = defaultFrameBudget
		}
		if budget > 0 {
			frameState = &inlineFrameState{
				remaining: budget,
				seen:      make(map[string]bool),
			}
		}
	}
	return rewriteHTMLPreview(document, opts, frameState)
}

func rewriteHTMLPreview(document []byte, opts HTMLPreviewOptions, frameState *inlineFrameState) []byte {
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
	canRewriteFrames := opts.AllowFrames && opts.InjectNavScript && !opts.OnlySelfLink && canRewriteLinks
	canInlineFrames := frameState != nil && validRel && frameState.depth < maxInlineFrameDepth && frameState.remaining > 0 && frameState.count < maxInlineFrames
	if directory == nil && !canRewriteLinks && !canInlineFrames {
		return document
	}
	if frameState != nil && validRel {
		frameState.seen[rel] = true
		defer delete(frameState.seen, rel)
	}

	var rawDirChecked, rawDirMatches bool
	cache := make(map[string]string)
	remaining := maxEmbeddedBytes
	if frameState != nil && frameState.depth > 0 {
		remaining = min(remaining, frameState.remaining)
	}
	var out bytes.Buffer
	unchanged := 0
	rewroteLinks := false
	rewroteFrames := false
	hasIframe := false
	hasScriptIframe := false
	inScript := false
	bodyClose := -1
	htmlClose := -1

	tokens := html.NewTokenizer(bytes.NewReader(document))
	offset := 0
	for {
		kind := tokens.Next()
		start := offset
		raw := tokens.Raw()
		offset += len(raw)
		if kind == html.ErrorToken {
			break
		}
		if kind == html.TextToken {
			if inScript && canRewriteFrames && !hasScriptIframe && containsASCIIFold(raw, "iframe") {
				hasScriptIframe = true
			}
			continue
		}
		if kind == html.EndTagToken {
			name, _ := tokens.TagName()
			switch string(name) {
			case "script":
				inScript = false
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
		if token.Data == "script" {
			if kind == html.StartTagToken {
				inScript = true
			}
			continue
		}
		if token.Data == "iframe" {
			hasIframe = true
			if !hasHTMLAttr(token, "srcdoc") && (canRewriteFrames || canInlineFrames) {
				if srcVal, ok := firstHTMLAttr(token, "src"); ok {
					cleanLink, targetRel, fragment := relativeHTMLLink(srcVal, rel)
					if targetRel != "" && (!opts.OnlySelfLink || targetRel == rel) {
						if canRewriteFrames {
							targetPath := resolvePreviewTargetPath(opts, rel, cleanLink, targetRel, &rawDirChecked, &rawDirMatches)
							query := maps.Clone(opts.Query)
							if query == nil {
								query = make(url.Values, 1)
							}
							query.Set("path", targetPath)
							token.Attr = stripHTMLAttrs(token.Attr, "src", previewFrameAttr, previewFrameRawAttr)
							token.Attr = append(token.Attr,
								html.Attribute{Key: previewFrameAttr, Val: "?" + query.Encode() + fragment},
								html.Attribute{Key: previewFrameRawAttr, Val: srcVal},
							)
							out.Write(document[unchanged:start])
							out.WriteString(token.String())
							unchanged = offset
							rewroteFrames = true
						} else if canInlineFrames && !frameState.seen[targetRel] && frameState.count < maxInlineFrames && frameState.remaining > 0 {
							if rendered, ok := inlinePreviewFrame(token, offset-start, opts, rel, cleanLink, targetRel, &rawDirChecked, &rawDirMatches, frameState); ok {
								out.Write(document[unchanged:start])
								out.WriteString(rendered)
								unchanged = offset
							}
						}
					}
				}
			}
			continue
		}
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

	needFrame := canRewriteFrames && (rewroteFrames || hasIframe || hasScriptIframe)
	needNav := opts.InjectNavScript && (rewroteLinks || needFrame)
	if unchanged == 0 && !needNav && !needFrame {
		return document
	}
	if needNav || needFrame {
		insertAt := len(document)
		if bodyClose >= unchanged {
			insertAt = bodyClose
		} else if htmlClose >= unchanged {
			insertAt = htmlClose
		}
		out.Write(document[unchanged:insertAt])
		if needNav {
			out.WriteString(htmlPreviewNavScript)
		}
		if needFrame {
			out.WriteString(htmlPreviewFrameScript)
		}
		out.Write(document[insertAt:])
		return out.Bytes()
	}
	out.Write(document[unchanged:])
	return out.Bytes()
}

func inlinePreviewFrame(
	token html.Token,
	rawLen int,
	opts HTMLPreviewOptions,
	currentRel, cleanLink, targetRel string,
	rawDirChecked, rawDirMatches *bool,
	state *inlineFrameState,
) (string, bool) {
	openFn := opts.OpenFrame
	if openFn == nil {
		openFn = func(rel string) (*os.File, string, error) {
			return OpenAsset(opts.Root, rel)
		}
	}
	file, mediaType, err := openFn(targetRel)
	if err != nil {
		return "", false
	}
	defer file.Close()
	if mediaType != "text/html" {
		return "", false
	}
	limit := min(int64(MaxFileBytes), int64(state.remaining+rawLen))
	if limit <= 0 {
		return "", false
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return "", false
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) > limit {
		return "", false
	}

	childOpts := opts
	childOpts.Relative = targetRel
	childOpts.RawPath = resolvePreviewTargetPath(opts, currentRel, cleanLink, targetRel, rawDirChecked, rawDirMatches)
	childOpts.InjectNavScript = false
	childOpts.AllowFrames = false
	childState := &inlineFrameState{
		depth:     state.depth + 1,
		count:     state.count + 1,
		remaining: max(0, state.remaining-len(data)+rawLen),
		seen:      state.seen,
	}
	rewritten := rewriteHTMLPreview(data, childOpts, childState)

	attrs := stripHTMLAttrs(token.Attr, "src", "srcdoc")
	attrs = append(attrs, html.Attribute{Key: "srcdoc", Val: string(rewritten)})
	token.Attr = attrs
	rendered := token.String()
	growth := max(0, len(rendered)-rawLen)
	if growth > state.remaining {
		return "", false
	}
	state.remaining -= growth
	state.count = childState.count
	return rendered, true
}

func firstHTMLAttr(token html.Token, key string) (string, bool) {
	for _, attr := range token.Attr {
		if attr.Key == key {
			return attr.Val, true
		}
	}
	return "", false
}

func stripHTMLAttrs(attrs []html.Attribute, keys ...string) []html.Attribute {
	out := make([]html.Attribute, 0, len(attrs))
	for _, attr := range attrs {
		skip := false
		for _, key := range keys {
			if attr.Key == key {
				skip = true
				break
			}
		}
		if !skip {
			out = append(out, attr)
		}
	}
	return out
}

func containsASCIIFold(haystack []byte, lowerNeedle string) bool {
	n := len(lowerNeedle)
	if n == 0 || len(haystack) < n {
		return false
	}
	for i := 0; i <= len(haystack)-n; i++ {
		matched := true
		for j := 0; j < n; j++ {
			b := haystack[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != lowerNeedle[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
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
