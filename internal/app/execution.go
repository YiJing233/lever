package app

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"

	"lever/internal/model"
	"lever/internal/provider"
	"lever/internal/store"
	"lever/internal/workspace"
)

type execution struct {
	app               *App
	ctx               context.Context
	cancel            context.CancelFunc
	runtimeCtx        context.Context
	interrupt         context.CancelCauseFunc
	mu                sync.Mutex
	run                model.Run
	session            model.Session
	profile            model.Profile
	profileUpdatedAt   string
	delegationPolicy   model.DelegationPolicy
	delegationMaxDepth int
	delegationWaitMode model.DelegationWaitMode
	provider           model.Provider
	recovery          *provider.Recovery
	hosted            bool
	pendingPermission *hostPermission
	skills            provider.SkillPlan
	requests          map[string]chan model.Answer
	setPermission     func(context.Context, string) error
	permissionChange  chan struct{}
	token             string
	contextToken      string
	done              chan struct{}
	steers            chan struct{}
	dirty             bool
	delegationMu      sync.Mutex
	historyMu         sync.Mutex
	historyBytes      int
}

func (e *execution) providerInput(run model.Run) provider.Input {
	input := provider.Input{
		Provider: e.provider, Session: e.session, Profile: e.profile, ProfileUpdatedAt: e.profileUpdatedAt,
		Skills: e.skills, RunID: run.ID, Text: runPrompt(run),
		Assets: filepath.Join(e.app.Store.Dir, "sessions", e.session.ID), Selection: run.Selection,
		References: run.References, Steers: e.steers, Recovery: e.recovery, ChannelPrompt: run.ChannelPrompt,
	}
	if run.Task != nil && run.Selection.Permission != "read_only" {
		input.TaskPrompt = "This turn is assigned a Lever task. Call complete_current_task if available when you have delivered the original assigned task. Leave it open for progress updates, unrelated follow-ups, outstanding input or work, or a review requested by the user."
	}
	for _, file := range run.Attachments {
		input.Attachments = append(input.Attachments, provider.Attachment{Attachment: file, Path: e.app.AttachmentPath(file)})
	}
	return input
}

func (e *execution) Bind(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.session.NativeID != "" && e.session.NativeID != id {
		return errors.New("runtime attempted to replace a bound session")
	}
	e.session.NativeID = id
	return e.app.Store.Write(e.ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE sessions SET data=json_set(data,'$.nativeId',?) WHERE id=?", id, e.session.ID)
		return err
	})
}

func (a *App) nameConversation(run model.Run, session model.Session, config model.Provider) {
	needed, err := a.Store.NeedsConversationTitle(a.ctx, run)
	if err == nil && needed {
		if prompt := store.TitlePrompt(run); prompt != "" {
			var title string
			title, err = provider.GenerateConversationTitle(a.ctx, config, session, prompt)
			if err == nil && title != "" {
				err = a.Store.SaveConversationTitle(a.ctx, run, title)
			}
		}
	}
	if err != nil && a.ctx.Err() == nil {
		slog.Debug("conversation title unavailable", "session", session.ID, "provider", config.ID, "error", err)
	}
}

func (e *execution) BindTurn(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	run := e.run
	// Codex reports one aggregate patch per native turn. Once a goal moves
	// into another turn, the execution's before/after snapshot covers both.
	multipleTurns := run.NativeTurnID != nil && *run.NativeTurnID != "" && *run.NativeTurnID != id
	if multipleTurns {
		run.TurnDiff = nil
	}
	run.NativeTurnID = &id
	run.CanPause = id != "" && (!run.Quiet || run.AutomationID != "" || run.LocalDelegation) && e.providerInput(run).CanPauseTurn()
	if id != "" && run.Status == "starting" {
		run.Status = "running"
	}
	if err := e.app.Store.Write(e.ctx, func(tx *sql.Tx) error {
		if multipleTurns {
			if _, err := tx.Exec("DELETE FROM run_turn_diffs WHERE run_id=?", run.ID); err != nil {
				return err
			}
		}
		return store.SaveRun(tx, run)
	}); err != nil {
		return err
	}
	e.run.NativeTurnID, e.run.Status, e.run.TurnDiff = run.NativeTurnID, run.Status, run.TurnDiff
	e.run.CanPause = run.CanPause
	e.dirty = false
	return nil
}

