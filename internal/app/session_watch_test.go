package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lever/internal/browseruse"
	"lever/internal/model"
	"lever/internal/store"
)

func seedWatchExecution(t *testing.T, a *App, label, token, automationID string, quiet bool) (*execution, model.Session) {
	t.Helper()
	ctx := t.Context()
	conn, err := a.SaveProvider(ctx, ProviderInput{
		Provider: model.Provider{
			PluginID:       "lever.codex",
			ContributionID: "codex",
			Type:           "codex",
			Name:           "Watch runtime " + label,
			Enabled:        true,
		},
	})
	if err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}
	agent, err := a.SaveAgent(ctx, model.Agent{
		Name: "Watch Agent " + label,
		Profile: model.Profile{
			Provider: conn.ID,
			Scope:    model.Scope{Roots: []model.Root{{ID: "r-" + label, Path: t.TempDir()}}, PrimaryRootID: "r-" + label},
		},
	})
	if err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	chat, err := a.CreateChat(ctx, agent.ID, "Release "+label)
	if err != nil {
		t.Fatalf("CreateChat: %v", err)
	}
	sess := model.Session{
		ID:        "sess-" + label,
		ChatID:    chat.ID,
		AgentID:   agent.ID,
		Kind:      "main",
		Title:     "Release " + label,
		Scope:     agent.Profile.Scope,
		CreatedAt: now(),
	}
	run := model.Run{
		ID:           "run-" + label,
		SessionID:    sess.ID,
		ChatID:       chat.ID,
		AgentID:      agent.ID,
		AutomationID: automationID,
		Status:       "running",
		Quiet:        quiet,
		CreatedAt:    now(),
	}
	if err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO sessions(id,chat_id,kind,data) VALUES(?,?,?,?)", sess.ID, chat.ID, sess.Kind, store.JSON(sess)); err != nil {
			return err
		}
		return store.InsertRun(tx, &run, "cmd-"+label, "hash-"+label)
	}); err != nil {
		t.Fatalf("seed session/run: %v", err)
	}
	execCtx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	persisted := make(chan struct{})
	close(persisted)
	e := &execution{
		app:          a,
		ctx:          execCtx,
		cancel:       cancel,
		run:          run,
		session:      sess,
		profile:      agent.Profile,
		token:        token,
		contextToken: token,
		persisted:    persisted,
		requests:     map[string]chan model.Answer{},
	}
	a.mu.Lock()
	a.active[run.ID] = e
	a.mu.Unlock()
	a.wakeKeepAwake()
	t.Cleanup(func() {
		a.mu.Lock()
		delete(a.active, run.ID)
		a.mu.Unlock()
	})
	return e, sess
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestQuestionNoTimeoutAndRequiredSecret(t *testing.T) {
	a, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx := t.Context()

	normal := model.Request{
		Kind:      "question",
		Questions: []model.Question{{ID: "q1", Text: "Proceed?"}},
	}
	if _, ok, err := prepareQuestionDeadline(ctx, a.Store.ReadDB(), &normal); err != nil || !ok || normal.ExpiresAt == "" {
		t.Fatalf("normal question expected deadline, got ok=%v expires=%q err=%v", ok, normal.ExpiresAt, err)
	}

	noTimeout := model.Request{
		Kind:      "question",
		NoTimeout: true,
		Questions: []model.Question{{ID: "q1", Text: "Approve deploy?"}},
	}
	if _, ok, err := prepareQuestionDeadline(ctx, a.Store.ReadDB(), &noTimeout); err != nil || ok || noTimeout.ExpiresAt != "" {
		t.Fatalf("NoTimeout question must not get deadline, got ok=%v expires=%q err=%v", ok, noTimeout.ExpiresAt, err)
	}

	secretReq := model.Request{
		Kind: "question",
		Questions: []model.Question{{
			ID:     "otp",
			Text:   "Enter MFA code",
			Secret: true,
		}},
	}
	if _, ok, err := prepareQuestionDeadline(ctx, a.Store.ReadDB(), &secretReq); err != nil || ok || secretReq.ExpiresAt != "" {
		t.Fatalf("required empty secret question must not get deadline, got ok=%v expires=%q err=%v", ok, secretReq.ExpiresAt, err)
	}
}

