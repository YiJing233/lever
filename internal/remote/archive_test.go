package remote

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"lever/internal/app"
	"lever/internal/model"
	p "lever/internal/remoteproto"
	"lever/internal/store"
)

func TestProjectRunItemsPreservesFinalTextAfterVerboseTools(t *testing.T) {
	var items []model.Item
	hugeTool := strings.Repeat("tool-output-line\n", 1500) // ~25 KB per tool item
	for i := 0; i < 60; i++ {
		items = append(items, model.Item{
			ID:    fmt.Sprintf("tool-%d", i),
			Kind:  "tool",
			Title: fmt.Sprintf("Command step %d", i),
			Text:  hugeTool,
		})
	}
	finalReply := "### 最终总结\n\n已完成方案同步、本地校验、分组提交并推送至 `origin/main`。"
	items = append(items, model.Item{
		ID:   "text-final",
		Kind: "text",
		Text: finalReply,
	})

	projected, stepCount, _ := projectRunItems(items, false, true)
	if len(projected) != len(items) || stepCount != 60 {
		t.Fatalf("expected all %d items preserved (stepCount=60), got %d (stepCount=%d)", len(items), len(projected), stepCount)
	}
	last := projected[len(projected)-1]
	if last.ID != "text-final" || last.Kind != "text" || last.Text != finalReply || last.Truncated {
		t.Fatalf("final text item not preserved intact: %+v", last)
	}

	// Verify two-stage lazy projection omits all 60 tool steps while reporting stepCount=60 and full final text.
	lazyItems, lazyStepCount, _ := projectRunItems(items, false, false)
	if len(lazyItems) != 1 || lazyStepCount != 60 || lazyItems[0].Text != finalReply {
		t.Fatalf("expected lazy projection to contain only final text + stepCount=60, got len=%d stepCount=%d", len(lazyItems), lazyStepCount)
	}
	steps := projectRunSteps(items)
	if len(steps) != 60 {
		t.Fatalf("expected projectRunSteps to return all 60 tool steps on demand, got %d", len(steps))
	}
	peerCopy := model.Run{ID: "run-peer", Items: append([]model.Item(nil), items...)}
	stripLazySteps(&peerCopy)
	if len(peerCopy.Items) != 1 || peerCopy.StepCount != 60 || peerCopy.Items[0].Text != finalReply {
		t.Fatalf("expected peer stripLazySteps to keep only prose + stepCount=60, got len=%d stepCount=%d", len(peerCopy.Items), peerCopy.StepCount)
	}
}

func TestProjectRunItemsPreservesQuestionAnchorOrder(t *testing.T) {
	items := []model.Item{
		{ID: "tool-1", Kind: "tool", Title: "Inspect", Text: "inspect output"},
		{ID: "text-1", Kind: "text", Text: "Before question"},
		{ID: "req-1", Kind: "question", Status: "completed"},
		{ID: "tool-2", Kind: "tool", Title: "Apply", Text: "apply output"},
		{ID: "text-2", Kind: "text", Text: "After question"},
		{ID: "steer-1", Kind: "user", Status: "completed", Message: &model.Message{ID: "steer-1", Input: "Follow-up"}},
		{ID: "text-3", Kind: "text", Text: "After steer"},
	}

	lazyItems, lazySteps, _ := projectRunItems(items, false, false)
	if lazySteps != 2 {
		t.Fatalf("expected 2 tool steps (excluding question anchor), got %d", lazySteps)
	}
	wantKinds := []string{"text", "question", "text", "user", "text"}
	if len(lazyItems) != len(wantKinds) {
		t.Fatalf("expected %d projected items, got %d: %+v", len(wantKinds), len(lazyItems), lazyItems)
	}
	for i, kind := range wantKinds {
		if lazyItems[i].Kind != kind {
			t.Fatalf("item %d: expected kind %q, got %+v", i, kind, lazyItems[i])
		}
	}
	if lazyItems[1].ID != "req-1" {
		t.Fatalf("expected question anchor ID req-1, got %+v", lazyItems[1])
	}

	steps := projectRunSteps(items)
	if len(steps) != 2 || steps[0].ID != "tool-1" || steps[1].ID != "tool-2" {
		t.Fatalf("expected projectRunSteps to exclude question anchor, got %+v", steps)
	}

	peerCopy := model.Run{ID: "run-q", Items: append([]model.Item(nil), items...)}
	stripLazySteps(&peerCopy)
	if peerCopy.StepCount != 2 || len(peerCopy.Items) != 5 || peerCopy.Items[1].Kind != "question" || peerCopy.Items[1].ID != "req-1" {
		t.Fatalf("expected stripLazySteps to keep question anchor in place, got stepCount=%d items=%+v", peerCopy.StepCount, peerCopy.Items)
	}
}