func (e *execution) stop(ctx context.Context, pause bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.run.Status == "cancelling" {
		return nil
	}
	if e.recovery != nil && !e.recovery.ResumeFailed && e.run.Status == "starting" {
		return conflict("Checking whether the previous execution has stopped")
	}
	if pause && !e.run.CanPause {
		return conflict("This reply cannot be paused")
	}
	run := e.run
	run.Status = "cancelling"
	run.PauseRequested = pause
	if err := e.app.Store.Write(ctx, func(tx *sql.Tx) error {
		if pause {
			if err := requireLocalTurn(ctx, tx, run.ID, "Channel messages cannot be paused in Lever"); err != nil {
				return err
			}
		}
		if e.hosted {
			if _, err := tx.Exec("UPDATE runtime_hosts SET stop=1 WHERE run_id=?", run.ID); err != nil {
				return err
			}
		}
		if !pause {
			if err := pauseQueue(tx, run.SessionID); err != nil {
				return err
			}
		}
		return store.SaveRun(tx, run)
	}); err != nil {
		return err
	}
	e.run.Status, e.run.PauseRequested = run.Status, pause
	if !e.hosted {
		if pause {
			e.interrupt(provider.ErrPauseRequested)
		} else {
			e.cancel()
		}
	}
	return nil
}

func (e *execution) Item(item model.Item) error {
	if err := e.ctx.Err(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.run.Items {
		if e.run.Items[i].ID == item.ID {
			e.run.Items[i] = item
			e.dirty = true
			return nil
		}
	}
	e.run.Items = append(e.run.Items, item)
	e.dirty = true
	return nil
}

func (e *execution) UpdateRuntime(update func(*model.SessionRuntime)) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	var state model.SessionRuntime
	if e.session.Runtime != nil {
		state = *e.session.Runtime
	}
	update(&state)
	if reflect.DeepEqual(e.session.Runtime, &state) || (e.session.Runtime == nil && state == (model.SessionRuntime{})) {
		return nil
	}
	// A native pause acknowledgement may arrive after Stop cancels the turn.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(e.ctx), 2*time.Second)
	defer cancel()
	err := e.app.Store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE sessions SET data=json_set(data,'$.runtime',json(?)) WHERE id=?", store.JSON(state), e.session.ID); err != nil {
			return err
		}
		return store.Event(tx, model.Event{Type: "session-runtime", ChatID: e.run.ChatID, SessionID: e.session.ID})
	})
	if err == nil {
		e.session.Runtime = &state
	}
	return err
}

func (e *execution) Usage(windows []model.UsageWindow) error {
	e.app.recordProviderUsage(e.provider, windows)
	return nil
}

func (e *execution) Title(title string) error {
	e.mu.Lock()
	run, providerConfig := e.run, e.provider
	e.mu.Unlock()
	ctx, cancel := context.WithTimeout(e.app.ctx, 2*time.Second)
	defer cancel()
	if current, err := store.Get[model.Provider](ctx, e.app.Store.DB, "SELECT data FROM providers WHERE id=?", providerConfig.ID); err == nil {
		providerConfig = current
	}
	if !providerConfig.UsesNativeTitles() {
		return nil
	}
	if err := e.app.Store.SaveSessionTitle(ctx, run, title); err != nil && e.app.ctx.Err() == nil {
		slog.Debug("conversation title unavailable", "session", run.SessionID, "provider", providerConfig.ID, "error", err)
	}
	return nil
}

// Persist the payload and its lightweight chat summary together. Codex may
// publish the same aggregate more than once, including at turn completion.
func (e *execution) TurnDiff(patch string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	run := e.run
	if run.TurnDiff == nil {
		return nil
	}
	err := e.app.Store.Write(e.ctx, func(tx *sql.Tx) error {
		row, err := tx.Exec(`INSERT INTO run_turn_diffs(run_id,patch) VALUES(?,?)
			ON CONFLICT(run_id) DO UPDATE SET patch=excluded.patch WHERE patch<>excluded.patch`, run.ID, patch)
		if err != nil {
			return err
		}
		if changed, err := row.RowsAffected(); err != nil || changed == 0 {
			return err
		}
		result, parseErr := workspace.CodexTurnDiff(patch, "")
		summary := &model.TurnPatch{Root: run.TurnDiff.Root, Reported: true, Files: result.Files}
		if parseErr != nil {
			summary.Error = parseErr.Error()
		}
		run.TurnDiff = summary
		return store.SaveRun(tx, run)
	})
	if err == nil {
		e.run.TurnDiff = run.TurnDiff
	}
	return err
}