func TestGuardrailIntentionalWaitExempt(t *testing.T) {
	t0 := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	g := newRunGuardrail(true, testGuardrailCfg(), t0)

	// Intentional wait (>=5s) interleaved with identical browser_look calls must not trip.
	cur := t0
	for i := 0; i < 10; i++ {
		lookID := fmt.Sprintf("look-%d", i)
		_ = g.observeItem(model.Item{ID: lookID, Kind: "tool", Title: "mcp__lever__browser_look", Status: "running"}, `{"session":"s1"}`, false, cur)
		if tripped := g.observeItem(model.Item{ID: lookID, Kind: "tool", Title: "mcp__lever__browser_look", Status: "completed", Text: "building..."}, "", false, cur.Add(200*time.Millisecond)); tripped != nil {
			t.Fatalf("false positive on browser_look iteration %d: %+v", i, tripped)
		}
		waitID := fmt.Sprintf("wait-%d", i)
		_ = g.observeItem(model.Item{ID: waitID, Kind: "tool", Title: "mcp__lever__browser_act", Status: "running"}, `{"action":"wait","ms":10000}`, false, cur.Add(300*time.Millisecond))
		if tripped := g.observeItem(model.Item{ID: waitID, Kind: "tool", Title: "mcp__lever__browser_act", Status: "completed", Text: "waited"}, "", false, cur.Add(10*time.Second)); tripped != nil {
			t.Fatalf("false positive on browser wait iteration %d: %+v", i, tripped)
		}
		cur = cur.Add(11 * time.Second)
	}

	// Shell sleep >=5s also resets history.
	gSleep := newRunGuardrail(true, testGuardrailCfg(), t0)
	cur = t0
	for i := 0; i < 8; i++ {
		cmdID := fmt.Sprintf("poll-%d", i)
		_ = gSleep.observeItem(model.Item{ID: cmdID, Kind: "tool", Title: "Bash", ToolAction: model.ToolActionCommand, Status: "running"}, `{"command":"curl -s status"}`, false, cur)
		if tripped := gSleep.observeItem(model.Item{ID: cmdID, Kind: "tool", Title: "Bash", ToolAction: model.ToolActionCommand, Status: "completed", Text: "running"}, "", false, cur.Add(200*time.Millisecond)); tripped != nil {
			t.Fatalf("false positive with sleep poll %d: %+v", i, tripped)
		}
		sleepID := fmt.Sprintf("sleep-%d", i)
		_ = gSleep.observeItem(model.Item{ID: sleepID, Kind: "tool", Title: "Bash", ToolAction: model.ToolActionCommand, Status: "running"}, `{"command":"sleep 8"}`, false, cur.Add(300*time.Millisecond))
		if tripped := gSleep.observeItem(model.Item{ID: sleepID, Kind: "tool", Title: "Bash", ToolAction: model.ToolActionCommand, Status: "completed", Text: ""}, "", false, cur.Add(8300*time.Millisecond)); tripped != nil {
			t.Fatalf("false positive on sleep %d: %+v", i, tripped)
		}
		cur = cur.Add(9 * time.Second)
	}

	// Fast (<5s) spin loop using wait must still trip.
	gFast := newRunGuardrail(true, testGuardrailCfg(), t0)
	cur = t0
	var tripped *model.RunGuardrail
	for i := 0; i < guardrailLoopRepeatMin+2 && tripped == nil; i++ {
		id := fmt.Sprintf("fast-%d", i)
		_ = gFast.observeItem(model.Item{ID: id, Kind: "tool", Title: "mcp__lever__browser_act", Status: "running"}, `{"action":"wait","ms":200}`, false, cur)
		tripped = gFast.observeItem(model.Item{ID: id, Kind: "tool", Title: "mcp__lever__browser_act", Status: "completed", Text: "ok"}, "", false, cur.Add(200*time.Millisecond))
		cur = cur.Add(500 * time.Millisecond)
	}
	if tripped == nil || tripped.Kind != "loop" {
		t.Fatalf("expected fast <5s wait spin loop to trip, got %+v", tripped)
	}
}

