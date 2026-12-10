package remote

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"lever/internal/app"
	"lever/internal/model"
	"lever/internal/workspace"
)

func (q *peerRequest) upload(w http.ResponseWriter, r *http.Request) (any, error) {
	r.Body = http.MaxBytesReader(w, r.Body, app.MaxSingleShotAttachmentBytes+(64<<10))
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, &app.Error{Status: 400, Message: "Expected a file upload"}
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" || part.FileName() == "" {
		return nil, &app.Error{Status: 400, Message: "Expected one file"}
	}
	limited := io.LimitReader(part, app.MaxSingleShotAttachmentBytes+1)
	var file model.Attachment
	if r.Pattern == "POST /peer/v1/agents/{id}/attachments" {
		file, err = q.host.App.UploadDraft(r.Context(), r.PathValue("id"), part.FileName(), limited)
	} else {
		file, err = q.host.App.Upload(r.Context(), r.PathValue("id"), part.FileName(), limited)
	}
	if err != nil {
		return nil, err
	}
	if file.Size > app.MaxSingleShotAttachmentBytes {
		_ = q.host.App.DeleteAttachment(r.Context(), file.ID)
		return nil, &app.Error{Status: 413, Message: "Single-shot peer uploads are limited to 20 MiB; use chunked upload"}
	}
	if _, err = reader.NextPart(); !errors.Is(err, io.EOF) {
		_ = q.host.App.DeleteAttachment(r.Context(), file.ID)
		return nil, &app.Error{Status: 400, Message: "Upload one file at a time"}
	}
	return file, nil
}

func (q *peerRequest) beginAttachmentUpload(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	if err := peerBody(w, r, &in); err != nil {
		return nil, err
	}
	if r.Pattern == "POST /peer/v1/agents/{id}/attachment-uploads" {
		return q.host.App.BeginAttachmentUpload(r.Context(), "", r.PathValue("id"), in.Name, in.Size)
	}
	return q.host.App.BeginAttachmentUpload(r.Context(), r.PathValue("id"), "", in.Name, in.Size)
}

func (q *peerRequest) writeAttachmentUploadChunk(w http.ResponseWriter, r *http.Request) (any, error) {
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || offset < 0 {
		return nil, &app.Error{Status: 400, Message: "Valid chunk offset is required"}
	}
	ct := strings.ToLower(strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0]))
	var chunk []byte
	if ct == "application/json" {
		var in struct {
			Data string `json:"data"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, int64(app.AttachmentUploadChunkBytes)*4/3+4096)).Decode(&in); err != nil {
			return nil, &app.Error{Status: 400, Message: "Invalid chunk payload"}
		}
		chunk, err = base64.StdEncoding.DecodeString(in.Data)
		if err != nil {
			return nil, &app.Error{Status: 400, Message: "Invalid base64 chunk data"}
		}
	} else {
		chunk, err = io.ReadAll(io.LimitReader(r.Body, int64(app.AttachmentUploadChunkBytes)+1))
		if err != nil {
			return nil, &app.Error{Status: 400, Message: "Could not read chunk body"}
		}
	}
	if len(chunk) > app.AttachmentUploadChunkBytes {
		return nil, &app.Error{Status: 413, Message: "Chunk exceeds 1 MiB limit"}
	}
	next, err := q.host.App.WriteAttachmentUploadChunk(r.Context(), r.PathValue("id"), offset, chunk)
	if err != nil {
		return nil, err
	}
	return map[string]int64{"offset": next}, nil
}

func (q *peerRequest) commitAttachmentUpload(_ http.ResponseWriter, r *http.Request) (any, error) {
	return q.host.App.CommitAttachmentUpload(r.Context(), r.PathValue("id"))
}

func (q *peerRequest) abortAttachmentUpload(_ http.ResponseWriter, r *http.Request) (any, error) {
	return map[string]bool{"deleted": true}, q.host.App.AbortAttachmentUpload(r.Context(), r.PathValue("id"))
}

func (q *peerRequest) deleteAttachment(_ http.ResponseWriter, r *http.Request) (any, error) {
	return map[string]bool{"deleted": true}, q.host.App.DeleteAttachment(r.Context(), r.PathValue("id"))
}
func (q *peerRequest) attachment(w http.ResponseWriter, r *http.Request) (any, error) {
	file, err := q.host.App.Attachment(r.Context(), r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": file.Name}))
	if r.URL.Query().Get("download") != "true" {
		inline := false
		switch file.MediaType {
		case "image/png", "image/jpeg", "image/gif", "image/webp":
			inline = true
		default:
			inline = app.IsInlineVideoMediaType(file.MediaType)
		}
		if inline {
			w.Header().Set("Content-Type", file.MediaType)
			w.Header().Del("Content-Disposition")
		}
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Pattern == "GET /peer/v1/attachments/{id}/preview" {
		query := r.URL.Query()
		ext := strings.ToLower(filepath.Ext(file.Name))
		if query.Get("kind") != "html" || query.Get("path") != file.Name || (ext != ".html" && ext != ".htm") {
			return nil, os.ErrNotExist
		}
		if query.Get("info") == "true" {
			info := struct {
				Path        string `json:"path"`
				NeedsImages bool   `json:"needsImages,omitempty"`
			}{Path: file.Name}
			if f, openErr := os.Open(q.host.App.AttachmentPath(file)); openErr == nil {
				info.NeedsImages = workspace.HasRelativePreviewRasters(io.LimitReader(f, workspace.MaxFileBytes))
				f.Close()
			}
			return info, nil
		}
		if query.Get("download") != "true" {
			if isBrowserHTMLPreviewRequest(r) {
				redirectPeerPreview(w, "preview/fs/"+escapePeerPreviewPath(file.Name))
				return nil, nil
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Del("Content-Disposition")
			w.Header().Del("Content-Security-Policy")
			w.Header().Set("Cache-Control", "no-store")
		}
	}
	http.ServeFile(w, r, q.host.App.AttachmentPath(file))
	return nil, nil
}

func (q *peerRequest) attachmentPreviewAsset(w http.ResponseWriter, r *http.Request) (any, error) {
	file, err := q.host.App.Attachment(r.Context(), r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	ext := strings.ToLower(filepath.Ext(file.Name))
	asset := strings.TrimPrefix(r.PathValue("asset"), "/")
	if (ext != ".html" && ext != ".htm") || asset != file.Name {
		return nil, os.ErrNotExist
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, q.host.App.AttachmentPath(file))
	return nil, nil
}