func (e *execution) flush() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.flushLocked(nil)
}

func (e *execution) flushLocked(ack func(*sql.Tx) error) error {
	if !e.dirty && ack == nil {
		return nil
	}
	snapshot := e.run
	err := e.app.Store.Write(context.Background(), func(tx *sql.Tx) error {
		if e.dirty {
			if err := store.SaveRunSnapshot(tx, &snapshot); err != nil {
				return err
			}
		}
		if ack != nil {
			return ack(tx)
		}
		return nil
	})
	if err == nil {
		e.run.Items = snapshot.Items
		e.dirty = false
	}
	return err
}

func appendTimelineQuestionItem(items []model.Item, r model.Request) []model.Item {
	if r.Kind != "question" || len(r.Questions) == 0 || r.DelegationAgentID != "" {
		return items
	}
	for _, item := range items {
		if item.Kind == "question" && item.ID == r.ID {
			return items
		}
	}
	return append(slices.Clone(items), model.Item{
		ID:     r.ID,
		Kind:   "question",
		Status: "completed",
	})
}

func (e *execution) Ask(ctx context.Context, r model.Request) (model.Answer, error) {
	r.ID = ID()
	r.RunID = e.run.ID
	r.ChatID = e.run.ChatID
	r.SessionID = e.run.SessionID
	r.Status = "pending"
	if r.Questions == nil {
		r.Questions = []model.Question{}
	}
	ch := make(chan model.Answer, 1)
	e.mu.Lock()
	if err := e.ctx.Err(); err != nil {
		e.mu.Unlock()
		return model.Answer{}, err
	}
	if e.run.AllowApprovals && r.Kind == "approval" && r.AllowOnce != nil {
		r.Status, r.Answer = "answered", r.AllowOnce
		err := e.app.Store.Write(ctx, func(tx *sql.Tx) error { return store.SaveRequest(tx, r) })
		e.mu.Unlock()
		return *r.Answer, err
	}
	e.requests[r.ID] = ch
	next := e.run
	next.Status = "waiting_user"
	next.Items = appendTimelineQuestionItem(e.run.Items, r)
	var deadline time.Time
	var hasDeadline bool
	err := e.app.Store.Write(ctx, func(tx *sql.Tx) error {
		var err error
		deadline, hasDeadline, err = prepareQuestionDeadline(ctx, tx, &r)
		if err != nil {
			return err
		}
		if err := store.SaveRequest(tx, r); err != nil {
			return err
		}
		return store.SaveRunSnapshot(tx, &next)
	})
	if err != nil {
		delete(e.requests, r.ID)
	} else {
		e.run.Status = next.Status
		e.run.Items = next.Items
		e.dirty = false
	}
	e.mu.Unlock()
	if err != nil {
		return model.Answer{}, err
	}
	if hasDeadline {
		e.app.scheduleQuestionTimeout(r.ID, deadline)
	}
	defer func() {
		e.mu.Lock()
		delete(e.requests, r.ID)
		if len(e.requests) == 0 && e.ctx.Err() == nil && e.run.Status == "waiting_user" {
			e.run.Status = "running"
			e.dirty = true
			e.wakeSteer()
		}
		e.mu.Unlock()
		e.app.cancelQuestionTimeout(r.ID)
	}()
	select {
	case answer := <-ch:
		return answer, nil
	case <-ctx.Done():
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.ctx.Err() == nil && e.requests[r.ID] != nil {
			r.Status = "expired"
			err = e.app.Store.Write(e.ctx, func(tx *sql.Tx) error { return store.SaveRequest(tx, r) })
			if err != nil {
				return model.Answer{}, err
			}
		}
		return model.Answer{}, ctx.Err()
	case <-e.ctx.Done():
		return model.Answer{}, e.ctx.Err()
	}
}

