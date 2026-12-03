package syncrpc

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"lever/internal/model"
	p "lever/internal/remoteproto"
)

type stubSyncHandler struct {
	mu       sync.Mutex
	epoch    string
	seq      int64
	receipts map[string]p.Receipt
	readSeq  map[string]int64
	clearSeq map[string]int64
}

func (s *stubSyncHandler) GetOverview(_ context.Context, _ *GetOverviewRequest) (*GetOverviewResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := model.SyncCursor{Epoch: s.epoch, Sequence: s.seq}
	return &GetOverviewResponse{
		Overview:   p.NodeOverview{Cursor: s.seq, SyncCursor: &cur, Node: p.NodeDescriptor{NodeID: "node-1", Online: true}},
		SyncCursor: cur,
	}, nil
}

func (s *stubSyncHandler) GetChatPage(_ context.Context, req *GetChatPageRequest) (*GetChatPageResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := model.SyncCursor{Epoch: s.epoch, Sequence: s.seq}
	runs := []model.Run{
		{ID: "r-10", ChatID: req.ChatID, Sequence: 10, Status: "completed"},
		{ID: "r-20", ChatID: req.ChatID, Sequence: 20, Status: "running"},
	}
	ids, minSeq := ComputeWindowBounds(runs)
	return &GetChatPageResponse{
		View:              model.ChatView{Chat: model.Chat{ID: req.ChatID}, Runs: runs, Cursor: s.seq, SyncCursor: &cur},
		SyncCursor:        cur,
		WindowRunIDs:      ids,
		WindowMinSequence: minSeq,
	}, nil
}

func (s *stubSyncHandler) GetTopicRuns(_ context.Context, req *GetTopicRunsRequest) (*GetTopicRunsResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := model.SyncCursor{Epoch: s.epoch, Sequence: s.seq}
	runs := []model.Run{{ID: "r-30", SessionID: req.SessionID, Sequence: 30, Status: "completed"}}
	ids, minSeq := ComputeWindowBounds(runs)
	return &GetTopicRunsResponse{
		Page:              model.SessionRuns{Runs: runs, Cursor: s.seq, SyncCursor: &cur},
		SyncCursor:        cur,
		WindowRunIDs:      ids,
		WindowMinSequence: minSeq,
	}, nil
}

func (s *stubSyncHandler) SendMessage(_ context.Context, req *SendMessageRequest) (*SendMessageResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.receipts[req.Input.CommandID]; ok {
		return &SendMessageResponse{Receipt: existing}, nil
	}
	s.seq++
	rec := p.Receipt{ID: req.Input.CommandID, Status: "accepted", RunID: "run-" + req.Input.CommandID, ChatID: req.Input.ChatID}
	s.receipts[req.Input.CommandID] = rec
	return &SendMessageResponse{Receipt: rec}, nil
}

func (s *stubSyncHandler) LookupCommand(_ context.Context, req *LookupCommandRequest) (*LookupCommandResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.receipts[req.CommandID]
	if !ok {
		return &LookupCommandResponse{Found: false}, nil
	}
	return &LookupCommandResponse{Found: true, Receipt: &rec}, nil
}

func (s *stubSyncHandler) MarkRead(_ context.Context, req *MarkReadRequest) (*MarkReadResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, it := range req.Items {
		if it.Sequence > s.readSeq[it.SessionID] {
			s.readSeq[it.SessionID] = it.Sequence
		}
	}
	return &MarkReadResponse{OK: true}, nil
}

func (s *stubSyncHandler) MarkCleared(_ context.Context, req *MarkClearedRequest) (*MarkClearedResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, it := range req.Items {
		s.clearSeq[it.SessionID] = it.Sequence
	}
	return &MarkClearedResponse{OK: true}, nil
}