func TestKeepAwakeAutoHoldGraceAndDisable(t *testing.T) {
	t.Setenv("LEVER_DISABLE_KEEP_AWAKE", "")
	a, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	var held atomic.Int32
	var acquires atomic.Int32
	a.keepAwakeGrace = 120 * time.Millisecond
	a.preventIdleSleep = func(context.Context) (func(), error) {
		held.Add(1)
		acquires.Add(1)
		var once atomic.Bool
		return func() {
			if once.CompareAndSwap(false, true) {
				held.Add(-1)
			}
		}, nil
	}
	a.StartAutomations()

	// Active preRunHook -> should acquire keep-awake.
	a.mu.Lock()
	a.preRunActive = map[string]bool{"watch-1:": true}
	a.mu.Unlock()
	a.wakeKeepAwake()
	waitUntil(t, 2*time.Second, func() bool { return held.Load() == 1 }, "keep-awake hold during active pre-run hook")

	// Clearing preRunHook -> stays held briefly during grace, then releases.
	a.mu.Lock()
	delete(a.preRunActive, "watch-1:")
	a.mu.Unlock()
	a.wakeKeepAwake()
	time.Sleep(40 * time.Millisecond)
	if held.Load() != 1 {
		t.Fatalf("keep-awake released before grace window elapsed")
	}
	waitUntil(t, 2*time.Second, func() bool { return held.Load() == 0 }, "keep-awake release after grace")

	// Creating an active sessionBound watch holds keep-awake across idle gaps after the turn ends.
	e, _ := seedWatchExecution(t, a, "ka", "tok-ka", "", false)
	watch, err := a.CreateSessionWatchCLI(t.Context(), "Bearer tok-ka", WatchCreateInput{
		Name:            "Deploy watch",
		Prompt:          "Check status",
		IntervalMinutes: 5,
	})
	if err != nil {
		t.Fatalf("CreateSessionWatchCLI: %v", err)
	}
	a.mu.Lock()
	delete(a.active, e.run.ID)
	a.mu.Unlock()
	a.wakeKeepAwake()
	waitUntil(t, 2*time.Second, func() bool { return held.Load() == 1 }, "keep-awake hold during session watch")
	time.Sleep(200 * time.Millisecond)
	if held.Load() != 1 {
		t.Fatalf("expected active session watch %s to keep awake after grace, held=%d", watch.ID, held.Load())
	}

	// Disabling the setting releases immediately without waiting for grace.
	if _, err := a.SaveKeepAwakeSettings(t.Context(), model.KeepAwakeSettings{Enabled: false}); err != nil {
		t.Fatalf("SaveKeepAwakeSettings: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool { return held.Load() == 0 }, "immediate release when keep-awake disabled")
	if acquires.Load() < 1 {
		t.Fatalf("expected at least one acquire")
	}
}

func TestSessionWatchLifecycleOwnershipAndApproval(t *testing.T) {
	a, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx := t.Context()

	_, sessA := seedWatchExecution(t, a, "a", "tok-a", "", false)
	_, _ = seedWatchExecution(t, a, "b", "tok-b", "", false)

	created, err := a.CreateSessionWatchCLI(ctx, "Bearer tok-a", WatchCreateInput{
		Name:            "CI watch",
		Prompt:          "Check browser pipeline",
		IntervalMinutes: 3,
	})
	if err != nil {
		t.Fatalf("CreateSessionWatchCLI: %v", err)
	}
	if !created.SessionBound || created.Destination.Mode != "session" || created.Destination.SessionID != sessA.ID {
		t.Fatalf("unexpected watch binding: %+v", created.Destination)
	}
	if created.Trigger.Schedule == nil || !created.Trigger.Schedule.AfterFinish || created.Trigger.Schedule.ExpiresAt <= time.Now().Unix() {
		t.Fatalf("unexpected default schedule: %+v", created.Trigger.Schedule)
	}
	if created.EffectiveNotifyPolicy() != "actionable" {
		t.Fatalf("default notify policy = %q, want actionable", created.EffectiveNotifyPolicy())
	}

	// Cross-session isolation: session B cannot list, update, or archive session A's watch.
	listB, err := a.ListSessionWatchesCLI(ctx, "Bearer tok-b")
	if err != nil || len(listB) != 0 {
		t.Fatalf("session B should not see session A watch: len=%d err=%v", len(listB), err)
	}
	newName := "Hijack"
	_, err = a.UpdateSessionWatchCLI(ctx, "Bearer tok-b", created.ID, WatchUpdateInput{Name: &newName})
	var appErr *Error
	if !errors.As(err, &appErr) || appErr.Status != http.StatusNotFound {
		t.Fatalf("cross-session update err = %v, want 404", err)
	}
	err = a.ArchiveSessionWatchCLI(ctx, "Bearer tok-b", created.ID)
	if !errors.As(err, &appErr) || appErr.Status != http.StatusNotFound {
		t.Fatalf("cross-session archive err = %v, want 404", err)
	}

	// Adding PreRunCommand triggers an interactive no-timeout approval card; deny blocks creation.
	answerNextApproval := func(allow bool) {
		t.Helper()
		var req model.Request
		waitUntil(t, 2*time.Second, func() bool {
			list, err := store.List[model.Request](ctx, a.Store.ReadDB(), "SELECT data FROM requests WHERE status='pending'")
			if err == nil && len(list) == 1 {
				req = list[0]
				return true
			}
			return false
		}, "pending preRunHook approval request")
		if req.Kind != "approval" || !req.NoTimeout {
			t.Fatalf("expected no-timeout approval card, got kind=%q noTimeout=%v", req.Kind, req.NoTimeout)
		}
		if err := a.Answer(ctx, req.ID, model.Answer{Allow: allow}); err != nil {
			t.Fatalf("Answer(%v): %v", allow, err)
		}
	}

	denyDone := make(chan error, 1)
	go func() {
		_, err := a.CreateSessionWatchCLI(ctx, "Bearer tok-a", WatchCreateInput{
			Name:          "Denied hook",
			Prompt:        "Check",
			PreRunCommand: "echo changed",
		})
		denyDone <- err
	}()
	answerNextApproval(false)
	if err := <-denyDone; !errors.As(err, &appErr) || appErr.Status != http.StatusForbidden {
		t.Fatalf("denied preRunHook err = %v, want 403", err)
	}

	// Allowing approval saves the watch with PreRunHook.
	allowDone := make(chan model.Automation, 1)
	allowErr := make(chan error, 1)
	go func() {
		w, err := a.CreateSessionWatchCLI(ctx, "Bearer tok-a", WatchCreateInput{
			Name:          "Approved hook",
			Prompt:        "Check",
			PreRunCommand: "echo changed",
		})
		allowDone <- w
		allowErr <- err
	}()
	answerNextApproval(true)
	if err := <-allowErr; err != nil {
		t.Fatalf("approved preRunHook failed: %v", err)
	}
	hooked := <-allowDone
	if hooked.PreRunHook == nil || hooked.PreRunHook.Command != "echo changed" {
		t.Fatalf("expected saved preRunHook, got %+v", hooked.PreRunHook)
	}

	if err := a.ArchiveSessionWatchCLI(ctx, "Bearer tok-a", created.ID); err != nil {
		t.Fatalf("ArchiveSessionWatchCLI: %v", err)
	}
	listA, err := a.ListSessionWatchesCLI(ctx, "Bearer tok-a")
	if err != nil || len(listA) != 1 || listA[0].ID != hooked.ID {
		t.Fatalf("unexpected remaining watches for session A: %+v err=%v", listA, err)
	}
}

func TestPreRunHookOutcomesAndAfterFinishExpiry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX sh exit codes")
	}
	a, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx := t.Context()

	_, sess := seedWatchExecution(t, a, "hook", "tok-hook", "", false)
	future := time.Now().Unix() + 3600

	// 1. exit 2 -> zero-token skipped outcome with done=1, next_at rescheduled, no error notice.
	skipPlan, err := a.SaveAutomation(ctx, "", model.AutomationInput{
		Name:         "Skip watch",
		Prompt:       "Inspect status",
		SessionBound: true,
		Destination:  model.AutomationDestination{Mode: "session", SessionID: sess.ID},
		Trigger: model.AutomationTrigger{
			Kind:     "schedule",
			Schedule: &model.AutomationSchedule{IntervalMinutes: 5, AfterFinish: true, ExpiresAt: future},
		},
		PreRunHook: &model.AutomationPreRunHook{Command: "exit 2", TimeoutSeconds: 10},
	})
	if err != nil {
		t.Fatalf("SaveAutomation skipPlan: %v", err)
	}
	a.mu.Lock()
	a.preRunActive = map[string]bool{skipPlan.ID + ":": true}
	a.mu.Unlock()
	a.executeAutomationPreRunHook(automationFire{id: ID(), plan: skipPlan, trigger: "schedule", advance: true}, "", skipPlan.ID+":")

	var status, reason string
	var done int
	if err := a.Store.ReadDB().QueryRowContext(ctx, "SELECT status,error,done FROM automation_runs WHERE automation_id=? ORDER BY rowid DESC LIMIT 1", skipPlan.ID).Scan(&status, &reason, &done); err != nil {
		t.Fatalf("read skipped automation_run: %v", err)
	}
	if status != "skipped" || done != 1 {
		t.Fatalf("exit 2 recorded status=%q done=%d reason=%q, want skipped done=1", status, done, reason)
	}
	reloadedSkip, err := getAutomation(ctx, a.Store.ReadDB(), skipPlan.ID)
	if err != nil || reloadedSkip.NextAt <= time.Now().Unix() {
		t.Fatalf("expected rescheduled nextAt after skip, got %+v err=%v", reloadedSkip.NextAt, err)
	}

	// 2. exit 1 -> fail-closed failed outcome + error script-notification.
	failPlan, err := a.SaveAutomation(ctx, "", model.AutomationInput{
		Name:         "Fail watch",
		Prompt:       "Inspect status",
		SessionBound: true,
		Destination:  model.AutomationDestination{Mode: "session", SessionID: sess.ID},
		Trigger: model.AutomationTrigger{
			Kind:     "schedule",
			Schedule: &model.AutomationSchedule{IntervalMinutes: 5, AfterFinish: true, ExpiresAt: future},
		},
		PreRunHook: &model.AutomationPreRunHook{Command: "echo 'auth expired' >&2; exit 1", TimeoutSeconds: 10},
	})
	if err != nil {
		t.Fatalf("SaveAutomation failPlan: %v", err)
	}
	a.mu.Lock()
	a.preRunActive[failPlan.ID+":"] = true
	a.mu.Unlock()
	a.executeAutomationPreRunHook(automationFire{id: ID(), plan: failPlan, trigger: "schedule", advance: true}, "", failPlan.ID+":")

	if err := a.Store.ReadDB().QueryRowContext(ctx, "SELECT status,error,done FROM automation_runs WHERE automation_id=? ORDER BY rowid DESC LIMIT 1", failPlan.ID).Scan(&status, &reason, &done); err != nil {
		t.Fatalf("read failed automation_run: %v", err)
	}
	if status != "failed" || !strings.Contains(reason, "auth expired") {
		t.Fatalf("exit 1 recorded status=%q reason=%q, want failed containing auth expired", status, reason)
	}
	events, err := store.List[model.Event](ctx, a.Store.ReadDB(), "SELECT data FROM events WHERE json_extract(data,'$.type')='script-notification'")
	if err != nil || len(events) != 1 || events[0].ScriptNotification == nil || events[0].ScriptNotification.Severity != "error" || events[0].SessionID != sess.ID {
		t.Fatalf("expected single error script-notification for session %s, got %+v err=%v", sess.ID, events, err)
	}

	// 3. exit 0 captures stdout.
	code, stdout, _, timedOut, runErr := runPreRunHookCommand(ctx, model.AutomationPreRunHook{Command: "printf 'stage=canary-approval'", TimeoutSeconds: 10}, "", []byte(`{}`))
	if runErr != nil || timedOut || code != 0 || stdout != "stage=canary-approval" {
		t.Fatalf("exit 0 hook = (%d, %q, timedOut=%v, err=%v)", code, stdout, timedOut, runErr)
	}

	// 4. recoverAfterFinishAutomations restores next_at when NULL on active watch, and onAutomationRunFinishedLocked pauses expired watches.
	if err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE automations SET next_at=NULL WHERE id=?", skipPlan.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.recoverAfterFinishAutomations(ctx, time.Now()); err != nil {
		t.Fatalf("recoverAfterFinishAutomations: %v", err)
	}
	recovered, err := getAutomation(ctx, a.Store.ReadDB(), skipPlan.ID)
	if err != nil || recovered.NextAt <= time.Now().Unix() {
		t.Fatalf("expected recovered nextAt, got %d err=%v", recovered.NextAt, err)
	}

	// Mark watch expired and finish a run -> should auto-pause.
	expiredData := skipPlan.AutomationInput
	expiredData.Trigger.Schedule.ExpiresAt = time.Now().Unix() - 10
	if err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE automations SET data=?,next_at=NULL WHERE id=?", store.JSON(expiredData), skipPlan.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.onAutomationRunFinishedLocked(model.Run{ID: "finished-1", AutomationID: skipPlan.ID, Status: "completed"})
	a.mu.Unlock()
	paused, err := getAutomation(ctx, a.Store.ReadDB(), skipPlan.ID)
	if err != nil || paused.Enabled || paused.NextAt != 0 {
		t.Fatalf("expected expired watch auto-paused, got enabled=%v nextAt=%d err=%v", paused.Enabled, paused.NextAt, err)
	}
}

