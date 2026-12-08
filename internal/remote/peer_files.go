package remote

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"lever/internal/app"
	"lever/internal/model"
	"lever/internal/store"
	"lever/internal/workspace"
)

type peerFilePreviewScope struct {
	Root string `json:"r,omitempty"`
}

func encodePeerFilePreviewScope(root string) string {
	if root == "" {
		return "_"
	}
	raw, _ := json.Marshal(peerFilePreviewScope{Root: root})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodePeerFilePreviewScope(encoded string) (string, bool) {
	if encoded == "_" {
		return "", true
	}
	if encoded == "" || len(encoded) > 1024 {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", false
	}
	var scope peerFilePreviewScope
	if json.Unmarshal(raw, &scope) != nil {
		return "", false
	}
	return scope.Root, true
}

func encodePeerHostPreviewRoot(dir string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(dir))
}

func decodePeerHostPreviewRoot(encoded string) (string, bool) {
	if encoded == "" || len(encoded) > 8192 {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", false
	}
	dir := string(raw)
	if !filepath.IsAbs(dir) || strings.ContainsRune(dir, 0) {
		return "", false
	}
	return dir, true
}

func escapePeerPreviewPath(rel string) string {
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

func isBrowserHTMLPreviewRequest(r *http.Request) bool {
	dest := r.Header.Get("Sec-Fetch-Dest")
	return dest == "iframe" || dest == "document"
}

func redirectPeerPreview(w http.ResponseWriter, relativeLocation string) {
	w.Header().Set("Location", relativeLocation)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusFound)
}

func (q *peerRequest) fileRoot(r *http.Request) (string, string, error) {
	a, err := store.Get[model.Agent](r.Context(), q.host.App.Store.DB, "SELECT data FROM agents WHERE id=?", r.PathValue("id"))
	if err != nil {
		return "", "", err
	}
	root, err := workspace.Root(a.Profile.Scope, r.URL.Query().Get("root"))
	if err != nil {
		return "", "", os.ErrPermission
	}
	dataDir, err := workspace.Canonical(q.host.App.Store.Dir)
	return root, dataDir, err
}

func (q *peerRequest) files(_ http.ResponseWriter, r *http.Request) (any, error) {
	root, dataDir, err := q.fileRoot(r)
	if err != nil {
		return nil, err
	}
	return workspace.PeerList(r.Context(), root, r.URL.Query().Get("path"), dataDir)
}

func (q *peerRequest) file(w http.ResponseWriter, r *http.Request) (any, error) {
	root, dataDir, err := q.fileRoot(r)
	if err != nil {
		return nil, err
	}
	query := r.URL.Query()
	if expected := query.Get("rootPath"); expected != "" && expected != root {
		return nil, &app.Error{Status: 409, Message: "Workspace changed. Reopen the file."}
	}
	if r.Method == http.MethodGet && (query.Get("raw") == "true" || query.Get("asset") == "true" || query.Get("download") == "true" || query.Get("preview") == "html") {
		if query.Get("preview") == "html" && query.Get("download") != "true" && query.Get("raw") != "true" && isBrowserHTMLPreviewRequest(r) {
			relPath := query.Get("path")
			f, mediaType, openErr := workspace.OpenPeerAsset(root, relPath, dataDir)
			if openErr != nil {
				return nil, openErr
			}
			f.Close()
			if mediaType == "text/html" {
				scopeKey := encodePeerFilePreviewScope(query.Get("root"))
				redirectPeerPreview(w, "file-preview/"+scopeKey+"/"+escapePeerPreviewPath(relPath))
				return nil, nil
			}
		}
		return nil, servePeerAsset(w, r, root, query.Get("path"), dataDir, "")
	}
	var write *model.FileWrite
	if r.Method == http.MethodPut {
		if q.policy.readOnly {
			return nil, os.ErrPermission
		}
		write = new(model.FileWrite)
		if err = peerBody(w, r, write); err != nil {
			return nil, err
		}
	}
	file, err := workspace.PeerFile(root, r.URL.Query().Get("path"), dataDir, write)
	switch {
	case errors.Is(err, workspace.ErrFileConflict):
		return nil, &app.Error{Status: 409, Message: err.Error()}
	case errors.Is(err, workspace.ErrInvalidFile), errors.Is(err, workspace.ErrUnsupportedPreview):
		return nil, &app.Error{Status: 400, Message: err.Error()}
	}
	return file, err
}

