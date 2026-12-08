package httpapi

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"lever/internal/app"
	"lever/internal/workspace"
)

//go:embed visualization_head.html
var visualizationHead string

func isHTMLAssetPath(name string) bool {
	ext := filepath.Ext(name)
	return strings.EqualFold(ext, ".html") || strings.EqualFold(ext, ".htm")
}

func escapePreviewAssetPath(rel string) string {
	clean := path.Clean(strings.ReplaceAll(rel, "\\", "/"))
	clean = strings.TrimPrefix(clean, "/")
	if clean == "" || clean == "." {
		return ""
	}
	parts := strings.Split(clean, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

// redirectPreviewLocation writes a relative 302 Location header verbatim so the
// browser resolves it against the request path across local, remote-node, and
// Hub URL prefixes (unlike http.Redirect, which rewrites relative paths to /...).
func redirectPreviewLocation(w http.ResponseWriter, relativeLocation string) {
	w.Header().Set("Location", relativeLocation)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusFound)
}

func writePreviewUnavailable(w http.ResponseWriter, r *http.Request, asset string, status int) {
	dest := r.Header.Get("Sec-Fetch-Dest")
	if isHTMLAssetPath(asset) || dest == "iframe" || dest == "document" || strings.Contains(r.Header.Get("Accept"), "text/html") {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `<p role="alert">HTML preview is unavailable.</p>`)
		return
	}
	http.Error(w, http.StatusText(status), status)
}

func servePreviewFileAsset(w http.ResponseWriter, r *http.Request, root, asset string, visualization bool) {
	asset = strings.TrimPrefix(strings.ReplaceAll(asset, "\\", "/"), "/")
	if asset == "" {
		asset = "index.html"
	} else if strings.HasSuffix(asset, "/") {
		asset += "index.html"
	}
	file, mediaType, err := workspace.OpenAsset(root, asset)
	if errors.Is(err, workspace.ErrDirectory) {
		if !strings.HasSuffix(r.URL.Path, "/") {
			redirectPreviewLocation(w, url.PathEscape(path.Base(asset))+"/")
			return
		}
		asset = path.Join(asset, "index.html")
		file, mediaType, err = workspace.OpenAsset(root, asset)
	}
	if err != nil {
		writePreviewUnavailable(w, r, asset, http.StatusNotFound)
		return
	}
	defer file.Close()

	ct := workspace.PreviewMediaType(asset, mediaType)
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")

	if visualization && isHTMLAssetPath(asset) {
		info, statErr := file.Stat()
		if statErr != nil {
			writePreviewUnavailable(w, r, asset, http.StatusNotFound)
			return
		}
		if info.Size() > workspace.MaxFileBytes {
			writePreviewUnavailable(w, r, asset, http.StatusRequestEntityTooLarge)
			return
		}
		data, readErr := io.ReadAll(io.LimitReader(file, workspace.MaxFileBytes+1))
		if readErr != nil || len(data) > workspace.MaxFileBytes {
			writePreviewUnavailable(w, r, asset, http.StatusRequestEntityTooLarge)
			return
		}
		_, _ = io.WriteString(w, visualizationHead)
		_, _ = w.Write(data)
		return
	}

	http.ServeContent(w, r, "", time.Time{}, file)
}

type visualizationPreviewScope struct {
	Run     string `json:"r,omitempty"`
	RootKey string `json:"k"`
}

