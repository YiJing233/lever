package app

import (
	"testing"
	"time"

	"lever/internal/model"
	"lever/internal/plugin"
	"lever/internal/store"
)

func TestTaskSourceIntakeModeAndExternalTriageLifecycle(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &App{Store: db}
	ctx := t.Context()
	if err := a.initPlugins(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO task_sources(id,plugin_id,contribution_id,target_id,name)
VALUES('src','lever.github','github','acme/demo','acme/demo')`); err != nil {
		t.Fatal(err)
	}

	// Default intake mode on existing/new sources is triage.
	src, err := taskSource(ctx, db.DB, "src")
	if err != nil || src.IntakeMode != model.TaskSourceIntakeModeTriage {
		t.Fatalf("expected default triage intake mode, got %+v, %v", src, err)
	}

	batch := plugin.TaskSourceBatch{
		Name: "acme/demo",
		Items: []plugin.TaskSourceItem{
			{TaskSourceRef: plugin.TaskSourceRef{ExternalID: "1", Reference: "#1"}, Kind: "issue", State: "open", Title: "Issue one"},
			{TaskSourceRef: plugin.TaskSourceRef{ExternalID: "2", Reference: "#2"}, Kind: "pr", State: "open", Title: "PR two"},
		},
		VisibleIDs: []string{"1", "2"},
	}
	if err := a.saveTaskSync(ctx, "src", batch, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	ext, err := a.Issues(ctx)
	if err != nil || len(ext) != 2 {
		t.Fatalf("unexpected external issues: %+v, %v", ext, err)
	}
	for _, item := range ext {
		if item.Status != model.IssueStatusTriage || item.BoardStatus != model.IssueBoardStatusTriage {
			t.Fatalf("expected triage status on external issue, got %+v", item)
		}
	}

	// Accepting an external issue succeeds, marks status=todo, and unaccept reverts cleanly.
	if _, err := a.UpdateIssue(ctx, ext[0].ID, model.IssueUpdate{Action: "accept"}); err != nil {
		t.Fatalf("accept external issue failed: %v", err)
	}
	issueByID := func() map[string]model.Issue {
		t.Helper()
		list, err := a.Issues(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := make(map[string]model.Issue, len(list))
		for _, iss := range list {
			out[iss.ID] = iss
		}
		return out
	}
	if issueByID()[ext[0].ID].Status != model.IssueStatusTodo {
		t.Fatalf("expected status=todo after accept: %+v", issueByID()[ext[0].ID])
	}

	// Accepted external issue stays visible even when removed from remote scope.
	if err := a.saveTaskSync(ctx, "src", plugin.TaskSourceBatch{VisibleIDs: []string{}}, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	remaining, err := a.Issues(ctx)
	if err != nil || len(remaining) != 1 || remaining[0].ID != ext[0].ID {
		t.Fatalf("expected accepted external issue to stay visible out of scope, got %+v, %v", remaining, err)
	}

	// Unaccept returns external issue back to triage state.
	if err := a.saveTaskSync(ctx, "src", plugin.TaskSourceBatch{VisibleIDs: []string{"1", "2"}}, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := a.UpdateIssue(ctx, ext[0].ID, model.IssueUpdate{Action: "unaccept"}); err != nil {
		t.Fatalf("unaccept external issue failed: %v", err)
	}
	if issueByID()[ext[0].ID].Status != model.IssueStatusTriage {
		t.Fatalf("expected status=triage after unaccept: %+v", issueByID()[ext[0].ID])
	}

	// Switching intake mode to todo immediately updates unaccepted issues without re-pulling.
	todoMode := model.TaskSourceIntakeModeTodo
	if err := a.UpdateTaskSource(ctx, "src", model.TaskSourceUpdate{IntakeMode: &todoMode}); err != nil {
		t.Fatal(err)
	}
	ext, err = a.Issues(ctx)
	if err != nil || len(ext) != 2 || ext[0].Status != model.IssueStatusTodo {
		t.Fatalf("expected status=todo after source update, got %+v, %v", ext, err)
	}

	// Invalid intake mode is rejected.
	badMode := model.TaskSourceIntakeMode("invalid")
	if err := a.UpdateTaskSource(ctx, "src", model.TaskSourceUpdate{IntakeMode: &badMode}); err == nil {
		t.Fatal("expected invalid intake mode to fail")
	}
}

func TestTaskSnoozeAndBatchWorkflowPartialSavepoint(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &App{Store: db}
	ctx := t.Context()
	if err := a.initPlugins(ctx); err != nil {
		t.Fatal(err)
	}

	item1, err := a.CreateIssue(ctx, model.IssueCreate{Title: "First item"})
	if err != nil {
		t.Fatal(err)
	}
	item2, err := a.CreateIssue(ctx, model.IssueCreate{Title: "Second item"})
	if err != nil {
		t.Fatal(err)
	}
	doneItem, err := a.CreateIssue(ctx, model.IssueCreate{Title: "Done item"})
	if err != nil {
		t.Fatal(err)
	}
	doneTrue := true
	if _, err := a.UpdateIssue(ctx, doneItem.ID, model.IssueUpdate{Done: &doneTrue}); err != nil {
		t.Fatal(err)
	}

	future := time.Now().Add(2 * time.Hour).UnixMilli()
	past := time.Now().Add(-time.Minute).UnixMilli()

	// Past or >1y snooze is rejected.
	if _, err := a.UpdateIssue(ctx, item1.ID, model.IssueUpdate{SnoozedUntil: &past}); err == nil {
		t.Fatal("expected past snooze time to fail")
	}

	// Batch snooze applies to open items and cleanly skips the completed item.
	res, err := a.BatchUpdateIssues(ctx, model.IssueBatchUpdate{
		Action:       "snooze",
		SnoozedUntil: future,
		IDs:          []string{item1.ID, doneItem.ID, item2.ID},
	})
	if err != nil {
		t.Fatalf("batch snooze failed: %v", err)
	}
	if res.Updated != 2 || res.Skipped != 1 || len(res.Results) != 3 {
		t.Fatalf("unexpected batch snooze result: %+v", res)
	}
	if res.Results[1].ID != doneItem.ID || res.Results[1].Outcome != "skipped" {
		t.Fatalf("expected done item to be skipped, got %+v", res.Results[1])
	}

	list, err := a.Issues(ctx)
	if err != nil {
		t.Fatal(err)
	}
	issMap := map[string]model.Issue{}
	for _, iss := range list {
		issMap[iss.ID] = iss
	}
	if issMap[item1.ID].SnoozedUntil != future || issMap[item2.ID].SnoozedUntil != future {
		t.Fatalf("expected snoozedUntil=%d on both items, got %+v", future, issMap)
	}

	// Batch archive clears snooze and archives both items; batch reopen restores them.
	archiveRes, err := a.BatchUpdateIssues(ctx, model.IssueBatchUpdate{
		Action: "archive",
		IDs:    []string{item1.ID, item2.ID},
	})
	if err != nil || archiveRes.Updated != 2 || archiveRes.Skipped != 0 {
		t.Fatalf("batch archive failed: %+v, %v", archiveRes, err)
	}
	list, _ = a.Issues(ctx)
	issMap = map[string]model.Issue{}
	for _, iss := range list {
		issMap[iss.ID] = iss
	}
	if !issMap[item1.ID].Archived || issMap[item1.ID].SnoozedUntil != 0 || !issMap[item2.ID].Archived {
		t.Fatalf("archive should archive items and clear snooze: %+v", issMap)
	}

	reopenRes, err := a.BatchUpdateIssues(ctx, model.IssueBatchUpdate{
		Action: "reopen",
		IDs:    []string{item1.ID, item2.ID},
	})
	if err != nil || reopenRes.Updated != 2 {
		t.Fatalf("batch reopen failed: %+v, %v", reopenRes, err)
	}
	list, _ = a.Issues(ctx)
	issMap = map[string]model.Issue{}
	for _, iss := range list {
		issMap[iss.ID] = iss
	}
	if issMap[item1.ID].Archived || issMap[item2.ID].Archived {
		t.Fatalf("reopen should restore both items: %+v", issMap)
	}

	// Completing a snoozed issue clears its snooze automatically.
	if _, err := a.UpdateIssue(ctx, item1.ID, model.IssueUpdate{SnoozedUntil: &future}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.UpdateIssue(ctx, item1.ID, model.IssueUpdate{Done: &doneTrue}); err != nil {
		t.Fatal(err)
	}
	got, err := a.Issue(ctx, item1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.SnoozedUntil != 0 {
		t.Fatalf("expected marking done to clear snooze: %+v", got)
	}
}

func TestSnoozedAndUnconfirmedExternalTasksSuppressDeadlineReminders(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &App{Store: db}
	ctx := t.Context()
	if err := a.initPlugins(ctx); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Truncate(time.Minute)
	dueSoon := now.Add(15 * time.Minute).UnixMilli()
	wi, err := a.CreateIssue(ctx, model.IssueCreate{
		Title:    "Snoozed deadline item",
		Deadline: &model.TaskDeadlineInput{DueAt: dueSoon},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Snooze the issue past the reminder check time.
	snoozeUntil := now.Add(2 * time.Hour).UnixMilli()
	if _, err := a.UpdateIssue(ctx, wi.ID, model.IssueUpdate{SnoozedUntil: &snoozeUntil}); err != nil {
		t.Fatal(err)
	}

	// Also add a triage-mode external task with a synced dueAt soon.
	if _, err := db.DB.Exec(`INSERT INTO task_sources(id,plugin_id,contribution_id,target_id,name,intake_mode)
VALUES('src-triage','lever.lark-todos','lark-todos','acct','Lark','triage')`); err != nil {
		t.Fatal(err)
	}
	if err := a.saveTaskSync(ctx, "src-triage", plugin.TaskSourceBatch{
		Name: "Lark",
		Items: []plugin.TaskSourceItem{{
			TaskSourceRef: plugin.TaskSourceRef{ExternalID: "lark-1"},
			Kind:          "todo",
			State:         "open",
			Title:         "Triage external deadline",
			DueAt:         dueSoon,
		}},
		VisibleIDs: []string{"lark-1"},
	}, "", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	candidates, err := a.loadReminderCandidates(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 0 {
		t.Fatalf("expected snoozed and unconfirmed triage tasks to be excluded from reminder candidates, got %+v", candidates)
	}

	// Once unsnoozed and accepted, both become reminder candidates.
	var zero int64
	if _, err := a.UpdateIssue(ctx, wi.ID, model.IssueUpdate{SnoozedUntil: &zero}); err != nil {
		t.Fatal(err)
	}
	ext, err := a.Issues(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var extID string
	for _, iss := range ext {
		if iss.SourceKind == model.IssueSourceExternal {
			extID = iss.ID
		}
	}
	if extID == "" {
		t.Fatalf("expected 1 external issue, got %+v", ext)
	}
	if _, err := a.UpdateIssue(ctx, extID, model.IssueUpdate{Action: "accept"}); err != nil {
		t.Fatal(err)
	}

	candidates, err = a.loadReminderCandidates(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 2 {
		t.Fatalf("expected both unsnoozed work item and accepted external task as reminder candidates, got %+v", candidates)
	}
}