func (q *peerRequest) filePreviewAsset(w http.ResponseWriter, r *http.Request) (any, error) {
	rootID, ok := decodePeerFilePreviewScope(r.PathValue("scopeKey"))
	if !ok {
		return nil, os.ErrNotExist
	}
	a, err := store.Get[model.Agent](r.Context(), q.host.App.Store.DB, "SELECT data FROM agents WHERE id=?", r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	root, err := workspace.Root(a.Profile.Scope, rootID)
	if err != nil {
		return nil, os.ErrPermission
	}
	dataDir, err := workspace.Canonical(q.host.App.Store.Dir)
	if err != nil {
		return nil, err
	}
	return nil, servePeerPreviewAsset(w, r, root, r.PathValue("asset"), dataDir)
}

func (q *peerRequest) hostFiles(_ http.ResponseWriter, r *http.Request) (any, error) {
	a := q.host.App
	canonical, err := a.ResolvePeerHostFile(r.Context(), r.URL.Query().Get("path"))
	if err != nil {
		return nil, err
	}
	entries, err := workspace.PeerListHost(r.Context(), canonical, func(entry string) bool {
		return !a.IsBlockedPeerHostPath(r.Context(), entry)
	})
	if errors.Is(err, workspace.ErrInvalidFile) {
		return nil, &app.Error{Status: 400, Message: err.Error()}
	}
	return entries, err
}

func (q *peerRequest) hostFile(w http.ResponseWriter, r *http.Request) (any, error) {
	query := r.URL.Query()
	canonical, err := q.host.App.ResolvePeerHostFile(r.Context(), query.Get("path"))
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(canonical)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, workspace.ErrDirectory
	}
	raw := query.Get("raw") == "true"
	asset := query.Get("asset") == "true"
	download := query.Get("download") == "true"
	htmlPreview := query.Get("preview") == "html"
	if raw || asset || download || htmlPreview {
		hostDir := filepath.Dir(canonical)
		base := filepath.Base(canonical)
		if htmlPreview && !download && !raw && isBrowserHTMLPreviewRequest(r) {
			f, mediaType, openErr := workspace.OpenPeerAsset(hostDir, base, "")
			if openErr != nil {
				return nil, openErr
			}
			f.Close()
			if mediaType == "text/html" {
				redirectPeerPreview(w, "host-file-preview/"+encodePeerHostPreviewRoot(hostDir)+"/"+escapePeerPreviewPath(base))
				return nil, nil
			}
		}
		kind := ""
		if asset && !raw && !download && !htmlPreview {
			kind = "image"
		}
		err = servePeerAsset(w, r, hostDir, base, "", kind)
		if errors.Is(err, workspace.ErrInvalidFile) {
			return nil, &app.Error{Status: 400, Message: err.Error()}
		}
		return nil, err
	}
	file, err := workspace.PeerReadHost(canonical)
	switch {
	case errors.Is(err, workspace.ErrInvalidFile), errors.Is(err, workspace.ErrUnsupportedPreview):
		return nil, &app.Error{Status: 400, Message: err.Error()}
	}
	return file, err
}

func (q *peerRequest) hostFilePreviewAsset(w http.ResponseWriter, r *http.Request) (any, error) {
	hostDir, ok := decodePeerHostPreviewRoot(r.PathValue("rootKey"))
	if !ok {
		return nil, os.ErrNotExist
	}
	asset := strings.TrimPrefix(strings.ReplaceAll(r.PathValue("asset"), "\\", "/"), "/")
	if asset == "" {
		asset = "index.html"
	} else if strings.HasSuffix(asset, "/") {
		asset += "index.html"
	}
	candidate := filepath.Join(hostDir, filepath.FromSlash(asset))
	resolved, err := q.host.App.ResolvePeerHostFile(r.Context(), candidate)
	if err != nil {
		return nil, err
	}
	if info, statErr := os.Stat(resolved); statErr == nil && info.IsDir() {
		if !strings.HasSuffix(r.URL.Path, "/") {
			redirectPeerPreview(w, url.PathEscape(path.Base(asset))+"/")
			return nil, nil
		}
		asset = path.Join(asset, "index.html")
		resolved, err = q.host.App.ResolvePeerHostFile(r.Context(), filepath.Join(hostDir, filepath.FromSlash(asset)))
		if err != nil {
			return nil, err
		}
	}
	rel, err := filepath.Rel(hostDir, resolved)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return nil, os.ErrNotExist
	}
	return nil, servePeerPreviewAsset(w, r, hostDir, asset, "")
}

