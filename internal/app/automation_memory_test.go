package app

import (
	"database/sql"
	"os"
	"strings"
	"testing"

	"lever/internal/model"
	"lever/internal/store"
)

func saveTestScheduleAutomation(t *testing.T, a *App, agentID, name, destMode string, memEnabled *bool) model.Automation {
	t.Helper()
	plan, err := a.SaveAutomation(t.Context(), "", model.AutomationInput{
		Name:   name,
		Prompt: "Propose one fresh idea.",
		Trigger: model.AutomationTrigger{
			Kind:     "schedule",
			Schedule: &model.AutomationSchedule{Time: "09:00", Timezone: "UTC"},
		},
		Destination: model.AutomationDestination{
			Mode:    destMode,
			AgentID: agentID,
		},
		MemoryEnabled: memEnabled,
	})
	if err != nil {
		t.Fatalf("SaveAutomation(%s): %v", name, err)
	}
	return plan
}

func TestAutomationMemoryDefaultsToggleAndValidation(t *testing.T) {
	a, agent := openMemoryTestApp(t)
	ctx := t.Context()

	// New topic and newChat automations default memoryEnabled to true; chat defaults to false.
	topicPlan := saveTestScheduleAutomation(t, a, agent.ID, "Daily Ideas", "topic", nil)
	if !topicPlan.EffectiveMemoryEnabled() {
		t.Fatalf("expected new topic automation memoryEnabled=true by default, got %+v", topicPlan.MemoryEnabled)
	}
	newChatPlan := saveTestScheduleAutomation(t, a, agent.ID, "Fresh Chat Loop", "newChat", nil)
	if !newChatPlan.EffectiveMemoryEnabled() {
		t.Fatalf("expected newChat automation memoryEnabled=true by default, got %+v", newChatPlan.MemoryEnabled)
	}
	chatPlan := saveTestScheduleAutomation(t, a, agent.ID, "Ongoing Chat Loop", "chat", nil)
	if chatPlan.EffectiveMemoryEnabled() {
		t.Fatalf("expected chat automation memoryEnabled=false by default, got %+v", chatPlan.MemoryEnabled)
	}

	// Explicit false on create is respected (user can opt out).
	optOut := false
	optOutPlan := saveTestScheduleAutomation(t, a, agent.ID, "Stateless Topic", "topic", &optOut)
	if optOutPlan.EffectiveMemoryEnabled() {
		t.Fatalf("expected explicit memoryEnabled=false honored on create")
	}

	// Legacy v0.4.0 JSON without memoryEnabled stays false when edited without specifying it.
	if err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE automations SET data=json_remove(data,'$.memoryEnabled') WHERE id=?", optOutPlan.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	legacyReloaded, err := a.Automation(ctx, optOutPlan.ID)
	if err != nil || legacyReloaded.EffectiveMemoryEnabled() {
		t.Fatalf("expected legacy automation without memoryEnabled to stay false, got %+v err=%v", legacyReloaded.MemoryEnabled, err)
	}
	editedLegacyInput := legacyReloaded.AutomationInput
	editedLegacyInput.MemoryEnabled = nil
	editedLegacyInput.Prompt = "Updated prompt without memory field"
	editedLegacy, err := a.SaveAutomation(ctx, optOutPlan.ID, editedLegacyInput)
	if err != nil || editedLegacy.EffectiveMemoryEnabled() {
		t.Fatalf("expected legacy automation edit preserving memoryEnabled=false, got %+v err=%v", editedLegacy.MemoryEnabled, err)
	}

	// Memory file is created lazily and supports Save / Append / Replace / Clear.
	emptyMem, err := a.AutomationMemory(ctx, topicPlan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if emptyMem.Content != "" || emptyMem.Bytes != 0 || emptyMem.MaxBytes != model.MaxAutomationMemoryBytes {
		t.Fatalf("unexpected empty automation memory: %+v", emptyMem)
	}
	if _, err := os.Stat(emptyMem.Path); !os.IsNotExist(err) {
		t.Fatalf("expected lazy file creation, stat err=%v", err)
	}

	if _, err := a.AppendAutomationMemory(ctx, topicPlan.ID, "- Rejected: checkpoint rewind", false, true); err != nil {
		t.Fatalf("AppendAutomationMemory: %v", err)
	}
	// Secret detection blocks credential writes from autonomous runs.
	fakeSecret := "sk-" + strings.Repeat("a", 24)
	if _, err := a.AppendAutomationMemory(ctx, topicPlan.ID, "- key "+fakeSecret, false, true); err == nil {
		t.Fatal("expected secret token rejected in automation memory append")
	}
	// Replace updates the recorded entry.
	replaced, err := a.ReplaceAutomationMemory(ctx, topicPlan.ID, "checkpoint rewind", "checkpoint rewind (too heavy)", true)
	if err != nil || !strings.Contains(replaced.Content, "checkpoint rewind (too heavy)") {
		t.Fatalf("ReplaceAutomationMemory failed: %+v err=%v", replaced, err)
	}
	// Over-limit rejection.
	if _, err := a.SaveAutomationMemory(ctx, topicPlan.ID, strings.Repeat("x", model.MaxAutomationMemoryBytes+1)); err == nil {
		t.Fatal("expected over-limit rejection")
	}

	// User can disable memory at any time; saved file stays intact on disk while writes are blocked.
	if err := a.SetAutomationMemoryEnabled(ctx, topicPlan.ID, false); err != nil {
		t.Fatalf("SetAutomationMemoryEnabled(false): %v", err)
	}
	if _, err := a.AppendAutomationMemory(ctx, topicPlan.ID, "- blocked while off", false, true); err == nil {
		t.Fatal("expected append rejected when automation memory is disabled")
	}
	stillThere, err := a.AutomationMemory(ctx, topicPlan.ID)
	if err != nil || !strings.Contains(stillThere.Content, "checkpoint rewind (too heavy)") {
		t.Fatalf("disabling memory should preserve stored content, got %+v err=%v", stillThere, err)
	}

	// Re-enabling restores access; saving empty string removes the file cleanly.
	if err := a.SetAutomationMemoryEnabled(ctx, topicPlan.ID, true); err != nil {
		t.Fatalf("SetAutomationMemoryEnabled(true): %v", err)
	}
	cleared, err := a.SaveAutomationMemory(ctx, topicPlan.ID, "   \n")
	if err != nil || cleared.Bytes != 0 {
		t.Fatalf("SaveAutomationMemory clear failed: %+v err=%v", cleared, err)
	}
	if _, err := os.Stat(cleared.Path); !os.IsNotExist(err) {
		t.Fatalf("expected file removed when cleared, stat err=%v", err)
	}

	// MemoryReview and SessionBound automations cannot enable cross-run automation memory.
	wantOn := true
	reviewPlan, err := a.SaveAutomation(ctx, "", model.AutomationInput{
		Name:          "Weekly Review",
		Prompt:        "Review memory",
		Trigger:       model.AutomationTrigger{Kind: "schedule", Schedule: &model.AutomationSchedule{Time: "10:00", Timezone: "UTC"}},
		Destination:   model.AutomationDestination{Mode: "topic", AgentID: agent.ID},
		MemoryReview:  "review",
		MemoryEnabled: &wantOn,
	})
	if err != nil {
		t.Fatal(err)
	}
	if reviewPlan.EffectiveMemoryEnabled() {
		t.Fatalf("memory review automation must not enable cross-run automation memory")
	}
	if err := a.SetAutomationMemoryEnabled(ctx, reviewPlan.ID, true); err == nil {
		t.Fatal("expected SetAutomationMemoryEnabled rejected for memory review automation")
	}
}

func TestAutomationMemoryContextFollowupCLIAndRemember(t *testing.T) {
	a, agent := openMemoryTestApp(t)
	ctx := t.Context()

	// Disable Agent global memory to verify Automation Memory works independently!
	agentMemOff := false
	agent.Profile.MemoryEnabled = &agentMemOff
	var err error
	agent, err = a.SaveAgent(ctx, agent)
	if err != nil {
		t.Fatal(err)
	}

	plan := saveTestScheduleAutomation(t, a, agent.ID, "Idea Scout", "topic", nil)

	// Create a dedicated automation chat + topic session and seed its opening automation run.
	chat, err := a.CreateChat(ctx, agent.ID, "Idea Scout")
	if err != nil {
		t.Fatal(err)
	}
	topicSession := model.Session{
		ID:        "topic-auto-1",
		ChatID:    chat.ID,
		AgentID:   agent.ID,
		Kind:      "topic",
		Title:     plan.Name,
		Scope:     agent.Profile.Scope,
		Selection: model.Selection{Provider: agent.Profile.Provider},
	}
	openingRun := model.Run{
		ID:           "run-auto-1",
		SessionID:    topicSession.ID,
		ChatID:       chat.ID,
		AgentID:      agent.ID,
		AutomationID: plan.ID,
		Operation:    "topic",
		Input:        "Propose one idea",
		Status:       "completed",
		CreatedAt:    now(),
	}
	if err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO sessions(id,chat_id,kind,data) VALUES(?,?,?,?)", topicSession.ID, chat.ID, topicSession.Kind, store.JSON(topicSession)); err != nil {
			return err
		}
		if err := store.InsertRun(tx, &openingRun, "cmd-auto-1", "h1"); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO automation_runs(id,automation_id,name,trigger,created_at,event_count,run_id,status,error,work_item,done,target_id,agent_id,event_payload)
VALUES(?,?,?,?,?,0,?,'completed','',0,0,'',?,'')`, "ar-1", plan.ID, plan.Name, "schedule", now(), openingRun.ID, agent.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Empty automation memory still injects the empty guidance block on turn 1.
	e1 := &execution{app: a, ctx: ctx, profile: agent.Profile, session: topicSession, run: openingRun}
	ctx1, err := e1.turnMemoryContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ctx1, `<lever-automation-memory automation="`+plan.ID+`" status="empty">`) ||
		!strings.Contains(ctx1, "lever memory append --scope automation") {
		t.Fatalf("expected empty automation memory prompt block, got: %q", ctx1)
	}

	// 2. Follow-up user turn in that Topic has empty run.AutomationID, yet resolves the automation
	//    and can read/write via execution CLI even in read_only mode.
	followupRun := model.Run{
		ID:        "run-followup-2",
		SessionID: topicSession.ID,
		ChatID:    chat.ID,
		AgentID:   agent.ID,
		Selection: model.Selection{Permission: "read_only"},
		Status:    "running",
	}
	owner := &execution{
		app:          a,
		ctx:          ctx,
		contextToken: "tok-followup",
		profile:      agent.Profile,
		session:      topicSession,
		run:          followupRun,
	}
	a.mu.Lock()
	a.active[followupRun.ID] = owner
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.active, followupRun.ID)
		a.mu.Unlock()
	}()

	auth := "Bearer tok-followup"
	if _, err := a.MemoryWriteCLI(ctx, auth, MemoryWriteInput{
		Scope:  "automation",
		Action: "append",
		Text:   "- Rejected: turn checkpoint rewind",
	}); err != nil {
		t.Fatalf("follow-up MemoryWriteCLI(--scope automation) failed: %v", err)
	}
	readOut, err := a.MemoryReadCLI(ctx, auth, "automation", "", "")
	if err != nil || !strings.Contains(readOut.Content, "Rejected: turn checkpoint rewind") {
		t.Fatalf("follow-up MemoryReadCLI(--scope automation) failed: %+v err=%v", readOut, err)
	}

	// 3. Next automation run (fresh Topic) receives the persisted rejection in <lever-automation-memory>.
	nextTopic := model.Session{ID: "topic-auto-2", ChatID: chat.ID, AgentID: agent.ID, Kind: "topic", Scope: agent.Profile.Scope}
	nextRun := model.Run{ID: "run-auto-2", SessionID: nextTopic.ID, ChatID: chat.ID, AgentID: agent.ID, AutomationID: plan.ID}
	e2 := &execution{app: a, ctx: ctx, profile: agent.Profile, session: nextTopic, run: nextRun}
	ctx2, err := e2.turnMemoryContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ctx2, "Rejected: turn checkpoint rewind") || strings.Contains(ctx2, `status="empty"`) {
		t.Fatalf("expected persisted automation memory injected on next run, got: %q", ctx2)
	}

	// 4. /remember inside the automation Topic writes to the automation MEMORY.md (even with Agent memory disabled).
	rememberRun, err := a.Send(ctx, model.SendInput{
		CommandID: "cmd-remember-auto-1",
		ChatID:    chat.ID,
		SessionID: topicSession.ID,
		Operation: "reply",
		Text:      "/remember Rejected: second idea too complex",
	})
	if err != nil {
		t.Fatalf("/remember in automation Topic failed: %v", err)
	}
	if len(rememberRun.Items) == 0 || !strings.Contains(rememberRun.Items[0].Text, plan.Name) {
		t.Fatalf("expected /remember reply mentioning automation name, got %+v", rememberRun.Items)
	}
	memAfterRemember, err := a.AutomationMemory(ctx, plan.ID)
	if err != nil || !strings.Contains(memAfterRemember.Content, "- Rejected: second idea too complex") {
		t.Fatalf("expected /remember appended to automation MEMORY.md, got %+v err=%v", memAfterRemember, err)
	}
	agentMem, err := a.AgentMemory(ctx, agent.ID)
	if err != nil || agentMem.Content != "" {
		t.Fatalf("expected Agent MEMORY.md untouched, got %+v err=%v", agentMem, err)
	}

	// 5. Turning automation memory OFF stops injection and makes /remember fall back to Agent memory.
	if err := a.SetAutomationMemoryEnabled(ctx, plan.ID, false); err != nil {
		t.Fatal(err)
	}
	ctxOff, err := e2.turnMemoryContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ctxOff != "" {
		t.Fatalf("expected zero injection when automation memory disabled, got: %q", ctxOff)
	}
	// With Agent memory still disabled and automation memory now off, /remember rejects cleanly.
	if _, err := a.Send(ctx, model.SendInput{
		CommandID: "cmd-remember-auto-off",
		ChatID:    chat.ID,
		SessionID: topicSession.ID,
		Operation: "reply",
		Text:      "/remember should fail when both disabled",
	}); err == nil {
		t.Fatal("expected /remember rejected when both automation and agent memory are disabled")
	}

	// 6. Existing shared user Chat: normal user message does NOT hijack automation memory.
	sharedChat, err := a.CreateChat(ctx, agent.ID, "Daily Coding")
	if err != nil {
		t.Fatal(err)
	}
	sharedMain := model.Session{ID: "main-shared", ChatID: sharedChat.ID, AgentID: agent.ID, Kind: "main", Scope: agent.Profile.Scope}
	sharedOn := true
	sharedPlan, err := a.SaveAutomation(ctx, "", model.AutomationInput{
		Name:          "Shared Chat Check",
		Prompt:        "Check status",
		Trigger:       model.AutomationTrigger{Kind: "schedule", Schedule: &model.AutomationSchedule{Time: "09:00", Timezone: "UTC"}},
		Destination:   model.AutomationDestination{Mode: "chat", ChatID: sharedChat.ID, AgentID: agent.ID},
		MemoryEnabled: &sharedOn,
	})
	if err != nil {
		t.Fatal(err)
	}
	sharedAutoRun := model.Run{ID: "run-shared-auto", SessionID: sharedMain.ID, ChatID: sharedChat.ID, AgentID: agent.ID, AutomationID: sharedPlan.ID, Status: "completed", CreatedAt: now()}
	if err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO sessions(id,chat_id,kind,data) VALUES(?,?,?,?)", sharedMain.ID, sharedChat.ID, "main", store.JSON(sharedMain)); err != nil {
			return err
		}
		if err := store.InsertRun(tx, &sharedAutoRun, "cmd-shared-1", "hs1"); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO automation_runs(id,automation_id,name,trigger,created_at,event_count,run_id,status,error,work_item,done,target_id,agent_id,event_payload)
VALUES(?,?,?,?,?,0,?,'completed','',0,0,'',?,'')`, "ar-shared", sharedPlan.ID, sharedPlan.Name, "schedule", now(), sharedAutoRun.ID, agent.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := a.resolveSessionAutomationForMemory(ctx, a.Store.ReadDB(), "", sharedMain); err != nil || ok {
		t.Fatalf("existing shared user chat must not hijack follow-up turns to automation memory, ok=%v err=%v", ok, err)
	}
	if resolved, ok, err := a.resolveSessionAutomationForMemory(ctx, a.Store.ReadDB(), sharedPlan.ID, sharedMain); err != nil || !ok || resolved.ID != sharedPlan.ID {
		t.Fatalf("automated run itself in shared chat must still resolve automation memory, resolved=%+v ok=%v err=%v", resolved, ok, err)
	}
}
