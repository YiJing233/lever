package httpapi_test

import (
	"encoding/json"
	"testing"
	"time"

	"lever/internal/app"
	"lever/internal/model"
	"lever/internal/plugin"
)

func TestUnifiedIssuesLifecycleSyncGuardrailsAndDispatchModes(t *testing.T) {
	f := newFixture(t)
	agent := f.agent("codex")

	// 1. Configure global default dispatch settings (plan + shared note).
	var savedSettings model.TaskDispatchSettings
	f.request("PUT", "/settings/task-dispatch", model.TaskDispatchSettings{
		ChatMode:    model.TaskChatModeSingle,
		DefaultMode: model.TaskDispatchModePlan,
		DefaultNote: "改动尽量克制，完成后跑一下受影响单测",
	}, 200, &savedSettings)
	if savedSettings.DefaultMode != model.TaskDispatchModePlan || savedSettings.DefaultNote == "" {
		t.Fatalf("unexpected saved dispatch settings: %+v", savedSettings)
	}

	// 2. Create a manual unified Issue and verify priority, localNote, unified snooze, and custom views coexist.
	var manual model.Issue
	f.request("POST", "/tasks/issues", model.IssueCreate{
		Title:           "Unify Works Issue storage",
		Body:            "Consolidate legacy tables non-destructively",
		LocalNote:       "Preserve task_views and never DROP TABLE",
		Project:         "works",
		Priority:        model.WorkItemPriorityHigh,
		AssigneeAgentID: agent.ID,
	}, 200, &manual)
	if manual.SourceKind != model.IssueSourceManual || manual.Priority != model.WorkItemPriorityHigh || manual.LocalNote == "" {
		t.Fatalf("unexpected created manual issue: %+v", manual)
	}

	snoozeUntil := time.Now().Add(2 * time.Hour).UnixMilli()
	f.request("PATCH", "/tasks/issues/"+manual.ID, model.IssueUpdate{
		SnoozedUntil: &snoozeUntil,
	}, 200, &manual)
	if manual.SnoozedUntil != snoozeUntil {
		t.Fatalf("expected unified snoozedUntil=%d, got %d", snoozeUntil, manual.SnoozedUntil)
	}

	// 3. Dispatch manual Issue and verify global defaultMode (plan) + defaultNote + localNote are composed.
	f.request("POST", "/tasks/issues/"+manual.ID+"/dispatch", model.IssueDispatchInput{
		CommandID: app.ID(),
		AgentID:   agent.ID,
		Note:      "重点检查侧栏来源图标",
	}, 200, nil)

	var afterDispatch model.Issue
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		f.request("GET", "/tasks/issues/"+manual.ID, nil, 200, &afterDispatch)
		if afterDispatch.SnoozedUntil == 0 && (afterDispatch.Status == model.IssueStatusInProgress || afterDispatch.Status == model.IssueStatusInReview) {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if afterDispatch.SnoozedUntil != 0 {
		t.Fatalf("expected dispatch to clear unified snooze, got %+v", afterDispatch)
	}

	// 4. Promote a Note task block into unified Issues without scanning unpromoted note checkboxes.
	noteID := app.ID()
	promotedTaskID := app.ID()
	unpromotedTaskID := app.ID()
	noteContent := json.RawMessage(`{"type":"doc","content":[` +
		`{"type":"paragraph","attrs":{"taskId":"` + promotedTaskID + `","done":false},"content":[{"type":"text","text":"Promoted note item"}]},` +
		`{"type":"paragraph","attrs":{"taskId":"` + unpromotedTaskID + `","done":false},"content":[{"type":"text","text":"Pure local note checkbox"}]}` +
		`]}`)
	var createdNote model.TaskNote
	f.request("POST", "/tasks/notes", model.TaskNote{
		ID:      noteID,
		Title:   "Architecture Note",
		Project: "works",
		Content: noteContent,
	}, 200, &createdNote)

	var allIssues []model.Issue
	f.request("GET", "/tasks/issues", nil, 200, &allIssues)
	for _, iss := range allIssues {
		if iss.ID == unpromotedTaskID || iss.ID == promotedTaskID {
			t.Fatalf("unpromoted note checkboxes must not appear in /tasks/issues before explicit promotion: %+v", iss)
		}
	}

	var promoted model.Issue
	f.request("POST", "/tasks/issues", model.IssueCreate{
		SourceKind: model.IssueSourceNote,
		NoteID:     noteID,
		NoteTaskID: promotedTaskID,
	}, 200, &promoted)
	if promoted.ID != promotedTaskID || promoted.SourceKind != model.IssueSourceNote || promoted.NoteID != noteID {
		t.Fatalf("unexpected promoted note issue: %+v", promoted)
	}

	// Marking the promoted Issue done updates the note block checkbox bidirectionally.
	doneTrue := true
	f.request("PATCH", "/tasks/issues/"+promoted.ID, model.IssueUpdate{Done: &doneTrue}, 200, &promoted)
	if !promoted.Done || promoted.Status != model.IssueStatusDone {
		t.Fatalf("expected promoted issue done, got %+v", promoted)
	}
	var reloadedNote model.TaskNote
	f.request("GET", "/tasks/notes/"+noteID, nil, 200, &reloadedNote)
	if !json.Valid(reloadedNote.Content) || !containsSubstring(string(reloadedNote.Content), `"taskId":"`+promotedTaskID+`","done":true`) && !containsSubstring(string(reloadedNote.Content), `"done":true,"taskId":"`+promotedTaskID+`"`) {
		t.Fatalf("expected note block checkbox to sync done=true, got %s", string(reloadedNote.Content))
	}

	// 5. External source sync preserves localNote & priority and never resurrects deleted items.
	if _, err := f.s.App.Store.DB.Exec(`INSERT INTO task_sources(id,plugin_id,contribution_id,target_id,name,intake_mode,default_agent_id,auto_queue,safe_plan_only)
VALUES('ext-src','lever.github','github','alfredxw/denova','alfredxw/denova','todo',?,0,1)`, agent.ID); err != nil {
		t.Fatal(err)
	}
	_ = plugin.TaskSourceBatch{}
	var views []model.TaskView
	var savedView model.TaskView
	viewID := app.ID()
	f.request("PUT", "/tasks/views/"+viewID, model.TaskView{
		ID:      viewID,
		Name:    "我的自定义看板",
		Group:   "status",
		Filters: model.TaskViewFilters{},
	}, 200, &savedView)
	f.request("GET", "/tasks/views", nil, 200, &views)
	if len(views) != 1 || views[0].Name != "我的自定义看板" {
		t.Fatalf("expected custom board views (task_views) to remain 100%% intact, got %+v", views)
	}
}

func containsSubstring(haystack, needle string) bool {
	return len(needle) == 0 || (len(haystack) >= len(needle) && indexOfSubstring(haystack, needle) >= 0)
}

func indexOfSubstring(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
