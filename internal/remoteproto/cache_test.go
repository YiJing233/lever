package remoteproto

import (
	"encoding/json"
	"errors"
	"net/url"
	"testing"

	"lever/internal/model"
)

func TestSliceCachedPageTopicRunsSetsNextBefore(t *testing.T) {
	raw, err := json.Marshal(struct {
		model.SessionRuns
		Requests []model.Request `json:"requests"`
	}{
		SessionRuns: model.SessionRuns{
			Runs: []model.Run{
				{ID: "r4", Sequence: 40},
				{ID: "r3", Sequence: 30},
				{ID: "r2", Sequence: 20},
				{ID: "r1", Sequence: 10},
			},
			Cursor:     40,
			NextBefore: 0,
		},
	})
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}

	// First page sliced below cached length must publish NextBefore for the returned tail.
	firstBytes, err := SliceCachedPage(raw, "sessions/topic-1/runs", url.Values{"limit": {"2"}})
	if err != nil {
		t.Fatalf("slice first page: %v", err)
	}
	var first model.SessionRuns
	if err := json.Unmarshal(firstBytes, &first); err != nil {
		t.Fatalf("unmarshal first page: %v", err)
	}
	if len(first.Runs) != 2 || first.Runs[0].ID != "r4" || first.Runs[1].ID != "r3" {
		t.Fatalf("unexpected first page runs: %+v", first.Runs)
	}
	if first.NextBefore != 30 {
		t.Fatalf("first.NextBefore = %d, want 30", first.NextBefore)
	}

	// Second page reaches the beginning of the cached topic and preserves NextBefore == 0.
	secondBytes, err := SliceCachedPage(raw, "sessions/topic-1/runs", url.Values{"limit": {"2"}, "before": {"30"}})
	if err != nil {
		t.Fatalf("slice second page: %v", err)
	}
	var second model.SessionRuns
	if err := json.Unmarshal(secondBytes, &second); err != nil {
		t.Fatalf("unmarshal second page: %v", err)
	}
	if len(second.Runs) != 2 || second.Runs[0].ID != "r2" || second.Runs[1].ID != "r1" {
		t.Fatalf("unexpected second page runs: %+v", second.Runs)
	}
	if second.NextBefore != 0 {
		t.Fatalf("second.NextBefore = %d, want 0", second.NextBefore)
	}

	// Requesting older than the cached tail returns 503 offline error.
	_, err = SliceCachedPage(raw, "sessions/topic-1/runs", url.Values{"limit": {"2"}, "before": {"10"}})
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != 503 {
		t.Fatalf("expected 503 HTTPError past cache tail, got %v", err)
	}
}

func TestSliceCachedPageChatSetsHasMore(t *testing.T) {
	raw, err := json.Marshal(model.ChatView{
		Entries: []model.TimelineEntry{
			{SessionID: "t1", RunID: "r1", Kind: "topic", Sequence: 10},
			{SessionID: "t2", RunID: "r2", Kind: "topic", Sequence: 20},
			{SessionID: "t3", RunID: "r3", Kind: "topic", Sequence: 30},
		},
		Runs: []model.Run{
			{ID: "r1", Sequence: 10},
			{ID: "r2", Sequence: 20},
			{ID: "r3", Sequence: 30},
		},
		HasMore: false,
	})
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}

	sliced, err := SliceCachedPage(raw, "chats/chat-1", url.Values{"limit": {"2"}})
	if err != nil {
		t.Fatalf("slice chat: %v", err)
	}
	var page model.ChatView
	if err := json.Unmarshal(sliced, &page); err != nil {
		t.Fatalf("unmarshal chat: %v", err)
	}
	if len(page.Entries) != 2 || page.Entries[0].Sequence != 20 || page.Entries[1].Sequence != 30 {
		t.Fatalf("unexpected chat entries: %+v", page.Entries)
	}
	if !page.HasMore {
		t.Fatalf("expected page.HasMore == true after slicing")
	}
}
