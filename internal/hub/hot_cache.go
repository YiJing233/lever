package hub

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"lever/internal/model"
	p "lever/internal/remoteproto"
	"lever/internal/syncrpc"
	"lever/internal/tunnelmux"
)

// Checkpoint notifications carry only a revision. Read the native pages on
// separate tunnel streams so even a long completed reply cannot block presence.
func (h *Hub) warmNode(ctx context.Context, k deviceKey, user string, l *link, tunnel tunnelmux.Session) {
	transport := &http.Transport{DisableKeepAlives: true, DialContext: tunnelmux.SessionDialer(tunnel)}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 40 * time.Second, CheckRedirect: p.Client.CheckRedirect}
	for ctx.Err() == nil {
		err := h.refreshHot(ctx, k, user, l.generation, client)
		var retry <-chan time.Time
		if err != nil {
			retry = time.After(5 * time.Second)
		}
		select {
		case <-ctx.Done():
			return
		case <-l.ended:
			return
		case <-l.checkpoint:
		case <-retry:
		}
	}
}

func fetchHotBytes(ctx context.Context, client *http.Client, user, path string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "http://owner/peer/v1/"+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Lever-Actor-User", user)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, &p.HTTPError{Status: resp.StatusCode, Message: resp.Status}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || int64(len(data)) > maxBytes {
		return nil, errors.New("avatar payload out of bounds")
	}
	return data, nil
}

func hotAvatarImageType(data []byte) string {
	switch contentType := http.DetectContentType(data); contentType {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return contentType
	}
	return ""
}

func isAvatarCachePath(path string) bool {
	id, ok := strings.CutPrefix(path, "avatars/")
	return ok && p.IsAvatarImageID(id)
}