func (q *peerRequest) runPreview(w http.ResponseWriter, r *http.Request) (any, error) {
	a := q.host.App
	agent, err := store.Get[model.Agent](r.Context(), a.Store.DB, "SELECT a.data FROM agents a JOIN runs r ON r.agent_id=a.id WHERE r.id=?", r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	kind := r.URL.Query().Get("kind")
	if kind != "image" && kind != "html" && kind != "visualization" && kind != "asset" {
		return nil, os.ErrNotExist
	}
	dataDir, err := workspace.Canonical(a.Store.Dir)
	if err != nil {
		return nil, err
	}
	rawPath := r.URL.Query().Get("path")
	if found, rel, err := app.WorkspacePreviewLocation(rawPath, agent.Profile.Scope); err == nil {
		if kind == "asset" {
			return nil, servePeerPreviewAsset(w, r, found.Dir, rel, dataDir)
		}
		if (kind == "html" || kind == "visualization") &&
			r.URL.Query().Get("info") != "true" &&
			r.URL.Query().Get("download") != "true" &&
			isBrowserHTMLPreviewRequest(r) {
			f, mediaType, openErr := workspace.OpenPeerAsset(found.Dir, rel, dataDir)
			if openErr != nil {
				return nil, openErr
			}
			f.Close()
			if mediaType != "text/html" {
				return nil, os.ErrNotExist
			}
			prefix := "preview/fs/"
			if kind == "visualization" {
				prefix = "preview/viz/"
			}
			redirectPeerPreview(w, prefix+found.Key+"/"+escapePeerPreviewPath(rel))
			return nil, nil
		}
		return nil, servePeerAsset(w, r, found.Dir, rel, dataDir, kind)
	}
	if kind != "image" {
		return nil, os.ErrNotExist
	}
	root, rel, err := a.RunPreviewPath(r.Context(), r.PathValue("id"), rawPath, true)
	if err != nil {
		return nil, err
	}
	full := filepath.Join(root, filepath.FromSlash(rel))
	if a.IsBlockedPeerHostPath(r.Context(), full) {
		return nil, os.ErrNotExist
	}
	data, mediaType, err := workspace.ReadImage(root, rel)
	if err != nil {
		return nil, err
	}
	if r.URL.Query().Get("info") == "true" {
		w.Header().Set("Content-Type", "application/json")
		writeLANJSON(w, r, map[string]string{"path": full})
		return nil, nil
	}
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-cache")
	if r.URL.Query().Get("download") == "true" {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(rel)}))
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	return nil, nil
}

