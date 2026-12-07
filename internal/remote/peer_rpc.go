package remote

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"

	"connectrpc.com/connect"
	"lever/internal/analytics"
	"lever/internal/app"
	"lever/internal/model"
	p "lever/internal/remoteproto"
	"lever/internal/store"
	"lever/internal/syncrpc"
)

type peerSyncRPC struct {
	q *peerRequest
}

func (s peerSyncRPC) GetOverview(ctx context.Context, req *syncrpc.GetOverviewRequest) (*syncrpc.GetOverviewResponse, error) {
	url := "/peer/v1/overview"
	if req.IncludeProgress {
		url += "?progress=1"
	}
	httpReq := httptest.NewRequest(http.MethodGet, url, nil).WithContext(ctx)
	raw, err := s.q.overview(httptest.NewRecorder(), httpReq)
	if err != nil {
		return nil, err
	}
	ov := raw.(p.NodeOverview)
	var cur model.SyncCursor
	if ov.SyncCursor != nil {
		cur = *ov.SyncCursor
	} else {
		cur = model.SyncCursor{Epoch: s.q.host.App.Store.Epoch(), Sequence: ov.Cursor}
	}
	return &syncrpc.GetOverviewResponse{Overview: ov, SyncCursor: cur}, nil
}

func (s peerSyncRPC) GetChatPage(ctx context.Context, req *syncrpc.GetChatPageRequest) (*syncrpc.GetChatPageResponse, error) {
	if _, err := s.q.target(ctx, "chat", req.ChatID); err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("chat not visible"))
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	view, err := s.q.host.App.Store.ChatPageWithOptions(ctx, req.ChatID, req.Before, limit, store.PageOptions{
		After:                req.After,
		LazyToolOutputs:      req.LazyToolOutputs,
		IncludeTopicPreviews: req.IncludeTopicPreviews,
	})
	if err != nil {
		return nil, err
	}
	allowWorkspace := s.q.policy.level.Allows(p.AccessWorkspace)
	for i := range view.Runs {
		peerRun(&view.Runs[i], allowWorkspace)
	}
	ids, minSeq := syncrpc.ComputeWindowBounds(view.Runs)
	cur := model.SyncCursor{Epoch: s.q.host.App.Store.Epoch(), Sequence: view.Cursor}
	if view.SyncCursor != nil {
		cur = *view.SyncCursor
	}
	return &syncrpc.GetChatPageResponse{
		View:              view,
		SyncCursor:        cur,
		WindowRunIDs:      ids,
		WindowMinSequence: minSeq,
	}, nil
}

func (s peerSyncRPC) GetTopicRuns(ctx context.Context, req *syncrpc.GetTopicRunsRequest) (*syncrpc.GetTopicRunsResponse, error) {
	if _, err := s.q.target(ctx, "session", req.SessionID); err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("session not visible"))
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 40
	}
	if limit > 100 {
		limit = 100
	}
	page, err := s.q.host.App.Store.SessionRunPageWithOptions(ctx, req.SessionID, req.Before, limit, store.PageOptions{
		After:           req.After,
		LazyToolOutputs: req.LazyToolOutputs,
	})
	if err != nil {
		return nil, err
	}
	allowWorkspace := s.q.policy.level.Allows(p.AccessWorkspace)
	for i := range page.Runs {
		peerRun(&page.Runs[i], allowWorkspace)
	}
	ids, minSeq := syncrpc.ComputeWindowBounds(page.Runs)
	cur := model.SyncCursor{Epoch: s.q.host.App.Store.Epoch(), Sequence: page.Cursor}
	if page.SyncCursor != nil {
		cur = *page.SyncCursor
	}
	return &syncrpc.GetTopicRunsResponse{
		Page:              page,
		SyncCursor:        cur,
		WindowRunIDs:      ids,
		WindowMinSequence: minSeq,
	}, nil
}