// Cold ACP discovery can launch a process. Resolve it outside the admission
// lock, before a prompt is sent, and persist the native selection atomically.
func (e *execution) resolvePendingPermission() error {
	e.mu.Lock()
	selection := e.run.Selection
	e.mu.Unlock()
	if selection.PendingPermission == (model.PendingPermission{}) {
		return nil
	}
	catalog, _, err := e.app.runtimeCatalog(e.ctx, e.provider.ID, workspace.CWD(e.session.Scope), false)
	if err != nil {
		return err
	}
	if catalog == nil {
		return invalid("The selected runtime is unavailable")
	}
	if err := applyPendingPermission(&selection, e.provider, catalog); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	err = e.app.Store.Write(e.ctx, func(tx *sql.Tx) error {
		data := store.JSON(selection)
		if _, err := tx.Exec("UPDATE runs SET data=json_set(data,'$.selection',json(?)) WHERE id=?", data, e.run.ID); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE sessions SET data=json_set(data,'$.selection',json(?)) WHERE id=?", data, e.session.ID)
		return err
	})
	if err == nil {
		e.run.Selection, e.session.Selection = selection, selection
	}
	return err
}

func (e *execution) execute() error {
	if err := e.resolvePendingPermission(); err != nil {
		return err
	}
	assets := filepath.Join(e.app.Store.Dir, "sessions", e.session.ID)
	plan, cleanup, err := e.app.prepareSkillPlan(e.ctx, e.session.Scope, e.profile, e.provider, assets)
	defer func() {
		if !e.hosted {
			cleanup()
		}
	}()
	task := e.run.Task
	if task != nil && task.Record == "" {
		task = e.app.followupTask(e.ctx, task.ID)
	}
	e.mu.Lock()
	if cancelErr := e.ctx.Err(); cancelErr != nil {
		e.mu.Unlock()
		return cancelErr
	}
	e.skills, e.run.Task = plan, task
	if e.provider.Type == "codex" && e.run.TurnDiff == nil && e.run.NativeTurnID == nil {
		e.run.TurnDiff = &model.TurnPatch{
			Root:  model.Root{ID: e.session.PrimaryRootID, Path: workspace.CWD(e.session.Scope)},
			Files: []model.DiffFile{},
		}
	}
	if err == nil && e.recovery == nil {
		err = validateSkillReferences(e.run.References, plan.Disabled)
	}
	if err != nil && e.recovery != nil && !e.recovery.ResumeFailed {
		err = errors.Join(provider.ErrUnconfirmed, err)
	}
	if (e.recovery == nil || e.recovery.ResumeFailed) && !e.app.independentProviders {
		e.run.Status = "running"
	}
	e.dirty = true
	e.mu.Unlock()
	if flushErr := e.flush(); flushErr != nil {
		err = flushErr
	}
	stopFlush := make(chan struct{})
	flushDone := make(chan struct{})
	go func() {
		defer close(flushDone)
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopFlush:
				return
			case <-ticker.C:
				if err := e.flush(); err != nil {
					if e.app.independentProviders {
						slog.Warn("persist running execution", "run", e.run.ID, "error", err)
						continue
					}
					e.cancel()
					return
				}
			}
		}
	}()
	if err == nil {
		if e.recovery == nil {
			e.captureChanges(false)
		}
		e.mu.Lock()
		run := e.run
		input := e.providerInput(run)
		e.mu.Unlock()
		if len(input.Attachments) > 0 {
			err = stageSessionAttachments(assets, input.Attachments)
		}
		if err == nil && run.Handoff && e.recovery == nil {
			input.HistoryContext, err = e.handoff(assets)
			input.History = filepath.Join(assets, "history-"+run.ID+".jsonl")
		}
		input.MCPURL = e.app.URL + "/mcp"
		input.MCPToken = e.token
		input.ContextToken = e.contextToken
		input.DelegationEnabled = e.canDelegate()
		input.DelegationAllowWait = e.allowsDelegationWait()
		input.RequireMCP = slices.ContainsFunc(run.References, model.Reference.RequiresMCP)
		if err == nil && (!run.Quiet || run.LocalDelegation) && e.canDelegate() {
			if cmdName, _ := provider.Command(run.Input, len(run.Attachments) != 0, len(run.References) != 0); cmdName == "" {
				input.DelegationContext = e.app.sessionDelegationSnapshot(e.ctx, e.session.ID, input.DelegationAllowWait)
			}
		}
		if err == nil && input.Provider.Type == "antigravity" {
			err = e.app.prepareAntigravitySkillReferences(e.ctx, &input)
		}
		if err == nil {
			if e.app.independentProviders {
				err = e.startHost(input)
			} else {
				err = provider.Run(e.runtimeCtx, input, e)
			}
		}
	}
	e.mu.Lock()
	e.setPermission = nil
	permissionChange := e.permissionChange
	e.mu.Unlock()
	if permissionChange != nil {
		<-permissionChange
	}
	close(stopFlush)
	<-flushDone
	if e.hosted && e.app.ctx.Err() != nil {
		return errHostDetached
	}
	if !e.hosted {
		e.captureChanges(true)
	}
	return err
}