func (q *peerRequest) runPreviewAsset(w http.ResponseWriter, r *http.Request) (any, error) {
	a := q.host.App
	agent, err := store.Get[model.Agent](r.Context(), a.Store.DB, "SELECT a.data FROM agents a JOIN runs r ON r.agent_id=a.id WHERE r.id=?", r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	rootDir, err := app.WorkspacePreviewRootByKey(r.PathValue("rootKey"), agent.Profile.Scope)
	if err != nil {
		return nil, err
	}
	dataDir, err := workspace.Canonical(a.Store.Dir)
	if err != nil {
		return nil, err
	}
	return nil, servePeerPreviewAsset(w, r, rootDir, r.PathValue("asset"), dataDir)
}

func servePeerPreviewAsset(w http.ResponseWriter, r *http.Request, root, asset, dataDir string) error {
	asset = strings.TrimPrefix(strings.ReplaceAll(asset, "\\", "/"), "/")
	if asset == "" {
		asset = "index.html"
	} else if strings.HasSuffix(asset, "/") {
		asset += "index.html"
	}
	file, mediaType, err := workspace.OpenPeerAsset(root, asset, dataDir)
	if errors.Is(err, workspace.ErrDirectory) {
		if !strings.HasSuffix(r.URL.Path, "/") {
			redirectPeerPreview(w, url.PathEscape(path.Base(asset))+"/")
			return nil
		}
		asset = path.Join(asset, "index.html")
		file, mediaType, err = workspace.OpenPeerAsset(root, asset, dataDir)
	}
	if err != nil {
		return err
	}
	defer file.Close()
	w.Header().Set("Content-Type", workspace.PreviewMediaType(asset, mediaType))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", time.Time{}, file)
	return nil
}

func servePeerAsset(w http.ResponseWriter, r *http.Request, root, rel, dataDir, kind string) error {
	file, mediaType, err := workspace.OpenPeerAsset(root, rel, dataDir)
	if err != nil {
		return err
	}
	defer file.Close()
	if (kind == "image" && !strings.HasPrefix(mediaType, "image/")) || ((kind == "html" || kind == "visualization") && mediaType != "text/html") {
		return os.ErrNotExist
	}
	if kind != "" && r.URL.Query().Get("info") == "true" {
		w.Header().Set("Content-Type", "application/json")
		writeLANJSON(w, r, map[string]string{"path": filepath.Join(root, rel)})
		return nil
	}
	query := r.URL.Query()
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if query.Get("download") == "true" || mediaType == "application/octet-stream" {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(rel)}))
	} else if mediaType == "text/html" && query.Get("raw") != "true" && (kind == "html" || kind == "visualization" || query.Get("preview") == "html") {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Content-Type", mediaType)
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:")
	}
	http.ServeContent(w, r, "", time.Time{}, file)
	return nil
}

func (q *peerRequest) searchFiles(_ http.ResponseWriter, r *http.Request) (any, error) {
	query := r.URL.Query()
	term, mode := query.Get("query"), query.Get("mode")
	if len(term) > 1024 || !utf8.ValidString(term) || (mode != "content" && mode != "path") {
		return nil, &app.Error{Status: 400, Message: "Invalid file search"}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	a, err := store.Get[model.Agent](ctx, q.host.App.Store.DB, "SELECT data FROM agents WHERE id=?", r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	scope := a.Profile.Scope
	if id := query.Get("root"); id != "" {
		rootPath, err := workspace.Root(scope, id)
		if err != nil {
			return nil, os.ErrPermission
		}
		scope.Roots = []model.Root{{ID: id, Path: rootPath}}
	}
	dataDir, err := workspace.Canonical(q.host.App.Store.Dir)
	if err != nil {
		return nil, err
	}
	return workspace.PeerSearchFiles(ctx, scope, term, mode == "content", dataDir)
}

func (q *peerRequest) changeFile(w http.ResponseWriter, r *http.Request) (any, error) {
	if q.policy.readOnly {
		return nil, os.ErrPermission
	}
	root, data, err := q.fileRoot(r)
	if err != nil {
		return nil, err
	}
	var in struct {
		RootPath    string `json:"rootPath"`
		Directory   bool   `json:"directory"`
		Operation   string `json:"operation"`
		Destination string `json:"destination"`
	}
	if err = peerBody(w, r, &in); err != nil {
		return nil, err
	}
	if root != in.RootPath {
		return nil, &app.Error{Status: 409, Message: "Workspace changed. Reopen the directory."}
	}
	relPath := r.URL.Query().Get("path")
	var entry model.FileEntry
	if r.Pattern == "POST /peer/v1/agents/{id}/files" {
		entry, err = workspace.PeerCreate(root, relPath, data, in.Directory)
	} else {
		entry, err = workspace.PeerChange(root, relPath, data, in.Operation, in.Destination)
	}
	if errors.Is(err, os.ErrExist) {
		return nil, &app.Error{Status: 409, Message: "Destination already exists"}
	}
	if errors.Is(err, workspace.ErrInvalidFile) {
		return nil, &app.Error{Status: 400, Message: err.Error()}
	}
	return entry, err
}