func TestRunNotifyAndSilenceSemantics(t *testing.T) {
	a, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx := t.Context()

	execNotify, sess := seedWatchExecution(t, a, "notify", "tok-notify", "auto-1", true)

	// Calling notify promotes actionable run (Quiet: true -> false) and emits scoped notification.
	res1, err := a.RunNotifyCLI(ctx, "Bearer tok-notify", RunNotifyInput{
		Title: "Approval needed",
		Body:  "Canary gate waiting",
		Key:   "release-42:canary",
		Error: true,
	})
	if err != nil || !res1.Notified || !res1.Promoted || res1.Deduplicated {
		t.Fatalf("first RunNotifyCLI = (%+v, %v)", res1, err)
	}
	execNotify.mu.Lock()
	stillQuiet := execNotify.run.Quiet
	execNotify.mu.Unlock()
	if stillQuiet {
		t.Fatal("expected RunNotifyCLI to clear run.Quiet")
	}

	// Duplicate key within 24h in same session is deduplicated.
	res2, err := a.RunNotifyCLI(ctx, "Bearer tok-notify", RunNotifyInput{
		Title: "Approval needed",
		Body:  "Canary gate waiting",
		Key:   "release-42:canary",
	})
	if err != nil || res2.Notified || !res2.Deduplicated {
		t.Fatalf("duplicate RunNotifyCLI = (%+v, %v)", res2, err)
	}

	// Cannot silence after notify was already called.
	var appErr *Error
	if _, err := a.RunSilenceCLI(ctx, "Bearer tok-notify"); !errors.As(err, &appErr) || appErr.Status != http.StatusConflict {
		t.Fatalf("RunSilenceCLI after notify err = %v, want 409", err)
	}

	events, err := store.List[model.Event](ctx, a.Store.ReadDB(), "SELECT data FROM events WHERE json_extract(data,'$.type')='script-notification'")
	if err != nil || len(events) != 1 || events[0].ChatID != sess.ChatID || events[0].SessionID != sess.ID || events[0].RunID != execNotify.run.ID {
		t.Fatalf("unexpected notification events: %+v err=%v", events, err)
	}

	// On a non-quiet run, RunSilenceCLI requests silence cleanly before completion.
	execSilence, _ := seedWatchExecution(t, a, "silence", "tok-silence", "auto-2", false)
	sRes, err := a.RunSilenceCLI(ctx, "Bearer tok-silence")
	if err != nil || !sRes.Silenced {
		t.Fatalf("RunSilenceCLI = (%+v, %v)", sRes, err)
	}
	execSilence.mu.Lock()
	if execSilence.run.Quiet || !execSilence.silenceRequested {
		execSilence.mu.Unlock()
		t.Fatalf("expected deferred silenceRequested without mutating Quiet prematurely")
	}
	execSilence.mu.Unlock()
}