// The caller holds App.mu so the final status and release of the session have
// the same boundary for operations that admit new executions.
func (e *execution) finish(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	pauseRequested := e.run.PauseRequested
	e.run.CanPause, e.run.PauseRequested = false, false
	e.run.ResumeAfterShutdown = false
	switch {
	case e.recovery != nil && !e.recovery.ResumeFailed && e.run.Status == "starting" && e.ctx.Err() != nil:
		e.run.Status = "unknown"
		e.run.ResumeAfterShutdown = e.app.closed && e.recovery.Continue
	case errors.Is(err, provider.ErrPaused):
		e.run.Status, e.run.FinishedAt = "paused", ""
		err = nil
	case pauseRequested && errors.Is(err, provider.ErrUnconfirmed):
		e.run.Status = "unknown"
	case e.ctx.Err() != nil || errors.Is(err, context.Canceled):
		e.run.ResumeAfterShutdown = e.app.closed && e.ctx.Err() != nil && e.provider.Type == "codex" && e.run.Status == "running"
		e.run.Status = "interrupted"
	case errors.Is(err, provider.ErrUnconfirmed):
		e.run.Status = "unknown"
	case err != nil:
		e.run.Status = "failed"
	default:
		e.run.Status = "completed"
	}
	if err != nil {
		e.run.Error = err.Error()
	}
	if e.run.Status != "paused" && e.run.FinishedAt == "" {
		e.run.FinishedAt = now()
	}
	e.run.PermissionMutable, e.run.CanSteer, e.run.SteerPending = false, false, false
	for i := range e.run.Items {
		if e.run.Items[i].Status == "running" {
			if e.run.Items[i].Kind == "subagent" {
				e.run.Items[i].Status = "unknown"
			} else {
				e.run.Items[i].Status = e.run.Status
			}
		}
	}
	// The provider has closed its owned process tree before any terminal state is
	// committed, so accepting another turn cannot overlap a stopping runtime.
	ctx := context.Background()
	var completeNote bool
	if saveErr := e.app.Store.Write(ctx, func(tx *sql.Tx) error {
		if e.hosted {
			if _, err := tx.Exec("DELETE FROM runtime_hosts WHERE run_id=?", e.run.ID); err != nil {
				return err
			}
		}
		released, err := releaseDeferredSteers(ctx, tx, e.run.ID)
		if err != nil {
			return err
		}
		pending, err := store.List[model.Run](ctx, tx, "SELECT data FROM runs WHERE status='steering' AND json_extract(data,'$.steerRunId')=?", e.run.ID)
		if err != nil {
			return err
		}
		for _, message := range pending {
			message.Status, message.FinishedAt = "steered", now()
			message.Error = "Delivery was not confirmed before the execution stopped; this input will not be replayed."
			if err := store.SaveRun(tx, message); err != nil {
				return err
			}
			for i := range e.run.Items {
				if e.run.Items[i].ID == message.ID {
					e.run.Items[i].Status = "unknown"
				}
			}
		}
		if e.run.Status != "completed" && e.run.Status != "paused" {
			if _, err := tx.Exec("UPDATE sessions SET data=json_set(data,'$.queuePaused',json('true')) WHERE id=?", e.run.SessionID); err != nil {
				return err
			}
		}
		requests, err := store.List[model.Request](context.Background(), tx, "SELECT data FROM requests WHERE run_id=? AND status='pending'", e.run.ID)
		if err != nil {
			return err
		}
		for _, r := range requests {
			r.Status = "expired"
			if err = store.SaveRequest(tx, r); err != nil {
				return err
			}
		}
		if err := store.SaveRun(tx, e.run); err != nil {
			return err
		}
		task := e.run.Task
		delivered := e.run.TaskCompletionRequested && e.run.Status == "completed" && len(requests) == 0 && len(pending) == 0 && !released
		if !delivered || task == nil || e.run.Selection.Permission == "read_only" {
			return nil
		}
		var ownsAssignment bool
		if err := tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM task_triage WHERE task_id=? AND (closed=1 OR disposition!='')) AND
(?='automation' OR EXISTS(SELECT 1 FROM (`+taskSessions+`) WHERE task_id=? AND session_id=?))`, task.ID, task.Record, task.ID, e.run.SessionID).Scan(&ownsAssignment); err != nil {
			return err
		}
		if !ownsAssignment {
			return nil
		}
		switch task.Record {
		case model.TaskRecordAutomation:
			err = setAutomationRunDone(ctx, tx, task.ID, e.run.ID, true)
		case model.TaskRecordWorkItem:
			err = setWorkItemDone(ctx, tx, task.ID, true)
		case model.TaskRecordNote:
			err = checkTaskCompletable(ctx, tx, task.ID)
			completeNote = err == nil
		}
		var refusal *Error
		if errors.As(err, &refusal) || errors.Is(err, sql.ErrNoRows) {
			return nil // The task moved on. Keep the run's actual outcome.
		}
		return err
	}); saveErr != nil {
		slog.Error("persist runtime outcome", "run", e.run.ID, "error", saveErr)
		return
	}
	if e.hosted {
		e.cleanHostFiles()
	}
	// Notes live on disk. Only write after the successful terminal state commits,
	// while App.mu still prevents a new turn from taking over this task.
	if completeNote {
		if err := e.app.completeNoteTask(ctx, *e.run.Task); err != nil {
			slog.Warn("leave delivered note task for review", "task", e.run.Task.ID, "error", err)
		}
	}
}

// Capture only at execution boundaries, never when a message is queued. A
// failed preview does not prevent the runtime from answering the user.
func (e *execution) captureChanges(after bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	e.mu.Lock()
	changes := append([]model.RunChanges(nil), e.run.Changes...)
	e.mu.Unlock()
	if !after {
		for _, root := range e.session.Roots {
			before, err := workspace.CaptureTree(ctx, root.Path, workspace.CheckpointRef(e.run.ID, root.ID, "before"))
			if errors.Is(err, workspace.ErrNotRepository) {
				continue
			}
			change := model.RunChanges{Root: root, Before: before, Files: []model.DiffFile{}}
			if err == nil && e.session.WorkingCopyID != "" {
				change.GitDir, change.Relative = workspace.SnapshotLocation(ctx, root.Path)
			}
			if err != nil {
				change.Error = err.Error()
			}
			changes = append(changes, change)
		}
	} else {
		workspace.FinishRunChanges(ctx, e.run.ID, changes)
	}
	e.mu.Lock()
	e.run.Changes = changes
	e.dirty = true
	e.mu.Unlock()
}

// stageSessionAttachments exposes this turn's attachments inside the session's
// own assets directory so runtimes like Claude Code keep a stable --add-dir
// set across turns instead of restarting whenever attachments appear or clear.
func stageSessionAttachments(assets string, attachments []provider.Attachment) error {
	for i, file := range attachments {
		if file.ID == "" || file.Name == "" || file.Path == "" {
			continue
		}
		dir := filepath.Join(assets, "attachments", file.ID)
		dst := filepath.Join(dir, file.Name)
		if info, err := os.Stat(dst); err == nil && info.Mode().IsRegular() {
			attachments[i].Path = dst
			continue
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		if err := os.Link(file.Path, dst); err != nil && !errors.Is(err, os.ErrExist) {
			if symErr := os.Symlink(file.Path, dst); symErr != nil && !errors.Is(symErr, os.ErrExist) {
				if copyErr := copyAttachmentFile(file.Path, dst); copyErr != nil {
					return copyErr
				}
			}
		}
		attachments[i].Path = dst
	}
	return nil
}

func copyAttachmentFile(source, target string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(target), ".attach-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		if _, statErr := os.Stat(target); statErr == nil {
			return nil
		}
		return err
	}
	return nil
}

const skillBundlePluginName = "lever-session-skills"

// Each session executes serially. Refresh its native skill bundle before the
// next run; the active run and its steers keep using the same files. os.Root
// prevents symlinks inside a skill from escaping the selected bundle.
func prepareSkills(assets string, sources []string) error {
	pluginDir := filepath.Join(assets, ".claude-plugin")
	pluginManifest := []byte(`{"name":"` + skillBundlePluginName + `","version":"1.0.0"}`)
	manifestPath := filepath.Join(pluginDir, "plugin.json")
	if existing, err := os.ReadFile(manifestPath); err != nil || !bytes.Equal(existing, pluginManifest) {
		if err := os.MkdirAll(pluginDir, 0700); err != nil {
			return err
		}
		if err := os.WriteFile(manifestPath, pluginManifest, 0600); err != nil {
			return err
		}
	}
	target := filepath.Join(assets, "skills")
	if skillPackagesMatch(target, sources) {
		return nil
	}
	tmp, err := os.MkdirTemp(assets, ".skills-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := copySkillPackages(tmp, sources); err != nil {
		return err
	}
	if err = os.RemoveAll(target); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

type skillFileMeta struct {
	dir     bool
	size    int64
	exec    fs.FileMode
	modTime time.Time
}

func skillPackagesMatch(target string, sources []string) bool {
	info, err := os.Lstat(target)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	entries, err := os.ReadDir(target)
	if err != nil || len(entries) != len(sources) {
		return false
	}
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() {
			return false
		}
		seen[entry.Name()] = true
	}
	var total int64
	for _, source := range sources {
		base := filepath.Base(source)
		if !seen[base] {
			return false
		}
		if !skillPackageMatch(source, filepath.Join(target, base), &total) {
			return false
		}
	}
	return true
}

func skillPackageMatch(source, target string, total *int64) bool {
	srcRoot, err := os.OpenRoot(source)
	if err != nil {
		return false
	}
	defer srcRoot.Close()
	expected := map[string]skillFileMeta{}
	err = fs.WalkDir(srcRoot.FS(), ".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("symlink")
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			expected[path] = skillFileMeta{dir: true}
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("not regular")
		}
		*total += info.Size()
		if *total > 32<<20 {
			return errors.New("too large")
		}
		expected[path] = skillFileMeta{size: info.Size(), exec: info.Mode() & 0111, modTime: info.ModTime()}
		return nil
	})
	if err != nil {
		return false
	}
	dstRoot, err := os.OpenRoot(target)
	if err != nil {
		return false
	}
	defer dstRoot.Close()
	matched := 0
	err = fs.WalkDir(dstRoot.FS(), ".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("symlink")
		}
		want, ok := expected[path]
		if !ok {
			return errors.New("extra")
		}
		if d.IsDir() {
			if !want.dir {
				return errors.New("type mismatch")
			}
			matched++
			return nil
		}
		if want.dir {
			return errors.New("type mismatch")
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() != want.size ||
			info.Mode()&0111 != want.exec || !info.ModTime().Equal(want.modTime) {
			return errors.New("content mismatch")
		}
		matched++
		return nil
	})
	return err == nil && matched == len(expected)
}

func copySkillPackages(dir string, sources []string) error {
	var total int64
	for _, source := range sources {
		if err := copySkillPackage(source, filepath.Join(dir, filepath.Base(source)), &total); err != nil {
			return err
		}
	}
	return nil
}

func copySkillPackage(source, target string, total *int64) error {
	root, err := os.OpenRoot(source)
	if err != nil {
		return err
	}
	defer root.Close()
	return fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("skill bundles must not contain symlinks")
		}
		dest := filepath.Join(target, filepath.FromSlash(path))
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return os.MkdirAll(dest, 0700)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("skill bundles must contain regular files")
		}
		*total += info.Size()
		if *total > 32<<20 {
			return errors.New("selected skills exceed 32 MiB")
		}
		in, err := root.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600|(info.Mode()&0111))
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, in)
		closeErr := out.Close()
		if err := errors.Join(copyErr, closeErr); err != nil {
			return err
		}
		// Preserve source mtime so unchanged skills keep a stable runtime fingerprint.
		_ = os.Chtimes(dest, info.ModTime(), info.ModTime())
		return nil
	})
}