func TestProjectClearedPausedSessionAndAggregateDiff(t *testing.T) {
	dir := t.TempDir()
	a, err := app.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx := context.Background()

	err = a.Store.Write(ctx, func(tx *sql.Tx) error {
		ag := model.Agent{ID: "ag-1", Name: "Agent", CreatedAt: "2026-11-28T09:00:00Z"}
		if _, err := tx.Exec("INSERT INTO agents(id,data) VALUES(?,?)", ag.ID, store.JSON(ag)); err != nil {
			return err
		}
		ch := model.Chat{ID: "ch-1", AgentID: ag.ID, Title: "Chat", SharedScope: &model.SharedScope{HubID: "h1", SpaceID: "s1"}}
		if _, err := tx.Exec("INSERT INTO chats(id,agent_id,data) VALUES(?,?,?)", ch.ID, ch.AgentID, store.JSON(ch)); err != nil {
			return err
		}
		sess := model.Session{ID: "sess-1", ChatID: ch.ID, AgentID: ag.ID, Kind: "topic", Title: "Paused Cleared", QueuePaused: true}
		act := model.Conversation{
			ID:              sess.ID,
			ChatID:          ch.ID,
			AgentID:         ag.ID,
			Kind:            "topic",
			Title:           "Paused Cleared",
			MessageAt:       "2026-11-28T10:00:00.000000000Z",
			FinishedAt:      "2026-11-28T10:05:30.123456789Z",
			UnreadSequence:  50,
			ReadSequence:    50,
			ClearedSequence: 50,
		}
		if _, err := tx.Exec("INSERT INTO sessions(id,chat_id,kind,data,activity) VALUES(?,?,?,?,?)", sess.ID, sess.ChatID, sess.Kind, store.JSON(sess), store.JSON(act)); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO remote_memberships(hub,space,origin,credential,epoch,expose_all) VALUES('h1','s1','','{}','e1',1)"); err != nil {
			return err
		}
		run := model.Run{
			ID:             "run-1",
			SessionID:      sess.ID,
			ChatID:         ch.ID,
			AgentID:        ag.ID,
			Status:         "paused",
			Sequence:       1,
			UnreadSequence: 50,
			Input:          "do work",
			CreatedAt:      "2026-11-28T10:00:00Z",
			StartedAt:      "2026-11-28T10:00:05Z",
			FinishedAt:     "2026-11-28T10:02:18Z",
			TurnDiff: &model.TurnPatch{
				Reported: true,
				Files: []model.DiffFile{
					{Path: "a.go", Additions: 100, Deletions: 20},
					{Path: "b.go", Additions: 144, Deletions: 260},
				},
			},
			Items: []model.Item{{ID: "i1", Kind: "text", Text: "partial reply"}},
		}
		if _, err := tx.Exec("INSERT INTO runs(id,session_id,chat_id,agent_id,command_id,input_hash,status,data) VALUES(?,?,?,?,?,?,?,?)",
			run.ID, run.SessionID, run.ChatID, run.AgentID, "c1", "h1", run.Status, store.JSON(run)); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	m := p.Membership{Hub: p.Identity{ID: "h1"}, SpaceID: "s1"}
	tx, err := a.Store.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	agRec, err := project(ctx, tx, m, object{kind: "agent", id: "ag-1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if agRec.CreatedAt != "2026-11-28T09:00:00Z" {
		t.Fatalf("expected agent CreatedAt to be preserved, got %q", agRec.CreatedAt)
	}

	sessRec, err := project(ctx, tx, m, object{kind: "session", id: "sess-1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if sessRec.ActiveStatus != "" || sessRec.QueuePaused {
		t.Fatalf("expected cleared paused session to project idle/not-paused, got activeStatus=%q queuePaused=%v", sessRec.ActiveStatus, sessRec.QueuePaused)
	}
	if sessRec.MessageAt != "2026-11-28T10:00:00.000000000Z" || sessRec.FinishedAt != "2026-11-28T10:05:30.123456789Z" {
		t.Fatalf("expected session activity timestamps to be preserved, got messageAt=%q finishedAt=%q", sessRec.MessageAt, sessRec.FinishedAt)
	}

	runRec, err := project(ctx, tx, m, object{kind: "run", id: "run-1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if runRec.Status != "interrupted" {
		t.Fatalf("expected paused run on cleared session to project as stopped (interrupted), got %q", runRec.Status)
	}
	if runRec.UnreadSequence != 50 {
		t.Fatalf("expected run archive projection to preserve unreadSequence=50, got %d", runRec.UnreadSequence)
	}
	if runRec.CreatedAt != "2026-11-28T10:00:00Z" || runRec.StartedAt != "2026-11-28T10:00:05Z" || runRec.FinishedAt != "2026-11-28T10:02:18Z" || runRec.UpdatedAt != "2026-11-28T10:02:18Z" {
		t.Fatalf("expected run timing fields to be preserved, got createdAt=%q startedAt=%q finishedAt=%q updatedAt=%q", runRec.CreatedAt, runRec.StartedAt, runRec.FinishedAt, runRec.UpdatedAt)
	}
	if len(runRec.Files) != 0 {
		t.Fatalf("expected per-file Files list to be omitted in favor of aggregate Diff, got %d files", len(runRec.Files))
	}
	if runRec.Diff == nil || runRec.Diff.Files != 2 || runRec.Diff.Additions != 244 || runRec.Diff.Deletions != 280 {
		t.Fatalf("unexpected aggregate Diff: %+v", runRec.Diff)
	}
}

func TestMarkSessionsClearedStopsPausedRuns(t *testing.T) {
	dir := t.TempDir()
	a, err := app.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx := context.Background()

	err = a.Store.Write(ctx, func(tx *sql.Tx) error {
		ag := model.Agent{ID: "ag-1", Name: "Agent"}
		if _, err := tx.Exec("INSERT INTO agents(id,data) VALUES(?,?)", ag.ID, store.JSON(ag)); err != nil {
			return err
		}
		ch := model.Chat{ID: "ch-1", AgentID: ag.ID, Title: "Chat"}
		if _, err := tx.Exec("INSERT INTO chats(id,agent_id,data) VALUES(?,?,?)", ch.ID, ch.AgentID, store.JSON(ch)); err != nil {
			return err
		}
		sess := model.Session{ID: "sess-p", ChatID: ch.ID, AgentID: ag.ID, Kind: "topic", Title: "Paused", QueuePaused: true}
		act := model.Conversation{ID: sess.ID, ChatID: ch.ID, AgentID: ag.ID, Kind: "topic", Title: "Paused", UnreadSequence: 10, ReadSequence: 10}
		if _, err := tx.Exec("INSERT INTO sessions(id,chat_id,kind,data,activity) VALUES(?,?,?,?,?)", sess.ID, sess.ChatID, sess.Kind, store.JSON(sess), store.JSON(act)); err != nil {
			return err
		}
		run := model.Run{ID: "run-p", SessionID: sess.ID, ChatID: ch.ID, AgentID: ag.ID, Status: "paused", Sequence: 1, Input: "work"}
		if _, err := tx.Exec("INSERT INTO runs(id,session_id,chat_id,agent_id,command_id,input_hash,status,data) VALUES(?,?,?,?,?,?,?,?)",
			run.ID, run.SessionID, run.ChatID, run.AgentID, "c1", "h1", run.Status, store.JSON(run)); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := a.MarkSessionsCleared(ctx, []model.ClearMark{{SessionID: "sess-p", Sequence: 10}}); err != nil {
		t.Fatal(err)
	}

	run, err := store.Get[model.Run](ctx, a.Store.DB, "SELECT data FROM runs WHERE id='run-p'")
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != "interrupted" {
		t.Fatalf("expected paused run to be marked interrupted on clear, got %q", run.Status)
	}
	sess, err := store.Get[model.Session](ctx, a.Store.DB, "SELECT data FROM sessions WHERE id='sess-p'")
	if err != nil {
		t.Fatal(err)
	}
	if sess.QueuePaused {
		t.Fatalf("expected queuePaused to be cleared when clearing idle session")
	}
}

func TestMarkSessionsClearedSkipsRunningAndPendingSessions(t *testing.T) {
	dir := t.TempDir()
	a, err := app.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx := context.Background()

	err = a.Store.Write(ctx, func(tx *sql.Tx) error {
		ag := model.Agent{ID: "ag-1", Name: "Agent"}
		if _, err := tx.Exec("INSERT INTO agents(id,data) VALUES(?,?)", ag.ID, store.JSON(ag)); err != nil {
			return err
		}
		ch := model.Chat{ID: "ch-1", AgentID: ag.ID, Title: "Chat"}
		if _, err := tx.Exec("INSERT INTO chats(id,agent_id,data) VALUES(?,?,?)", ch.ID, ch.AgentID, store.JSON(ch)); err != nil {
			return err
		}
		insertSess := func(id, title string) error {
			sess := model.Session{ID: id, ChatID: ch.ID, AgentID: ag.ID, Kind: "topic", Title: title}
			act := model.Conversation{ID: id, ChatID: ch.ID, AgentID: ag.ID, Kind: "topic", Title: title, UnreadSequence: 10, ReadSequence: 10}
			_, err := tx.Exec("INSERT INTO sessions(id,chat_id,kind,data,activity) VALUES(?,?,?,?,?)", sess.ID, sess.ChatID, sess.Kind, store.JSON(sess), store.JSON(act))
			return err
		}
		insertRun := func(id, sessID, status string, seq int64) error {
			run := model.Run{ID: id, SessionID: sessID, ChatID: ch.ID, AgentID: ag.ID, Status: status, Sequence: seq, Input: "work"}
			_, err := tx.Exec("INSERT INTO runs(id,session_id,chat_id,agent_id,command_id,input_hash,status,data) VALUES(?,?,?,?,?,?,?,?)",
				run.ID, run.SessionID, run.ChatID, run.AgentID, "c-"+id, "h-"+id, run.Status, store.JSON(run))
			return err
		}
		for i, tc := range []struct{ sess, run, status string }{
			{"sess-running", "run-running", "running"},
			{"sess-queued", "run-queued", "queued"},
			{"sess-waiting", "run-waiting", "waiting_user"},
			{"sess-done", "run-done", "completed"},
		} {
			if err := insertSess(tc.sess, tc.sess); err != nil {
				return err
			}
			if err := insertRun(tc.run, tc.sess, tc.status, int64(i+1)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	err = a.MarkSessionsCleared(ctx, []model.ClearMark{
		{SessionID: "sess-running", Sequence: 10},
		{SessionID: "sess-queued", Sequence: 10},
		{SessionID: "sess-waiting", Sequence: 10},
		{SessionID: "sess-done", Sequence: 10},
	})
	if err != nil {
		t.Fatal(err)
	}

	clearedSeq := func(sessID string) int64 {
		t.Helper()
		var seq int64
		if err := a.Store.DB.QueryRowContext(ctx, "SELECT coalesce(json_extract(activity,'$.clearedSequence'),0) FROM sessions WHERE id=?", sessID).Scan(&seq); err != nil {
			t.Fatal(err)
		}
		return seq
	}

	for _, id := range []string{"sess-running", "sess-queued", "sess-waiting"} {
		if seq := clearedSeq(id); seq != 0 {
			t.Fatalf("expected active session %s not to be cleared, got clearedSequence=%d", id, seq)
		}
	}
	if seq := clearedSeq("sess-done"); seq != 10 {
		t.Fatalf("expected completed session sess-done to be cleared to 10, got %d", seq)
	}
}

func TestMarkSessionsPinnedSyncAndBlocksTopicClear(t *testing.T) {
	dir := t.TempDir()
	a, err := app.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx := context.Background()

	err = a.Store.Write(ctx, func(tx *sql.Tx) error {
		ag := model.Agent{ID: "ag-1", Name: "Agent"}
		if _, err := tx.Exec("INSERT INTO agents(id,data) VALUES(?,?)", ag.ID, store.JSON(ag)); err != nil {
			return err
		}
		ch := model.Chat{ID: "ch-1", AgentID: ag.ID, Title: "Chat"}
		if _, err := tx.Exec("INSERT INTO chats(id,agent_id,data) VALUES(?,?,?)", ch.ID, ch.AgentID, store.JSON(ch)); err != nil {
			return err
		}
		for _, id := range []string{"topic-1", "topic-2"} {
			sess := model.Session{ID: id, ChatID: ch.ID, AgentID: ag.ID, Kind: "topic", Title: id}
			act := model.Conversation{ID: id, ChatID: ch.ID, AgentID: ag.ID, Kind: "topic", Title: id, UnreadSequence: 5, ReadSequence: 5}
			if _, err := tx.Exec("INSERT INTO sessions(id,chat_id,kind,data,activity) VALUES(?,?,?,?,?)", sess.ID, sess.ChatID, sess.Kind, store.JSON(sess), store.JSON(act)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := a.MarkSessionsPinned(ctx, []model.PinMark{{SessionID: "topic-1", PinnedAt: 1700000001000}}); err != nil {
		t.Fatal(err)
	}

	// Clearing both topics must skip pinned topic-1 and clear unpinned topic-2.
	if err := a.MarkSessionsCleared(ctx, []model.ClearMark{
		{SessionID: "topic-1", Sequence: 5},
		{SessionID: "topic-2", Sequence: 5},
	}); err != nil {
		t.Fatal(err)
	}

	ov, err := a.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]model.Conversation{}
	for _, c := range ov.Conversations {
		byID[c.ID] = c
	}
	if byID["topic-1"].PinnedAt != 1700000001000 {
		t.Fatalf("expected topic-1 pinnedAt=1700000001000, got %d", byID["topic-1"].PinnedAt)
	}
	if byID["topic-1"].ClearedSequence != 0 {
		t.Fatalf("expected pinned topic-1 not to be cleared, got clearedSequence=%d", byID["topic-1"].ClearedSequence)
	}
	if byID["topic-2"].ClearedSequence != 5 {
		t.Fatalf("expected unpinned topic-2 to be cleared, got clearedSequence=%d", byID["topic-2"].ClearedSequence)
	}

	// Unpinning topic-1 removes pinnedAt and allows clearing.
	if err := a.MarkSessionsPinned(ctx, []model.PinMark{{SessionID: "topic-1", PinnedAt: 0}}); err != nil {
		t.Fatal(err)
	}
	if err := a.MarkSessionsCleared(ctx, []model.ClearMark{{SessionID: "topic-1", Sequence: 5}}); err != nil {
		t.Fatal(err)
	}
	ov, err = a.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range ov.Conversations {
		if c.ID == "topic-1" {
			if c.PinnedAt != 0 {
				t.Fatalf("expected topic-1 unpinned, got pinnedAt=%d", c.PinnedAt)
			}
			if c.ClearedSequence != 5 {
				t.Fatalf("expected unpinned topic-1 to clear, got clearedSequence=%d", c.ClearedSequence)
			}
		}
	}
}