func TestBrowserTextChangedGateLifecycle(t *testing.T) {
	a, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx := t.Context()

	_, sess := seedWatchExecution(t, a, "bw", "tok-bw", "", false)

	// Shared browser disabled by default -> immediate actionable 400 error.
	if _, err := a.CreateSessionWatchCLI(ctx, "Bearer tok-bw", WatchCreateInput{
		Name:         "Disabled browser watch",
		Prompt:       "Check pipeline",
		BrowserWatch: true,
	}); err == nil {
		t.Fatal("expected error when shared host browser is disabled")
	}

	// Stub host-side ReadText for deterministic state-machine verification.
	var current browseruse.ReadTextResult
	var readErr error
	var lastOpts browseruse.ReadTextOptions
	a.readBrowserText = func(_ context.Context, opts browseruse.ReadTextOptions) (browseruse.ReadTextResult, error) {
		lastOpts = opts
		return current, readErr
	}

	// Validation: reject combining --check and --browser-watch, invalid regex, and unsafe URL.
	if _, err := a.CreateSessionWatchCLI(ctx, "Bearer tok-bw", WatchCreateInput{
		Name:          "Conflict",
		Prompt:        "Check",
		PreRunCommand: "exit 2",
		BrowserWatch:  true,
	}); err == nil {
		t.Fatal("expected error when combining command and browser_text_changed")
	}
	if _, err := a.CreateSessionWatchCLI(ctx, "Bearer tok-bw", WatchCreateInput{
		Name:                 "Bad regex",
		Prompt:               "Check",
		BrowserIgnorePattern: "[unclosed",
	}); err == nil {
		t.Fatal("expected error for invalid RE2 ignore pattern")
	}
	if _, err := a.CreateSessionWatchCLI(ctx, "Bearer tok-bw", WatchCreateInput{
		Name:       "Bad URL",
		Prompt:     "Check",
		BrowserURL: "file:///etc/passwd",
	}); err == nil {
		t.Fatal("expected error for file:// browser watch URL")
	}

	// Open tab ready -> create succeeds WITHOUT an approval card and seeds baseline automatically.
	current = browseruse.ReadTextResult{
		TabID:           "tab-ci",
		URL:             "https://ci.example.com/run/42",
		Title:           "Release #42",
		Owner:           browseruse.OwnerAgent,
		SelectorMatched: true,
		Text:            "Stage 1: Build passed\nStage 2: Canary deploying (12s)\n",
	}
	watch, err := a.CreateSessionWatchCLI(ctx, "Bearer tok-bw", WatchCreateInput{
		Name:                 "CI DOM watch",
		Prompt:               "Report pipeline change",
		IntervalMinutes:      3,
		BrowserSelector:      ".stage",
		BrowserIgnorePattern: `\(\d+s\)`,
		BrowserReload:        true,
		BrowserWaitMs:        500,
	})
	if err != nil {
		t.Fatalf("CreateSessionWatchCLI browser watch: %v", err)
	}
	if watch.PreRunHook == nil || watch.PreRunHook.Kind != "browser_text_changed" || !watch.PreRunHook.Reload || watch.PreRunHook.WaitMs != 500 {
		t.Fatalf("unexpected saved hook: %+v", watch.PreRunHook)
	}
	if !lastOpts.NoLaunch || lastOpts.Reload {
		t.Fatalf("baseline seed must use NoLaunch=true and Reload=false, got %+v", lastOpts)
	}
	seeded := a.loadWatchBrowserState(ctx, watch.ID)
	if seeded == nil || seeded.ContentHash == "" {
		t.Fatal("expected initial baseline hash seeded on create")
	}

	// Tick 1: only ticking timer changed -> ignored by regex -> zero-token skipped (done=1).
	current.Text = "Stage 1: Build passed\nStage 2: Canary deploying (47s)\n"
	a.mu.Lock()
	a.preRunActive = map[string]bool{watch.ID + ":": true}
	a.mu.Unlock()
	a.executeAutomationPreRunHook(automationFire{id: ID(), plan: watch, trigger: "schedule", advance: true}, "", watch.ID+":")
	if lastOpts.NoLaunch || !lastOpts.Reload || lastOpts.SessionID != sess.ID {
		t.Fatalf("scheduled probe opts = %+v", lastOpts)
	}
	var status, reason string
	var done int
	if err := a.Store.ReadDB().QueryRowContext(ctx, "SELECT status,error,done FROM automation_runs WHERE automation_id=? ORDER BY rowid DESC LIMIT 1", watch.ID).Scan(&status, &reason, &done); err != nil {
		t.Fatalf("read skipped browser run: %v", err)
	}
	if status != "skipped" || done != 1 {
		t.Fatalf("unchanged tick = (%q, done=%d, %q), want skipped done=1", status, done, reason)
	}

	// Tick 2: human currently controls the tab -> skip cleanly without overwriting baseline.
	current.HumanControlled = true
	current.Text = "Human is typing"
	outcome := a.runPreRunBrowserCheck(ctx, watch, *watch.PreRunHook)
	if !outcome.skip || !strings.Contains(outcome.skipReason, "human control") {
		t.Fatalf("human-controlled tick = %+v, want skip with human control reason", outcome)
	}
	if after := a.loadWatchBrowserState(ctx, watch.ID); after == nil || after.ContentHash != seeded.ContentHash {
		t.Fatalf("human-controlled skip must preserve baseline hash")
	}

	// Tick 3: real status transition -> wakes with compact diff lines.
	current.HumanControlled = false
	current.Text = "Stage 1: Build passed\nStage 2: Waiting for approval (58s)\n"
	outcome = a.runPreRunBrowserCheck(ctx, watch, *watch.PreRunHook)
	if !outcome.wake || outcome.nextState == nil {
		t.Fatalf("expected wake on status change, got %+v", outcome)
	}
	if !strings.Contains(outcome.output, "status=changed") ||
		!strings.Contains(outcome.output, "- Stage 2: Canary deploying") ||
		!strings.Contains(outcome.output, "+ Stage 2: Waiting for approval") {
		t.Fatalf("unexpected diff output:\n%s", outcome.output)
	}

	// If dispatching the wake fails (e.g. session removed/refused), baseline hash must NOT advance.
	broken := watch
	broken.Destination.SessionID = "missing-session"
	if err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE automations SET data=? WHERE id=?", store.JSON(broken.AutomationInput), watch.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.preRunActive[watch.ID+":"] = true
	a.mu.Unlock()
	a.executeAutomationPreRunHook(automationFire{id: ID(), plan: broken, trigger: "schedule", advance: true}, "", watch.ID+":")
	if afterFail := a.loadWatchBrowserState(ctx, watch.ID); afterFail == nil || afterFail.ContentHash != seeded.ContentHash {
		t.Fatalf("failed wake must not commit new baseline hash: got=%+v want=%s", afterFail, seeded.ContentHash)
	}

	// Restore valid destination and re-enable to test SSO redirect detection + update/archive cleanup.
	if err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE automations SET state='active',data=? WHERE id=?", store.JSON(watch.AutomationInput), watch.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	current = browseruse.ReadTextResult{
		TabID:           "tab-ci",
		URL:             "https://sso.example.com/login",
		Title:           "Sign in",
		Owner:           browseruse.OwnerAgent,
		SelectorMatched: false,
		Text:            "",
	}
	ssoOutcome := a.runPreRunBrowserCheck(ctx, watch, *watch.PreRunHook)
	if !ssoOutcome.wake || !strings.Contains(ssoOutcome.output, "previousUrl: https://ci.example.com/run/42") || !strings.Contains(ssoOutcome.output, "matched=false") {
		t.Fatalf("expected wake with redirect & missing selector hint, got %+v", ssoOutcome)
	}

	// Partial update merges onto existing browser_text_changed hook; ClearPreRun removes state row.
	newIgnore := `\d{2}:\d{2}`
	updated, err := a.UpdateSessionWatchCLI(ctx, "Bearer tok-bw", watch.ID, WatchUpdateInput{
		BrowserIgnorePattern: &newIgnore,
	})
	if err != nil {
		t.Fatalf("UpdateSessionWatchCLI merge: %v", err)
	}
	if updated.PreRunHook == nil || updated.PreRunHook.Selector != ".stage" || updated.PreRunHook.IgnorePattern != newIgnore {
		t.Fatalf("expected merged selector and updated ignorePattern, got %+v", updated.PreRunHook)
	}
	cleared, err := a.UpdateSessionWatchCLI(ctx, "Bearer tok-bw", watch.ID, WatchUpdateInput{ClearPreRun: true})
	if err != nil || cleared.PreRunHook != nil {
		t.Fatalf("ClearPreRun failed: hook=%+v err=%v", cleared.PreRunHook, err)
	}
	if st := a.loadWatchBrowserState(ctx, watch.ID); st != nil {
		t.Fatalf("expected hook state deleted on ClearPreRun, got %+v", st)
	}

	// Archive also cleans up persisted state.
	reEnabled := true
	current = browseruse.ReadTextResult{
		TabID: "tab-ci", URL: "https://ci.example.com/run/42", Title: "Release #42", SelectorMatched: true, Text: "ok",
	}
	if _, err := a.UpdateSessionWatchCLI(ctx, "Bearer tok-bw", watch.ID, WatchUpdateInput{BrowserWatch: &reEnabled}); err != nil {
		t.Fatalf("re-enable browser watch: %v", err)
	}
	if st := a.loadWatchBrowserState(ctx, watch.ID); st == nil {
		t.Fatal("expected re-seeded baseline state")
	}
	if err := a.ArchiveSessionWatchCLI(ctx, "Bearer tok-bw", watch.ID); err != nil {
		t.Fatalf("ArchiveSessionWatchCLI: %v", err)
	}
	if st := a.loadWatchBrowserState(ctx, watch.ID); st != nil {
		t.Fatalf("expected hook state deleted on archive, got %+v", st)
	}
}