func fetchHot(ctx context.Context, client *http.Client, user, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", "http://owner/peer/v1/"+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Lever-Actor-User", user)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return errors.New(resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (h *Hub) refreshHot(ctx context.Context, k deviceKey, user string, generation int64, client *http.Client) error {
	var state string
	if err := h.db.QueryRowContext(ctx, "SELECT node FROM devices WHERE space_id=? AND id=? AND generation=? AND revoked=0", k.space, k.device, generation).Scan(&state); err != nil {
		return err
	}
	var n p.NodeDescriptor
	if json.Unmarshal([]byte(state), &n) != nil || !n.Supports(p.FeatureHotCache) || n.CacheEpoch == "" {
		return nil
	}
	var index p.CacheIndex
	if err := fetchHot(ctx, client, user, "cache/index", &index); err != nil {
		return err
	}
	if index.Node.CacheEpoch != n.CacheEpoch || index.Node.NodeID != k.device || !bytes.Equal(n.PublicKey, index.Node.PublicKey) {
		return nil
	}
	// Key pages by chat revision so titles and read state do not cause unrelated
	// multi-megabyte conversations to be fetched again.
	known := map[string]int64{}
	rows, err := h.db.QueryContext(ctx, "SELECT path,revision FROM node_hot_pages WHERE space_id=? AND device_id=? AND epoch=?", k.space, k.device, n.CacheEpoch)
	if err != nil {
		return err
	}
	for rows.Next() {
		var path string
		var rev int64
		if err = rows.Scan(&path, &rev); err != nil {
			rows.Close()
			return err
		}
		known[path] = rev
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var lastCursor int64
	if known["overview"] != 0 {
		if err = h.db.QueryRowContext(ctx, "SELECT coalesce(json_extract(data,'$.cursor'),0) FROM node_hot_pages WHERE space_id=? AND device_id=? AND path='overview' AND epoch=?", k.space, k.device, n.CacheEpoch).Scan(&lastCursor); err != nil {
			return err
		}
	}
	saveBytes := func(path string, rev int64, raw []byte, notices []p.Record, progress ...p.Record) error {
		return write(h.db, func(tx *sql.Tx) error {
			result, err := tx.ExecContext(ctx, `INSERT INTO node_hot_pages(space_id,device_id,path,epoch,revision,data)
			SELECT space_id,id,?,?,?,? FROM devices WHERE space_id=? AND id=? AND generation=? AND revoked=0 AND json_extract(node,'$.cacheEpoch')=?
			ON CONFLICT(space_id,device_id,path) DO UPDATE SET epoch=excluded.epoch,revision=excluded.revision,data=excluded.data`, path, n.CacheEpoch, rev, raw, k.space, k.device, generation, n.CacheEpoch)
			if err != nil {
				return err
			}
			updated, err := result.RowsAffected()
			if err != nil || updated == 0 {
				return err
			}
			if len(progress) > 0 && !n.Supports(p.FeatureLiveRuns) {
				for _, r := range progress {
					if err = recordLiveRun(tx, k.space, k.device, r); err != nil {
						return err
					}
				}
				if err = syncUserLiveActivities(tx, k.space, user); err != nil {
					return err
				}
			}
			for _, r := range notices {
				if err = h.queuePagePush(tx, principal{space: k.space, device: k.device, user: user}, r, path); err != nil {
					return err
				}
			}
			return nil
		})
	}
	save := func(path string, rev int64, v any, notices []p.Record, progress ...p.Record) error {
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		return saveBytes(path, rev, raw, notices, progress...)
	}
	// Do not replay old results on first pairing. The durable native hot page
	// supplies delivery-time visibility and status for all visible chats.
	publicChats := map[string]bool{}
	chatTitles := map[string]string{}
	for _, c := range index.Chats {
		publicChats[c.ID] = true
		chatTitles[c.ID] = c.Title
	}
	conversations := map[string]model.Conversation{}
	for _, c := range index.Conversations {
		conversations[c.ID] = c
	}
	notices := func(runs []model.Run, requests []model.Request, topic bool) []p.Record {
		var result []p.Record
		changed := map[string]bool{}
		for _, run := range runs {
			session := conversations[run.SessionID]
			if !publicChats[run.ChatID] || (session.Kind == "topic") != topic || known["overview"] == 0 || run.UnreadSequence <= max(lastCursor, session.ReadSequence) {
				continue
			}
			changed[run.ID] = true
			runTitle := session.Title
			if runTitle == "" {
				runTitle = chatTitles[run.ChatID]
			}
			if r := (p.Record{Kind: "run", ID: run.ID, ChatID: run.ChatID, Status: run.Status, Title: runTitle, Superseded: run.Superseded}); noticeKind(r) != "" {
				result = append(result, r)
			}
		}
		for _, q := range requests {
			if changed[q.RunID] && q.Status == "pending" {
				result = append(result, p.Record{Kind: "request", ID: q.ID, ChatID: q.ChatID, Type: q.Kind, Title: q.Title, Status: q.Status})
			}
		}
		return result
	}
	// Keep the currently active sessions fresh even when forty newer chats
	// would otherwise evict them. The Owner index still determines visibility.
	tracked := map[string]bool{}
	active, err := h.db.QueryContext(ctx, "SELECT DISTINCT session_id FROM hub_live_runs WHERE space_id=? AND host_id=? AND phase IN ('running','waitingUser')", k.space, k.device)
	if err != nil {
		return err
	}
	for active.Next() {
		var session string
		if err = active.Scan(&session); err != nil {
			active.Close()
			return err
		}
		tracked[session] = true
	}
	err = active.Err()
	active.Close()
	if err != nil {
		return err
	}
	trackedChats := map[string]bool{}
	for session := range tracked {
		if s, ok := conversations[session]; ok {
			trackedChats[s.ChatID] = true
		}
	}
	wanted := map[string]bool{"overview": true}
	for i, chat := range index.Chats {
		if i >= 40 && !trackedChats[chat.ID] {
			continue
		}
		path := "chats/" + url.PathEscape(chat.ID)
		wanted[path] = true
		rev := index.Revisions[chat.ID]
		if known[path] == rev && rev != 0 {
			continue
		}
		var page model.ChatView
		if err = fetchHot(ctx, client, user, path+"?limit=40", &page); err != nil {
			return err
		}
		progress := liveRunRecords(page.Runs, page.Requests)
		for i := range page.Runs {
			p.HotRun(&page.Runs[i])
		}
		for i := range page.Sessions {
			page.Sessions[i].Scope = model.Scope{}
		}
		if err = save(path, rev, page, notices(page.Runs, page.Requests, false), progress...); err != nil {
			return err
		}
	}
	slices.SortStableFunc(index.Conversations, func(a, b model.Conversation) int { return strings.Compare(b.MessageAt, a.MessageAt) })
	topicCount := 0
	for _, s := range index.Conversations {
		if s.Kind != "topic" || !wanted["chats/"+s.ChatID] {
			continue
		}
		if topicCount >= 40 && !tracked[s.ID] {
			continue
		}
		topicCount++
		path := "sessions/" + url.PathEscape(s.ID) + "/runs"
		wanted[path] = true
		rev := index.Revisions[s.ChatID]
		if sessionRev, ok := index.SessionRevisions[s.ID]; ok {
			rev = sessionRev
		}
		if known[path] == rev && rev != 0 {
			continue
		}
		var page model.SessionRuns
		if err = fetchHot(ctx, client, user, path+"?limit=40", &page); err != nil {
			return err
		}
		progress := liveRunRecords(page.Runs, page.Requests)
		for i := range page.Runs {
			p.HotRun(&page.Runs[i])
		}
		if err = save(path, rev, page, notices(page.Runs, page.Requests, true), progress...); err != nil {
			return err
		}
	}
	if n.AccessLevel.Allows(p.AccessAdmin) {
		for _, ag := range index.NodeOverview.Agents {
			if ag.ID == "" {
				continue
			}
			memPath := "agents/" + url.PathEscape(ag.ID) + "/memory"
			wanted[memPath] = true
			if known[memPath] == index.Node.CacheRevision {
				continue
			}
			var mem model.AgentMemory
			if memErr := fetchHot(ctx, client, user, memPath, &mem); memErr != nil {
				var he *p.HTTPError
				if errors.As(memErr, &he) && (he.Status == http.StatusForbidden || he.Status == http.StatusNotFound) {
					continue
				}
				return memErr
			}
			if err = save(memPath, index.Node.CacheRevision, mem, nil); err != nil {
				return err
			}
		}
	}
	avatarCount := 0
	for _, ag := range index.NodeOverview.Agents {
		if ag.Avatar == nil || ag.Avatar.Kind != "image" || !p.IsAvatarImageID(ag.Avatar.Value) {
			continue
		}
		avatarPath := "avatars/" + ag.Avatar.Value
		if wanted[avatarPath] {
			continue
		}
		if avatarCount >= maxHotAvatars {
			break
		}
		avatarCount++
		wanted[avatarPath] = true
		if known[avatarPath] != 0 {
			continue
		}
		raw, aErr := fetchHotBytes(ctx, client, user, avatarPath, maxHotAvatarSize)
		if aErr != nil || hotAvatarImageType(raw) == "" {
			continue
		}
		if err = saveBytes(avatarPath, 1, raw, nil); err != nil {
			return err
		}
	}
	for path := range known {
		if !wanted[path] && !strings.HasPrefix(path, "tasks/") {
			if _, err = h.db.ExecContext(ctx, "DELETE FROM node_hot_pages WHERE space_id=? AND device_id=? AND epoch=? AND path=? AND revision=?", k.space, k.device, n.CacheEpoch, path, known[path]); err != nil {
				return err
			}
		}
	}
	if known["overview"] != index.Node.CacheRevision {
		view := index.NodeOverview
		view.Node.Online = false
		if err = save("overview", index.Node.CacheRevision, view, nil); err != nil {
			return err
		}
	}
	// Works pages follow the chats so a large board cannot delay them.
	if n.Supports(p.FeatureWorks) {
		return h.refreshWorks(ctx, k, n, index.Node.WorksRevision, client, user, known, save)
	}
	return nil
}

// refreshWorks keeps the Works board, Automations and recent notes readable
// while their Owner is offline. Notes are refetched only when their version changes.
func (h *Hub) refreshWorks(ctx context.Context, k deviceKey, n p.NodeDescriptor, revision int64, client *http.Client, user string, known map[string]int64, save func(string, int64, any, []p.Record, ...p.Record) error) error {
	if revision != 0 && known["tasks/snapshot"] == revision {
		return nil
	}
	wanted := map[string]bool{"tasks/snapshot": true, "tasks/automation-snapshot": true}
	var works model.WorksSnapshot
	if err := fetchHot(ctx, client, user, "tasks/snapshot", &works); err != nil {
		return err
	}
	var automations model.AutomationSnapshot
	if err := fetchHot(ctx, client, user, "tasks/automation-snapshot", &automations); err != nil {
		return err
	}
	for i := range automations.Automations {
		automations.Automations[i].EventToken, automations.Automations[i].EventURL = "", ""
	}
	cached := map[string]string{}
	rows, err := h.db.QueryContext(ctx, "SELECT path,coalesce(json_extract(data,'$.version'),'') FROM node_hot_pages WHERE space_id=? AND device_id=? AND epoch=? AND path LIKE 'tasks/notes/%'", k.space, k.device, n.CacheEpoch)
	if err != nil {
		return err
	}
	for rows.Next() {
		var path, version string
		if err = rows.Scan(&path, &version); err != nil {
			rows.Close()
			return err
		}
		cached[path] = version
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	count := 0
	for _, note := range works.Notes {
		if note.State == model.TaskNoteDeleted || note.Conflict != "" || count >= maxHotNotes {
			continue
		}
		count++
		path := "tasks/notes/" + url.PathEscape(note.ID)
		wanted[path] = true
		if cached[path] == note.Version {
			continue
		}
		var saved model.TaskNote
		if err = fetchHot(ctx, client, user, path, &saved); err != nil {
			return err
		}
		if err = save(path, revision, saved, nil); err != nil {
			return err
		}
	}
	for path := range known {
		if strings.HasPrefix(path, "tasks/") && !wanted[path] {
			if _, err = h.db.ExecContext(ctx, "DELETE FROM node_hot_pages WHERE space_id=? AND device_id=? AND epoch=? AND path=?", k.space, k.device, n.CacheEpoch, path); err != nil {
				return err
			}
		}
	}
	if err = save("tasks/automation-snapshot", revision, automations, nil); err != nil {
		return err
	}
	return save("tasks/snapshot", revision, works, nil)
}

const (
	maxHotNotes      = 100
	maxHotAvatars    = 200
	maxHotAvatarSize = 1 << 20
)

// worksCachePath reports Works pages kept in the offline copy.
func worksCachePath(path string) bool {
	note, isNote := strings.CutPrefix(path, "tasks/notes/")
	return path == "tasks/snapshot" || path == "tasks/automation-snapshot" || isNote && note != "" && !strings.Contains(note, "/")
}

func isAgentMemoryCachePath(path string) bool {
	rest, ok := strings.CutPrefix(path, "agents/")
	if !ok {
		return false
	}
	id, ok := strings.CutSuffix(rest, "/memory")
	return ok && id != "" && !strings.Contains(id, "/")
}

func (h *Hub) overlayOverviewCursors(ctx context.Context, k deviceKey, user string, ov *p.NodeOverview) {
	if user == "" || len(ov.Conversations) == 0 {
		return
	}
	readMap := map[string]int64{}
	if rows, err := h.rdb().QueryContext(ctx, "SELECT session_id,sequence FROM read_cursors WHERE space_id=? AND user_id=? AND device_id=?", k.space, user, k.device); err == nil {
		for rows.Next() {
			var sess string
			var seq int64
			if rows.Scan(&sess, &seq) == nil && sess != "" && seq > 0 {
				readMap[sess] = seq
			}
		}
		rows.Close()
	}
	type clearEntry struct {
		seq     int64
		pending int64
	}
	clearMap := map[string]clearEntry{}
	if rows, err := h.rdb().QueryContext(ctx, "SELECT session_id,sequence,pending FROM cleared_cursors WHERE space_id=? AND user_id=? AND device_id=?", k.space, user, k.device); err == nil {
		for rows.Next() {
			var sess string
			var entry clearEntry
			if rows.Scan(&sess, &entry.seq, &entry.pending) == nil && sess != "" {
				clearMap[sess] = entry
			}
		}
		rows.Close()
	}
	for i := range ov.Conversations {
		c := &ov.Conversations[i]
		if rseq := readMap[c.ID]; rseq > c.ReadSequence {
			c.ReadSequence = rseq
		}
		if entry, ok := clearMap[c.ID]; ok {
			if entry.seq <= 0 && entry.pending > 0 {
				c.ClearedSequence = 0
			} else if entry.seq > c.ClearedSequence {
				c.ClearedSequence = entry.seq
			}
		}
	}
}

func (h *Hub) cachedNode(w http.ResponseWriter, r *http.Request, k deviceKey, n p.NodeDescriptor, user string) error {
	path := r.PathValue("route")
	memoryPath := isAgentMemoryCachePath(path)
	avatarPath := isAvatarCachePath(path)
	if memoryPath && !n.AccessLevel.Allows(p.AccessAdmin) {
		return problem{403, "forbidden"}
	}
	if path != "overview" && !strings.HasPrefix(path, "chats/") && !(strings.HasPrefix(path, "sessions/") && strings.HasSuffix(path, "/runs")) && !worksCachePath(path) && !memoryPath && !avatarPath {
		return problem{503, "target device is offline"}
	}
	var data []byte
	err := h.rdb().QueryRowContext(r.Context(), "SELECT data FROM node_hot_pages WHERE space_id=? AND device_id=? AND path=? AND epoch=?", k.space, k.device, path, n.CacheEpoch).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		if avatarPath {
			return problem{404, "not found"}
		}
		return problem{503, "设备离线，此会话没有可用缓存"}
	}
	if err != nil {
		return err
	}
	if avatarPath {
		mediaType := hotAvatarImageType(data)
		if mediaType == "" {
			return problem{404, "not found"}
		}
		w.Header().Set("Content-Type", mediaType)
		w.Header().Set("Content-Disposition", "inline")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		w.Header().Set("X-Lever-Source", "cache")
		_, err = w.Write(data)
		return err
	}
	if !worksCachePath(path) && !memoryPath {
		data, err = p.SliceCachedPage(data, path, r.URL.Query())
	}
	if err != nil {
		var he *p.HTTPError
		if errors.As(err, &he) {
			return problem{he.Status, he.Message}
		}
		return err
	}
	if path == "overview" {
		var ov p.NodeOverview
		if json.Unmarshal(data, &ov) == nil {
			h.overlayOverviewCursors(r.Context(), k, user, &ov)
			if patched, merr := json.Marshal(ov); merr == nil {
				data = patched
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Lever-Source", "cache")
	_, err = w.Write(data)
	return err
}

func (h *Hub) cachedNodeRPC(w http.ResponseWriter, r *http.Request, k deviceKey, n p.NodeDescriptor, user, route string) error {
	clone := r.Clone(r.Context())
	clone.URL.Path = "/" + strings.TrimPrefix(route, "rpc/")
	clone.URL.RawPath = ""
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Lever-Source", "cache")
	syncrpc.NewHandler("", &cachedSyncHandler{hub: h, k: k, n: n, user: user}).ServeHTTP(w, clone)
	return nil
}

type cachedSyncHandler struct {
	hub  *Hub
	k    deviceKey
	n    p.NodeDescriptor
	user string
}

func (c *cachedSyncHandler) loadPage(ctx context.Context, path string, query url.Values) ([]byte, error) {
	var data []byte
	err := c.hub.rdb().QueryRowContext(ctx, "SELECT data FROM node_hot_pages WHERE space_id=? AND device_id=? AND path=? AND epoch=?", c.k.space, c.k.device, path, c.n.CacheEpoch).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, &p.HTTPError{Status: http.StatusServiceUnavailable, Message: "设备离线，此会话没有可用缓存"}
	}
	if err != nil {
		return nil, err
	}
	return p.SliceCachedPage(data, path, query)
}

func (c *cachedSyncHandler) GetOverview(ctx context.Context, _ *syncrpc.GetOverviewRequest) (*syncrpc.GetOverviewResponse, error) {
	data, err := c.loadPage(ctx, "overview", nil)
	if err != nil {
		return nil, err
	}
	var ov p.NodeOverview
	if err := json.Unmarshal(data, &ov); err != nil {
		return nil, err
	}
	c.hub.overlayOverviewCursors(ctx, c.k, c.user, &ov)
	cursor := model.SyncCursor{Epoch: c.n.CacheEpoch, Sequence: ov.Cursor}
	if ov.SyncCursor != nil {
		cursor = *ov.SyncCursor
	}
	return &syncrpc.GetOverviewResponse{
		Overview:   ov,
		SyncCursor: cursor,
		FromCache:  true,
	}, nil
}

func (c *cachedSyncHandler) GetChatPage(ctx context.Context, req *syncrpc.GetChatPageRequest) (*syncrpc.GetChatPageResponse, error) {
	q := url.Values{}
	if req.Before > 0 {
		q.Set("before", strconv.FormatInt(req.Before, 10))
	}
	if req.After > 0 {
		q.Set("after", strconv.FormatInt(req.After, 10))
	}
	if req.Limit > 0 {
		q.Set("limit", strconv.Itoa(req.Limit))
	}
	data, err := c.loadPage(ctx, "chats/"+url.PathEscape(req.ChatID), q)
	if err != nil {
		return nil, err
	}
	var view model.ChatView
	if err := json.Unmarshal(data, &view); err != nil {
		return nil, err
	}
	ids, minSeq := syncrpc.ComputeWindowBounds(view.Runs)
	cursor := model.SyncCursor{Epoch: c.n.CacheEpoch, Sequence: view.Cursor}
	if view.SyncCursor != nil {
		cursor = *view.SyncCursor
	}
	return &syncrpc.GetChatPageResponse{
		View:              view,
		SyncCursor:        cursor,
		WindowRunIDs:      ids,
		WindowMinSequence: minSeq,
		FromCache:         true,
	}, nil
}

func (c *cachedSyncHandler) GetTopicRuns(ctx context.Context, req *syncrpc.GetTopicRunsRequest) (*syncrpc.GetTopicRunsResponse, error) {
	q := url.Values{}
	if req.Before > 0 {
		q.Set("before", strconv.FormatInt(req.Before, 10))
	}
	if req.After > 0 {
		q.Set("after", strconv.FormatInt(req.After, 10))
	}
	if req.Limit > 0 {
		q.Set("limit", strconv.Itoa(req.Limit))
	}
	data, err := c.loadPage(ctx, "sessions/"+url.PathEscape(req.SessionID)+"/runs", q)
	if err != nil {
		return nil, err
	}
	var page model.SessionRuns
	if err := json.Unmarshal(data, &page); err != nil {
		return nil, err
	}
	ids, minSeq := syncrpc.ComputeWindowBounds(page.Runs)
	cursor := model.SyncCursor{Epoch: c.n.CacheEpoch, Sequence: page.Cursor}
	if page.SyncCursor != nil {
		cursor = *page.SyncCursor
	}
	return &syncrpc.GetTopicRunsResponse{
		Page:              page,
		SyncCursor:        cursor,
		WindowRunIDs:      ids,
		WindowMinSequence: minSeq,
		FromCache:         true,
	}, nil
}

func (c *cachedSyncHandler) SendMessage(context.Context, *syncrpc.SendMessageRequest) (*syncrpc.SendMessageResponse, error) {
	return nil, &p.HTTPError{Status: http.StatusServiceUnavailable, Message: "target device is offline"}
}

func (c *cachedSyncHandler) LookupCommand(context.Context, *syncrpc.LookupCommandRequest) (*syncrpc.LookupCommandResponse, error) {
	return nil, &p.HTTPError{Status: http.StatusServiceUnavailable, Message: "target device is offline"}
}

func (c *cachedSyncHandler) MarkRead(context.Context, *syncrpc.MarkReadRequest) (*syncrpc.MarkReadResponse, error) {
	return nil, &p.HTTPError{Status: http.StatusServiceUnavailable, Message: "target device is offline"}
}

func (c *cachedSyncHandler) MarkCleared(context.Context, *syncrpc.MarkClearedRequest) (*syncrpc.MarkClearedResponse, error) {
	return nil, &p.HTTPError{Status: http.StatusServiceUnavailable, Message: "target device is offline"}
}