func encodeVisualizationScope(run, rootKey string) string {
	raw, _ := json.Marshal(visualizationPreviewScope{Run: run, RootKey: rootKey})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeVisualizationScope(encoded string) (visualizationPreviewScope, bool) {
	var scope visualizationPreviewScope
	if encoded == "" || len(encoded) > 1024 {
		return scope, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || json.Unmarshal(raw, &scope) != nil || scope.RootKey == "" {
		return scope, false
	}
	return scope, true
}

func (s *Server) chatPreview(w http.ResponseWriter, r *http.Request) {
	s.serveChatPreview(w, r, r.PathValue("run"), r.URL.Query().Get("kind"))
}

func (s *Server) serveChatPreview(w http.ResponseWriter, r *http.Request, run, kind string) {
	rawPath := r.URL.Query().Get("path")
	image := kind == "image"
	if !image {
		if (kind != "html" && kind != "visualization") || !isHTMLAssetPath(rawPath) {
			http.NotFound(w, r)
			return
		}
	}
	visualization := kind == "visualization"
	var root app.PreviewRoot
	var relative string
	err := os.ErrNotExist

	if id := r.PathValue("attachment"); id != "" {
		file, lookupErr := s.App.Attachment(r.Context(), id)
		if lookupErr != nil || kind != "html" || rawPath != file.Name {
			http.NotFound(w, r)
			return
		}
		root = app.PreviewRoot{Dir: filepath.Dir(s.App.AttachmentPath(file))}
		relative, err = file.Name, nil
	} else if id := r.PathValue("provider"); id != "" {
		root, relative, err = s.App.ResolveSharedPreview(r.Context(), id, r.PathValue("id"), rawPath, image)
	} else if run != "" {
		root, relative, err = s.App.ResolveRunPreview(r.Context(), run, rawPath, image)
	}
	if visualization && err != nil {
		root, relative, err = s.App.ResolveVisualizationArtifact(r.Context(), rawPath)
		if err == nil {
			run = ""
		}
	}
	if image {
		if err != nil {
			http.NotFound(w, r)
			return
		}
		serveImageAsset(w, r, root.Dir, relative)
		return
	}

	download := r.URL.Query().Get("download") == "true"
	if download || r.URL.Query().Get("info") == "true" {
		if err == nil {
			file, _, openErr := workspace.OpenAsset(root.Dir, relative)
			if openErr == nil {
				defer file.Close()
				if download {
					w.Header().Set("Content-Type", "application/octet-stream")
					w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(relative)}))
					w.Header().Set("X-Content-Type-Options", "nosniff")
					w.Header().Set("Cache-Control", "no-store")
					http.ServeContent(w, r, "", time.Time{}, file)
					return
				}
				info := struct {
					Path        string `json:"path"`
					NeedsImages bool   `json:"needsImages,omitempty"`
				}{Path: filepath.Join(root.Dir, filepath.FromSlash(relative))}
				if r.PathValue("attachment") != "" {
					info.NeedsImages = workspace.HasRelativePreviewRasters(io.LimitReader(file, workspace.MaxFileBytes))
				}
				respond(w, info, nil)
				return
			}
		}
		http.NotFound(w, r)
		return
	}

	if err != nil {
		writePreviewUnavailable(w, r, rawPath, http.StatusNotFound)
		return
	}
	file, _, openErr := workspace.OpenAsset(root.Dir, relative)
	if openErr != nil {
		writePreviewUnavailable(w, r, rawPath, http.StatusNotFound)
		return
	}
	info, statErr := file.Stat()
	file.Close()
	if statErr != nil {
		writePreviewUnavailable(w, r, rawPath, http.StatusNotFound)
		return
	}
	if visualization && info.Size() > workspace.MaxFileBytes {
		writePreviewUnavailable(w, r, rawPath, http.StatusRequestEntityTooLarge)
		return
	}

	escaped := escapePreviewAssetPath(relative)
	if r.PathValue("attachment") != "" {
		redirectPreviewLocation(w, "preview/fs/"+escaped)
		return
	}
	if r.PathValue("run") == "" && r.PathValue("provider") == "" {
		scopeKey := encodeVisualizationScope(run, root.Key)
		redirectPreviewLocation(w, "visualizations/fs/"+scopeKey+"/"+escaped)
		return
	}
	prefix := "preview/fs/"
	if visualization {
		prefix = "preview/viz/"
	}
	redirectPreviewLocation(w, prefix+root.Key+"/"+escaped)
}

func (s *Server) chatPreviewAsset(visualization bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rootKey := r.PathValue("rootKey")
		asset := r.PathValue("asset")
		var rootDir string
		var err error
		if providerID := r.PathValue("provider"); providerID != "" {
			rootDir, err = s.App.SharedPreviewRootByKey(r.Context(), providerID, r.PathValue("id"), rootKey)
		} else if runID := r.PathValue("run"); runID != "" {
			if visualization && strings.HasPrefix(rootKey, "v") {
				rootDir, err = s.App.VisualizationRootByKey(r.Context(), rootKey)
			} else {
				rootDir, err = s.App.RunPreviewRootByKey(r.Context(), runID, rootKey)
			}
		} else {
			err = os.ErrNotExist
		}
		if err != nil {
			writePreviewUnavailable(w, r, asset, http.StatusNotFound)
			return
		}
		servePreviewFileAsset(w, r, rootDir, asset, visualization)
	}
}

func (s *Server) visualizationPreviewAsset(w http.ResponseWriter, r *http.Request) {
	asset := r.PathValue("asset")
	scope, ok := decodeVisualizationScope(r.PathValue("scopeKey"))
	if !ok {
		writePreviewUnavailable(w, r, asset, http.StatusNotFound)
		return
	}
	var rootDir string
	var err error
	if scope.Run != "" && !strings.HasPrefix(scope.RootKey, "v") {
		rootDir, err = s.App.RunPreviewRootByKey(r.Context(), scope.Run, scope.RootKey)
	} else {
		rootDir, err = s.App.VisualizationRootByKey(r.Context(), scope.RootKey)
	}
	if err != nil {
		writePreviewUnavailable(w, r, asset, http.StatusNotFound)
		return
	}
	servePreviewFileAsset(w, r, rootDir, asset, true)
}

func (s *Server) attachmentPreviewAsset(w http.ResponseWriter, r *http.Request) {
	asset := strings.TrimPrefix(r.PathValue("asset"), "/")
	file, err := s.App.Attachment(r.Context(), r.PathValue("attachment"))
	if err != nil || !isHTMLAssetPath(file.Name) || asset != file.Name {
		writePreviewUnavailable(w, r, asset, http.StatusNotFound)
		return
	}
	full := s.App.AttachmentPath(file)
	servePreviewFileAsset(w, r, filepath.Dir(full), file.Name, false)
}
