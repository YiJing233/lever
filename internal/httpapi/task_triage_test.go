package httpapi_test

import (
	"testing"

	"lever/internal/app"
	"lever/internal/model"
)

func TestTaskTriageAndBatchQueueHTTP(t *testing.T) {
	f := newFixture(t)
	codexAgent := f.agent("codex")
	claudeAgent := f.agent("claude")

	// Capabilities reflect honest per-provider read-only tiers.
	var caps []model.TaskTriageAgentCapability
	f.request("GET", "/tasks/triage/capabilities", nil, 200, &caps)
	tierByAgent := map[string]model.TaskTriagePermissionTier{}
	for _, c := range caps {
		tierByAgent[c.AgentID] = c.PermissionTier
	}
	if tierByAgent[codexAgent.ID] != model.TaskTriagePermSandboxReadOnly {
		t.Fatalf("expected codex sandbox_readonly, got %+v", caps)
	}
	if tierByAgent[claudeAgent.ID] != model.TaskTriagePermPlanReadOnly {
		t.Fatalf("expected claude plan_readonly, got %+v", caps)
	}

	var w1, w2, wClosed model.WorkItem
	f.request("POST", "/tasks/work-items", model.UserWorkItemCreate{Title: "Add retry metric", Body: "Simple counter"}, 200, &w1)
	f.request("POST", "/tasks/work-items", model.UserWorkItemCreate{Title: "Refine dark contrast", Body: "Check board column"}, 200, &w2)
	f.request("POST", "/tasks/work-items", model.UserWorkItemCreate{Title: "Already closed"}, 200, &wClosed)
	f.boardAction(wClosed.ID, model.TaskLocation{Record: model.TaskRecordWorkItem}, "close", 200)

	// Start AI triage over HTTP: reuses dedicated read-only Topic run.
	cmdID := app.ID()
	var started model.TaskTriageSnapshot
	f.request("POST", "/tasks/triage", model.TaskTriageInput{
		CommandID:       cmdID,
		AgentID:         codexAgent.ID,
		ScopeLabel:      "todo",
		TotalCandidates: 2,
		Language:        "en-US",
		Tasks: []model.TaskTriageTarget{
			{ID: w1.ID, TaskLocation: model.TaskLocation{Record: model.TaskRecordWorkItem}},
			{ID: w2.ID, TaskLocation: model.TaskLocation{Record: model.TaskRecordWorkItem}},
		},
	}, 200, &started)
	if started.RunID == "" || started.PermissionTier != model.TaskTriagePermSandboxReadOnly || started.EffectivePermission != "read_only" {
		t.Fatalf("unexpected started triage snapshot: %+v", started)
	}

	// Idempotent retry returns same runId.
	var replay model.TaskTriageSnapshot
	f.request("POST", "/tasks/triage", model.TaskTriageInput{
		CommandID:       cmdID,
		AgentID:         codexAgent.ID,
		ScopeLabel:      "todo",
		TotalCandidates: 2,
		Language:        "en-US",
		Tasks: []model.TaskTriageTarget{
			{ID: w1.ID, TaskLocation: model.TaskLocation{Record: model.TaskRecordWorkItem}},
			{ID: w2.ID, TaskLocation: model.TaskLocation{Record: model.TaskRecordWorkItem}},
		},
	}, 200, &replay)
	if replay.RunID != started.RunID {
		t.Fatalf("expected idempotent retry run %s, got %s", started.RunID, replay.RunID)
	}

	f.wait(started.RunID, "completed")

	var run model.Run
	f.request("GET", "/runs/"+started.RunID, nil, 200, &run)
	if !run.DisableWriteTools || run.Selection.Permission != "read_only" {
		t.Fatalf("expected read-only locked triage run, got disableWriteTools=%v perm=%s", run.DisableWriteTools, run.Selection.Permission)
	}

	// Fake runtime replies with plain text -> gracefully degrades to Markdown fallback without error.
	var latest model.TaskTriageSnapshot
	f.request("GET", "/tasks/triage/latest", nil, 200, &latest)
	if latest.RunID != started.RunID || latest.Status != "completed" || !latest.Fallback {
		t.Fatalf("expected completed fallback snapshot, got %+v", latest)
	}

	// WorksSnapshot includes the ephemeral triage snapshot for remote/Hub sync.
	var ws model.WorksSnapshot
	f.request("GET", "/tasks/snapshot", nil, 200, &ws)
	if ws.TriageSnapshot == nil || ws.TriageSnapshot.RunID != started.RunID {
		t.Fatalf("expected WorksSnapshot.TriageSnapshot=%s, got %+v", started.RunID, ws.TriageSnapshot)
	}

	// Second triage run reuses the same dedicated source="triage" Chat with a new Topic session.
	var second model.TaskTriageSnapshot
	f.request("POST", "/tasks/triage", model.TaskTriageInput{
		CommandID: app.ID(),
		AgentID:   codexAgent.ID,
		Tasks:     []model.TaskTriageTarget{{ID: w1.ID, TaskLocation: model.TaskLocation{Record: model.TaskRecordWorkItem}}},
	}, 200, &second)
	if second.ChatID != started.ChatID || second.SessionID == started.SessionID {
		t.Fatalf("expected reused triage chat with new topic session; first=%+v second=%+v", started, second)
	}
	f.wait(second.RunID, "completed")

	// Clear snapshot removes KV pointer while keeping the underlying run readable.
	f.request("DELETE", "/tasks/triage/latest", nil, 200, nil)
	var afterClear *model.TaskTriageSnapshot
	f.request("GET", "/tasks/triage/latest", nil, 200, &afterClear)
	if afterClear != nil {
		t.Fatalf("expected nil snapshot after delete, got %+v", afterClear)
	}
	f.request("GET", "/runs/"+started.RunID, nil, 200, &run)

	// Pause both queues so we can verify batch enqueue across distinct agents and clean withdraw.
	paused := true
	f.request("PATCH", "/agents/"+codexAgent.ID+"/task-queue", model.AgentTaskQueueSettings{TaskQueuePaused: &paused}, 200, nil)
	f.request("PATCH", "/agents/"+claudeAgent.ID+"/task-queue", model.AgentTaskQueueSettings{TaskQueuePaused: &paused}, 200, nil)

	// Triaged tasks were NOT linked to the triage topic, so batch enqueue accepts them cleanly.
	q1, q2 := app.ID(), app.ID()
	var batch model.TaskQueueBatchResult
	f.request("POST", "/tasks/queue/batch", model.TaskQueueBatchInput{
		Items: []model.TaskQueueInput{
			{Record: model.TaskRecordWorkItem, TaskDispatch: model.TaskDispatch{TaskID: w1.ID, CommandID: q1, AgentID: codexAgent.ID}},
			{Record: model.TaskRecordWorkItem, TaskDispatch: model.TaskDispatch{TaskID: w2.ID, CommandID: q2, AgentID: claudeAgent.ID}},
			{Record: model.TaskRecordWorkItem, TaskDispatch: model.TaskDispatch{TaskID: wClosed.ID, CommandID: app.ID(), AgentID: codexAgent.ID}},
		},
	}, 200, &batch)
	if batch.Enqueued != 2 || batch.Skipped != 1 {
		t.Fatalf("unexpected batch enqueue HTTP result: %+v", batch)
	}
	if wf := f.taskWorkflow(w1.ID); wf.Queue == nil || wf.Queue.ID != q1 || wf.Queue.AgentID != codexAgent.ID {
		t.Fatalf("unexpected w1 queue: %+v", wf)
	}
	if wf := f.taskWorkflow(w2.ID); wf.Queue == nil || wf.Queue.ID != q2 || wf.Queue.AgentID != claudeAgent.ID {
		t.Fatalf("unexpected w2 queue: %+v", wf)
	}
}
