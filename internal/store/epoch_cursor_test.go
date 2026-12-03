package store

import (
	"database/sql"
	"sync"
	"testing"
	"time"

	"lever/internal/model"
)

func TestStoreEpochPersistenceAndSameTxSyncCursor(t *testing.T) {
	dir := t.TempDir()
	s1, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ep1 := s1.Epoch()
	if ep1 == "" {
		t.Fatal("expected non-empty db_epoch on Open")
	}
	if err := s1.Close(); err != nil {
		t.Fatal(err)
	}

	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if s2.Epoch() != ep1 {
		t.Fatalf("db_epoch changed across reopen: %q != %q", s2.Epoch(), ep1)
	}

	// Seed agent, chat, session, run and verify same-tx SyncCursor on ChatPage & SessionRunPage.
	run := model.Run{ID: "r-ep", ChatID: "c-ep", SessionID: "s-ep", AgentID: "a-ep", Status: "completed", Input: "hi"}
	if err := s2.Write(t.Context(), func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO agents(id,data) VALUES('a-ep',?)", JSON(model.Agent{ID: "a-ep", Name: "A"})); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO chats(id,agent_id,data) VALUES('c-ep','a-ep',?)", JSON(model.Chat{ID: "c-ep", AgentID: "a-ep", Title: "C"})); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO sessions(id,chat_id,kind,data) VALUES('s-ep','c-ep','main',?)", JSON(model.Session{ID: "s-ep", ChatID: "c-ep", AgentID: "a-ep", Kind: "main"})); err != nil {
			return err
		}
		return InsertRun(tx, &run, "cmd-ep", "h-ep")
	}); err != nil {
		t.Fatal(err)
	}

	chatView, err := s2.ChatPage(t.Context(), "c-ep", 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	if chatView.SyncCursor == nil || chatView.SyncCursor.Epoch != ep1 || chatView.SyncCursor.Sequence != chatView.Cursor || chatView.Cursor <= 0 {
		t.Fatalf("unexpected ChatPage SyncCursor: %+v cursor=%d", chatView.SyncCursor, chatView.Cursor)
	}
	sessRuns, err := s2.SessionRunPage(t.Context(), "s-ep", 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	if sessRuns.SyncCursor == nil || sessRuns.SyncCursor.Epoch != ep1 || sessRuns.SyncCursor.Sequence != sessRuns.Cursor {
		t.Fatalf("unexpected SessionRunPage SyncCursor: %+v cursor=%d", sessRuns.SyncCursor, sessRuns.Cursor)
	}

	// ReplayPageWithEpoch must stamp Epoch and force Reset when client epoch differs.
	page, err := s2.ReplayPageWithEpoch(t.Context(), ep1, 0)
	if err != nil || page.Reset || len(page.Events) == 0 || page.Events[0].Epoch != ep1 {
		t.Fatalf("unexpected same-epoch replay: %+v err=%v", page, err)
	}
	resetPage, err := s2.ReplayPageWithEpoch(t.Context(), "stale-old-epoch", chatView.Cursor)
	if err != nil || !resetPage.Reset || resetPage.Cursor != chatView.Cursor {
		t.Fatalf("expected epoch mismatch to trigger reset: %+v err=%v", resetPage, err)
	}
}

func TestLiveTextLatestWinsCoalescingAndHook(t *testing.T) {
	s := activityStore(t)
	item := model.Item{ID: "txt-1", Kind: "text", Status: "running", Text: "Hello"}
	run := model.Run{ID: "run-coal", ChatID: "chat", SessionID: "main", AgentID: "agent", Status: "running", Items: []model.Item{item}}

	var mu sync.Mutex
	var got []model.TextProgress
	stopHook := s.LiveText.RegisterHook(func(e model.Event) {
		if e.Progress == nil {
			return
		}
		mu.Lock()
		got = append(got, *e.Progress)
		mu.Unlock()
	})
	defer stopHook()

	s.LiveText.Checkpoint(run.ID, item, 1)
	// First token emits immediately (0ms TTFT); rapid burst within 60ms coalesces into one trailing latest-wins snapshot.
	s.LiveText.Publish(run, item.ID, 1, " w")
	s.LiveText.Publish(run, item.ID, 1, " wo")
	s.LiveText.Publish(run, item.ID, 1, " wor")
	s.LiveText.Publish(run, item.ID, 1, " world!")

	// Wait past the 60ms coalescing window.
	time.Sleep(100 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("expected 2 emitted frames (initial + coalesced latest-wins), got %d: %+v", len(got), got)
	}
	if got[0].Text != "Hello w" || got[0].Rev != 1 {
		t.Fatalf("unexpected initial frame: %+v", got[0])
	}
	if got[1].Text != "Hello world!" || got[1].Rev != 4 {
		t.Fatalf("unexpected coalesced latest-wins frame: %+v", got[1])
	}
}
