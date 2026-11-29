package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"time"

	"github.com/google/uuid"
	"lever/internal/model"
	"lever/internal/notes"
	p "lever/internal/remoteproto"
	"lever/internal/store"
)

// serveMailbox applies Works changes paired devices left at the Hub while
// this Owner was offline. Each change passes the same peer route and access
// checks as a live request from its sender.
func (h *Host) serveMailbox(ctx context.Context, st p.ClientState, wake <-chan struct{}) {
	for {
		_ = h.drainMailbox(ctx, st)
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-time.After(5 * time.Minute):
		}
	}
}

func (h *Host) drainMailbox(ctx context.Context, st p.ClientState) error {
	for {
		var items []p.MailboxItem
		if err := st.Do(ctx, "GET", st.SpacePath()+"/mailbox", nil, &items); err != nil {
			return err
		}
		if len(items) == 0 {
			return nil
		}
		for _, item := range items {
			status, result, err := h.applyMailbox(ctx, st, item)
			if err != nil {
				return err
			}
			body := map[string]any{"status": status, "result": result}
			if err = st.Do(ctx, "POST", st.SpacePath()+"/mailbox/"+url.PathEscape(item.ID), body, nil); err != nil {
				return err
			}
		}
	}
}

// applyMailbox records each outcome so a lost Hub acknowledgement cannot
// apply the same change twice.
func (h *Host) applyMailbox(ctx context.Context, st p.ClientState, item p.MailboxItem) (string, p.MailboxResult, error) {
	m := st.Membership
	var saved struct {
		Status string          `json:"status"`
		Result p.MailboxResult `json:"result"`
	}
	var raw string
	err := h.App.Store.DB.QueryRowContext(ctx, "SELECT result FROM remote_mailbox WHERE hub=? AND space=? AND id=?", m.Hub.ID, m.SpaceID, item.ID).Scan(&raw)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &saved)
		return saved.Status, saved.Result, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", p.MailboxResult{}, err
	}
	saved.Status, saved.Result = "rejected", p.MailboxResult{Status: http.StatusForbidden}
	if item.UserID == m.UserID && p.MailboxAllows(item.Method, item.Path) {
		if saved.Status, saved.Result, err = h.replayMailbox(ctx, st, item); err != nil {
			return "", p.MailboxResult{}, err
		}
	}
	_, err = h.App.Store.DB.ExecContext(ctx, "INSERT OR IGNORE INTO remote_mailbox VALUES(?,?,?,?)", m.Hub.ID, m.SpaceID, item.ID, store.JSON(saved))
	return saved.Status, saved.Result, err
}

func (h *Host) replayMailbox(ctx context.Context, st p.ClientState, item p.MailboxItem) (string, p.MailboxResult, error) {
	a := h.App
	for _, hash := range item.Assets {
		if file, _, err := a.OpenNoteAsset(hash); err == nil {
			file.Close()
			continue
		}
		var asset p.MailboxAsset
		if err := st.Do(ctx, "GET", st.SpacePath()+"/mailbox/assets/"+url.PathEscape(hash), nil, &asset); err != nil {
			return "", p.MailboxResult{}, err
		}
		if sum := sha256.Sum256(asset.Data); hex.EncodeToString(sum[:]) != hash {
			return "rejected", p.MailboxResult{Status: http.StatusBadRequest}, nil
		}
		if _, err := a.ImportNoteAsset(a.TaskNotesDirectory().Path, asset.Name, asset.Data); err != nil {
			return "", p.MailboxResult{}, err
		}
	}
	scope := model.SharedScope{HubID: st.Membership.Hub.ID, SpaceID: st.Membership.SpaceID}
	actor := peerActor{scope: scope, user: item.UserID, device: item.OriginDeviceID}
	status, body := h.servePeerRecorded(ctx, actor, item.Method, item.Path, item.Body)
	result := p.MailboxResult{Status: status, Body: body}
	switch {
	case status < 300:
		return "applied", result, nil
	case status == http.StatusConflict && item.Method == http.MethodPut && bytes.Contains(body, []byte(`"task_note_version"`)):
		// The offline edit overlaps a newer one. Keep it as a separate note.
		copyID, err := h.keepNoteCopy(ctx, item.ID, item.Body)
		if err != nil {
			return "", result, err
		}
		result.CopyID = copyID
		return "conflict", result, nil
	}
	return "rejected", result, nil
}

func (h *Host) servePeerRecorded(ctx context.Context, actor peerActor, method, path string, body []byte) (int, json.RawMessage) {
	req := httptest.NewRequestWithContext(ctx, method, "/peer/v1"+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.servePeer(w, req, actor)
	out := w.Body.Bytes()
	if !json.Valid(out) {
		out, _ = json.Marshal(map[string]string{"error": string(bytes.TrimSpace(out))})
	}
	return w.Code, out
}

// keepNoteCopy derives the copy's ID from the change, so a repeated attempt
// finds the same note instead of creating another.
func (h *Host) keepNoteCopy(ctx context.Context, change string, body []byte) (string, error) {
	var note model.TaskNote
	if err := json.Unmarshal(body, &note); err != nil {
		return "", err
	}
	blocks, _, err := notes.ParseContent(note.Content)
	if err != nil {
		return "", err
	}
	notes.RenewTasks(blocks)
	content, err := notes.Content(blocks)
	if err != nil {
		return "", err
	}
	title := []rune(note.Title + " (offline copy)")
	copied, err := h.App.CreateTaskNote(ctx, model.TaskNote{ID: uuid.NewSHA1(uuid.NameSpaceURL, []byte("lever:mailbox-copy:"+change)).String(), Title: string(title[:min(len(title), 100)]), Project: note.Project, Content: content})
	return copied.ID, err
}