func (s peerSyncRPC) SendMessage(ctx context.Context, req *syncrpc.SendMessageRequest) (*syncrpc.SendMessageResponse, error) {
	if s.q.actor.draining {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("device is draining"))
	}
	in := req.Input
	if in.ChatID != "" {
		if _, err := s.q.target(ctx, "chat", in.ChatID); err != nil {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("chat not visible"))
		}
	} else if in.AgentID != "" {
		if _, err := s.q.target(ctx, "agent", in.AgentID); err != nil {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("agent not visible"))
		}
	}
	surface := analytics.SurfaceRemoteHub
	if s.q.actor.lan != nil {
		surface = analytics.SurfaceRemoteLAN
	}
	out, err := s.q.host.App.Send(app.WithAnalyticsSurface(ctx, surface), in)
	if err != nil {
		return nil, err
	}
	rec := p.Receipt{ID: in.CommandID, Status: "accepted", RunID: out.ID, SessionID: out.SessionID, ChatID: out.ChatID}
	return &syncrpc.SendMessageResponse{Receipt: rec}, nil
}

func (s peerSyncRPC) LookupCommand(ctx context.Context, req *syncrpc.LookupCommandRequest) (*syncrpc.LookupCommandResponse, error) {
	scope := s.q.actor.scope
	rec, err := store.Get[p.Receipt](ctx, s.q.host.App.Store.ReadDB(),
		`SELECT r.receipt FROM remote_commands r JOIN peer_chats v ON v.chat_id=json_extract(r.receipt,'$.chatId') WHERE v.hub=? AND v.space=? AND r.id=? AND r.hub=? AND r.space=?`,
		scope.HubID, scope.SpaceID, req.CommandID, s.q.host.App.Store.DeviceID, app.PeerCommandSpace)
	if errors.Is(err, sql.ErrNoRows) {
		// Also check runs.command_id directly for SendMessage calls.
		var runID, sessID, chatID string
		qErr := s.q.host.App.Store.ReadDB().QueryRowContext(ctx,
			`SELECT r.id, r.session_id, r.chat_id FROM runs r JOIN peer_chats v ON v.chat_id=r.chat_id WHERE v.hub=? AND v.space=? AND r.command_id=?`,
			scope.HubID, scope.SpaceID, req.CommandID).Scan(&runID, &sessID, &chatID)
		if errors.Is(qErr, sql.ErrNoRows) {
			return &syncrpc.LookupCommandResponse{Found: false}, nil
		}
		if qErr != nil {
			return nil, qErr
		}
		r := p.Receipt{ID: req.CommandID, Status: "accepted", RunID: runID, SessionID: sessID, ChatID: chatID}
		return &syncrpc.LookupCommandResponse{Found: true, Receipt: &r}, nil
	}
	if err != nil {
		return nil, err
	}
	return &syncrpc.LookupCommandResponse{Found: true, Receipt: &rec}, nil
}

func (s peerSyncRPC) MarkRead(ctx context.Context, req *syncrpc.MarkReadRequest) (*syncrpc.MarkReadResponse, error) {
	if len(req.Items) > 500 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("too many read cursors"))
	}
	items := make([]model.ReadMark, 0, len(req.Items))
	for _, it := range req.Items {
		if _, err := s.q.target(ctx, "session", it.SessionID); err != nil {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("session not visible"))
		}
		items = append(items, model.ReadMark{SessionID: it.SessionID, Sequence: it.Sequence})
	}
	if err := s.q.host.App.MarkSessionsRead(ctx, items); err != nil {
		return nil, err
	}
	return &syncrpc.MarkReadResponse{OK: true}, nil
}

func (s peerSyncRPC) MarkCleared(ctx context.Context, req *syncrpc.MarkClearedRequest) (*syncrpc.MarkClearedResponse, error) {
	if len(req.Items) > 500 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("too many cleared cursors"))
	}
	items := make([]model.ClearMark, 0, len(req.Items))
	for _, it := range req.Items {
		if _, err := s.q.target(ctx, "session", it.SessionID); err != nil {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("session not visible"))
		}
		items = append(items, model.ClearMark{SessionID: it.SessionID, Sequence: it.Sequence})
	}
	if err := s.q.host.App.MarkSessionsCleared(ctx, items); err != nil {
		return nil, err
	}
	return &syncrpc.MarkClearedResponse{OK: true}, nil
}

func (q *peerRequest) serveSyncRPC(w http.ResponseWriter, r *http.Request) (any, error) {
	h := syncrpc.NewHandler("/peer/v1/rpc", peerSyncRPC{q: q})
	h.ServeHTTP(w, r)
	return nil, nil
}
