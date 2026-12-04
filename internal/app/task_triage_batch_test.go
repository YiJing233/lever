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
	ext, err := a.ExternalTasks(ctx)
	if err != nil || len(ext) != 2 {
		t.Fatalf("unexpected external tasks: %+v, %v", ext, err)
	}
	for _, item := range ext {
		if item.IntakeMode != model.TaskSourceIntakeModeTriage {
			t.Fatalf("expected triage intake mode on external task, got %+v", item)
		}
	}

	// Accepting an external task succeeds, marks accepted=true, and unaccept reverts cleanly.
	loc := model.TaskLocation{Record: model.TaskRecordExternal}
	if err := a.UpdateTaskWorkflow(ctx, ext[0].ID, model.TaskWorkflowUpdate{TaskLocation: loc, Action: "accept"}); err != nil {
		t.Fatalf("accept external task failed: %v", err)
	}
	wfByID := func() map[string]model.TaskWorkflow {
		t.Helper()
		list, err := a.TaskWorkflows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := make(map[string]model.TaskWorkflow, len(list))
		for _, wf := range list {
			out[wf.TaskID] = wf
		}
		return out
	}
	if !wfByID()[ext[0].ID].Accepted {
		t.Fatalf("expected accepted=true after accept: %+v", wfByID()[ext[0].ID])
	}

	// Accepted external task stays visible even when removed from remote scope.
	if err := a.saveTaskSync(ctx, "src", plugin.TaskSourceBatch{VisibleIDs: []string{}}, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	remaining, err := a.ExternalTasks(ctx)
	if err != nil || len(remaining) != 1 || remaining[0].ID != ext[0].ID {
		t.Fatalf("expected accepted external task to stay visible out of scope, got %+v, %v", remaining, err)
	}

	// Unaccept returns external task back to unconfirmed state.
	if err := a.saveTaskSync(ctx, "src", plugin.TaskSourceBatch{VisibleIDs: []string{"1", "2"}}, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := a.UpdateTaskWorkflow(ctx, ext[0].ID, model.TaskWorkflowUpdate{TaskLocation: loc, Action: "unaccept"}); err != nil {
		t.Fatalf("unaccept external task failed: %v", err)
	}
	if wfByID()[ext[0].ID].Accepted {
		t.Fatalf("expected accepted=false after unaccept: %+v", wfByID()[ext[0].ID])
	}

	// Switching intake mode to todo immediately updates ExternalTasks without re-pulling.
	todoMode := model.TaskSourceIntakeModeTodo
	if err := a.UpdateTaskSource(ctx, "src", model.TaskSourceUpdate{IntakeMode: &todoMode}); err != nil {
		t.Fatal(err)
	}
	ext, err = a.ExternalTasks(ctx)
	if err != nil || len(ext) != 2 || ext[0].IntakeMode != model.TaskSourceIntakeModeTodo {
		t.Fatalf("expected intakeMode=todo after source update, got %+v, %v", ext, err)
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

	item1, err := a.CreateUserWorkItem(ctx, model.UserWorkItemCreate{Title: "First item"})
	if err != nil {
		t.Fatal(err)
	}
	item2, err := a.CreateUserWorkItem(ctx, model.UserWorkItemCreate{Title: "Second item"})
	if err != nil {
		t.Fatal(err)
	}
	doneItem, err := a.CreateUserWorkItem(ctx, model.UserWorkItemCreate{Title: "Done item"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetWorkItemDone(ctx, doneItem.ID, true); err != nil {
		t.Fatal(err)
	}

	loc := model.TaskLocation{Record: model.TaskRecordWorkItem}
	future := time.Now().Add(2 * time.Hour).UnixMilli()
	past := time.Now().Add(-time.Minute).UnixMilli()

	// Past or >1y snooze is rejected.
	if err := a.UpdateTaskWorkflow(ctx, item1.ID, model.TaskWorkflowUpdate{
		TaskLocation: loc, Action: "snooze", SnoozedUntil: past,
	}); err == nil {
		t.Fatal("expected past snooze time to fail")
	}

	// Batch snooze applies to open items and cleanly skips the completed item via savepoint.
	res, err := a.BatchUpdateTaskWorkflow(ctx, model.TaskWorkflowBatchUpdate{
		Action:       "snooze",
		SnoozedUntil: future,
		Items: []model.TaskWorkflowBatchTarget{
			{ID: item1.ID, TaskLocation: loc},
			{ID: doneItem.ID, TaskLocation: loc},
			{ID: item2.ID, TaskLocation: loc},
		},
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

	workflows, err := a.TaskWorkflows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wfMap := map[string]model.TaskWorkflow{}
	for _, wf := range workflows {
		wfMap[wf.TaskID] = wf
	}
	if wfMap[item1.ID].SnoozedUntil != future || wfMap[item2.ID].SnoozedUntil != future {
		t.Fatalf("expected snoozedUntil=%d on both items, got %+v", future, wfMap)
	}

	// Batch archive clears snooze and closes both items; batch reopen restores them.
	archiveRes, err := a.BatchUpdateTaskWorkflow(ctx, model.TaskWorkflowBatchUpdate{
		Action: "close",
		Items: []model.TaskWorkflowBatchTarget{
			{ID: item1.ID, TaskLocation: loc},
			{ID: item2.ID, TaskLocation: loc},
		},
	})
	if err != nil || archiveRes.Updated != 2 || archiveRes.Skipped != 0 {
		t.Fatalf("batch archive failed: %+v, %v", archiveRes, err)
	}
	workflows, _ = a.TaskWorkflows(ctx)
	wfMap = map[string]model.TaskWorkflow{}
	for _, wf := range workflows {
		wfMap[wf.TaskID] = wf
	}
	if !wfMap[item1.ID].Closed || wfMap[item1.ID].SnoozedUntil != 0 || !wfMap[item2.ID].Closed {
		t.Fatalf("archive should close items and clear snooze: %+v", wfMap)
	}

	reopenRes, err := a.BatchUpdateTaskWorkflow(ctx, model.TaskWorkflowBatchUpdate{
		Action: "reopen",
		Items: []model.TaskWorkflowBatchTarget{
			{ID: item1.ID, TaskLocation: loc},
			{ID: item2.ID, TaskLocation: loc},
		},
	})
	if err != nil || reopenRes.Updated != 2 {
		t.Fatalf("batch reopen failed: %+v, %v", reopenRes, err)
	}
	workflows, _ = a.TaskWorkflows(ctx)
	wfMap = map[string]model.TaskWorkflow{}
	for _, wf := range workflows {
		wfMap[wf.TaskID] = wf
	}
	if wfMap[item1.ID].Closed || wfMap[item2.ID].Closed {
		t.Fatalf("reopen should restore both items: %+v", wfMap)
	}

	// Completing a snoozed work item clears its snooze automatically.
	if err := a.UpdateTaskWorkflow(ctx, item1.ID, model.TaskWorkflowUpdate{
		TaskLocation: loc, Action: "snooze", SnoozedUntil: future,
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.SetWorkItemDone(ctx, item1.ID, true); err != nil {
		t.Fatal(err)
	}
	workflows, _ = a.TaskWorkflows(ctx)
	for _, wf := range workflows {
		if wf.TaskID == item1.ID && wf.SnoozedUntil != 0 {
			t.Fatalf("expected marking done to clear snooze: %+v", wf)
		}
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
	wi, err := a.CreateUserWorkItem(ctx, model.UserWorkItemCreate{
		Title:    "Snoozed deadline item",
		Deadline: &model.TaskDeadlineInput{DueAt: dueSoon},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Snooze the work item past the reminder check time.
	snoozeUntil := now.Add(2 * time.Hour).UnixMilli()
	if err := a.UpdateTaskWorkflow(ctx, wi.ID, model.TaskWorkflowUpdate{
		TaskLocation: model.TaskLocation{Record: model.TaskRecordWorkItem},
		Action:       "snooze",
		SnoozedUntil: snoozeUntil,
	}); err != nil {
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
	if err := a.UpdateTaskWorkflow(ctx, wi.ID, model.TaskWorkflowUpdate{
		TaskLocation: model.TaskLocation{Record: model.TaskRecordWorkItem},
		Action:       "unsnooze",
	}); err != nil {
		t.Fatal(err)
	}
	ext, err := a.ExternalTasks(ctx)
	if err != nil || len(ext) != 1 {
		t.Fatalf("expected 1 external task, got %+v, %v", ext, err)
	}
	if err := a.UpdateTaskWorkflow(ctx, ext[0].ID, model.TaskWorkflowUpdate{
		TaskLocation: model.TaskLocation{Record: model.TaskRecordExternal},
		Action:       "accept",
	}); err != nil {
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