func TestSyncServiceConnectRPCRoundTrip(t *testing.T) {
	stub := &stubSyncHandler{
		epoch:    "epoch-abc",
		seq:      42,
		receipts: map[string]p.Receipt{},
		readSeq:  map[string]int64{},
		clearSeq: map[string]int64{},
	}
	srv := httptest.NewServer(NewHandler("/peer/v1/rpc", stub))
	defer srv.Close()

	client := NewClient(http.DefaultClient, srv.URL+"/peer/v1/rpc")
	ctx := t.Context()

	// 1. GetOverview returns atomic SyncCursor.
	ov, err := client.GetOverview(ctx, &GetOverviewRequest{IncludeProgress: true})
	if err != nil {
		t.Fatal(err)
	}
	if ov.SyncCursor.Epoch != "epoch-abc" || ov.SyncCursor.Sequence != 42 {
		t.Fatalf("unexpected overview cursor: %+v", ov.SyncCursor)
	}

	// 2. GetChatPage returns WindowRunIDs + WindowMinSequence + SyncCursor.
	chatPage, err := client.GetChatPage(ctx, &GetChatPageRequest{ChatID: "chat-1", Limit: 30})
	if err != nil {
		t.Fatal(err)
	}
	if chatPage.WindowMinSequence != 10 || len(chatPage.WindowRunIDs) != 2 || chatPage.SyncCursor.Epoch != "epoch-abc" {
		t.Fatalf("unexpected chat page bounds: %+v", chatPage)
	}

	// 3. Empty CommandID must fail with CodeInvalidArgument.
	if _, err := client.SendMessage(ctx, &SendMessageRequest{Input: model.SendInput{ChatID: "chat-1", Text: "no id"}}); err == nil {
		t.Fatal("expected missing commandId to fail")
	} else {
		var ce *connect.Error
		if !errors.As(err, &ce) || ce.Code() != connect.CodeInvalidArgument {
			t.Fatalf("expected CodeInvalidArgument, got %v", err)
		}
	}

	// 4. SendMessage + LookupCommand idempotent round-trip.
	sent1, err := client.SendMessage(ctx, &SendMessageRequest{Input: model.SendInput{CommandID: "cmd-1", ChatID: "chat-1", Text: "hello"}})
	if err != nil || sent1.Receipt.RunID != "run-cmd-1" {
		t.Fatalf("unexpected SendMessage response: %+v err=%v", sent1, err)
	}
	sent2, err := client.SendMessage(ctx, &SendMessageRequest{Input: model.SendInput{CommandID: "cmd-1", ChatID: "chat-1", Text: "hello"}})
	if err != nil || sent2.Receipt.RunID != sent1.Receipt.RunID {
		t.Fatalf("idempotent SendMessage mismatch: %+v vs %+v err=%v", sent2, sent1, err)
	}
	found, err := client.LookupCommand(ctx, &LookupCommandRequest{CommandID: "cmd-1"})
	if err != nil || !found.Found || found.Receipt == nil || found.Receipt.RunID != "run-cmd-1" {
		t.Fatalf("unexpected LookupCommand result: %+v err=%v", found, err)
	}
	missing, err := client.LookupCommand(ctx, &LookupCommandRequest{CommandID: "cmd-missing"})
	if err != nil || missing.Found {
		t.Fatalf("expected missing command not found, got %+v err=%v", missing, err)
	}

	// 5. MarkRead & MarkCleared.
	if _, err := client.MarkRead(ctx, &MarkReadRequest{Items: []model.ReadMark{{SessionID: "s1", Sequence: 99}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.MarkCleared(ctx, &MarkClearedRequest{Items: []model.ClearMark{{SessionID: "s1", Sequence: 99}}}); err != nil {
		t.Fatal(err)
	}
	if stub.readSeq["s1"] != 99 || stub.clearSeq["s1"] != 99 {
		t.Fatalf("unexpected read/clear marks: read=%d clear=%d", stub.readSeq["s1"], stub.clearSeq["s1"])
	}
}
