package app

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"math"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"lever/internal/model"
	"lever/internal/notes"
	"lever/internal/store"
)

type queuedTask struct {
	model.TaskQueueInput
	taskDelivery
	Scope             model.Scope `json:"scope"`
	DestinationChatID string      `json:"chatId,omitempty"`
}

type taskDelivery struct {
	Images      []NoteAsset    `json:"images,omitempty"`
	Task        *model.RunTask `json:"completionTask,omitempty"`
	noteTitle   string
	sourceID    string
	sourceTitle string
	origin      *model.RunLocation
}

func (a *App) UpdateAgentTaskQueue(ctx context.Context, agentID string, input model.AgentTaskQueueSettings) (model.Agent, error) {
	if input.TaskConcurrency == nil && input.TaskStartIntervalMinutes == nil && input.TaskQueuePaused == nil {
		return model.Agent{}, invalid("Choose a task queue setting to update")
	}
	if input.TaskConcurrency != nil && *input.TaskConcurrency < 0 {
		return model.Agent{}, invalid("Choose a positive task concurrency and a valid start interval")
	}
	if input.TaskStartIntervalMinutes != nil && (*input.TaskStartIntervalMinutes < 0 ||
		int64(*input.TaskStartIntervalMinutes) > math.MaxInt64/int64(time.Minute)) {
		return model.Agent{}, invalid("Choose a positive task concurrency and a valid start interval")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var agent model.Agent
	err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		var err error
		agent, err = store.Get[model.Agent](ctx, tx, "SELECT data FROM agents WHERE id=?", agentID)
		if err != nil {
			return err
		}
		if agent.Archived {
			return conflict("Agent is archived")
		}
		if input.TaskConcurrency != nil {
			agent.Profile.TaskConcurrency = *input.TaskConcurrency
		}
		if input.TaskStartIntervalMinutes != nil {
			agent.Profile.TaskStartIntervalMinutes = *input.TaskStartIntervalMinutes
		}
		if input.TaskQueuePaused != nil {
			agent.Profile.TaskQueuePaused = *input.TaskQueuePaused
		}
		agent.UpdatedAt = now()
		if _, err := tx.ExecContext(ctx, "UPDATE agents SET data=? WHERE id=?", store.JSON(agent), agent.ID); err != nil {
			return err
		}
		if err := store.Event(tx, model.Event{Type: "agents"}); err != nil {
			return err
		}
		return store.Event(tx, model.Event{Type: "issues"})
	})
	if err == nil {
		a.wakeTaskQueue()
	}
	return agent, err
}

const (
	maxTaskWorkflowBatch = 200
	maxTaskSnoozeWindow  = 366 * 24 * time.Hour
)

func validateTaskSnoozeUntil(snoozedUntil int64, now time.Time) error {
	nowMs := now.UnixMilli()
	maxMs := now.Add(maxTaskSnoozeWindow).UnixMilli()
	if snoozedUntil <= nowMs || snoozedUntil > maxMs {
		return invalid("Choose a future snooze time within a year")
	}
	return nil
}

func (a *App) enqueueTaskTx(ctx context.Context, tx *sql.Tx, input model.TaskQueueInput) error {
	input.Title = strings.TrimSpace(input.Title)
	input.Note = strings.TrimSpace(input.Note)
	if !taskIDPattern.MatchString(input.TaskID) || input.AgentID == "" ||
		input.CommandID == "" || len(input.CommandID) > 100 {
		return invalid("Choose a task and an Agent")
	}
	if !input.Mode.Valid() {
		return invalid("Choose a valid dispatch mode")
	}
	digest := hash(input)
	var existing string
	err := tx.QueryRowContext(ctx, "SELECT input_hash FROM issue_queue WHERE id=?", input.CommandID).Scan(&existing)
	if err == nil {
		if existing != digest {
			return errCommandConflict
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	note, err := a.openTaskSource(ctx, tx, input.Record, input.TaskID, input.NoteID)
	if err != nil {
		return err
	}
	if input.Record == model.TaskRecordNote && note.ID != "" {
		if _, err := ensureNoteIssueTx(ctx, tx, note, input.TaskID); err != nil {
			return err
		}
	}
	if err := prepareTaskHandoff(ctx, tx, input.TaskID); err != nil {
		return err
	}
	if err := checkTaskNotClosed(ctx, tx, input.TaskID); err != nil {
		return err
	}
	if err := checkTaskNotQueued(ctx, tx, input.TaskID); err != nil {
		return err
	}
	entry := queuedTask{TaskQueueInput: input}
	if err := a.prepareQueuedTask(ctx, tx, note, &entry); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE issues SET
  accepted = 1,
  status = 'in_progress',
  assignee_agent_id = CASE WHEN source_kind='manual' OR assignee_agent_id IS NULL THEN ? ELSE assignee_agent_id END,
  snoozed_until = 0,
  updated_at = ?
WHERE id = ?`, input.AgentID, now(), input.TaskID); err != nil {
		return err
	}
	newDue, err := effectiveTaskDueAt(ctx, tx, input.TaskID)
	if err != nil {
		return err
	}
	var position int
	if newDue > 0 {
		rows, err := tx.QueryContext(ctx, `
SELECT q.id, COALESCE(i.due_at, 0) AS due_at
FROM issue_queue q
JOIN issues i ON i.id = q.issue_id
WHERE q.agent_id=? AND q.state='queued' AND q.error=''
ORDER BY q.position, q.id`, input.AgentID)
		if err != nil {
			return err
		}
		type queuedPos struct {
			id    string
			dueAt int64
		}
		var existingRows []queuedPos
		for rows.Next() {
			var qp queuedPos
			if err := rows.Scan(&qp.id, &qp.dueAt); err != nil {
				rows.Close()
				return err
			}
			existingRows = append(existingRows, qp)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		insertAt := len(existingRows)
		for i, qp := range existingRows {
			if qp.dueAt == 0 || newDue < qp.dueAt {
				insertAt = i
				break
			}
		}
		position = insertAt + 1
		for i, qp := range existingRows {
			nextPos := i + 1
			if i >= insertAt {
				nextPos = i + 2
			}
			if _, err := tx.ExecContext(ctx, "UPDATE issue_queue SET position=? WHERE id=?", nextPos, qp.id); err != nil {
				return err
			}
		}
	} else {
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(position),0)+1 FROM issue_queue WHERE agent_id=? AND state='queued'", input.AgentID).Scan(&position); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `
INSERT INTO issue_queue(id,issue_id,agent_id,input_hash,position,dispatch_mode,dispatch_json,state)
VALUES(?,?,?,?,?,?,?,'queued')`,
		input.CommandID, input.TaskID, input.AgentID, digest, position, string(entry.Mode), store.JSON(entry))
	return err
}

func (a *App) EnqueueTask(ctx context.Context, input model.TaskQueueInput) error {
	input.Title = strings.TrimSpace(input.Title)
	input.Note = strings.TrimSpace(input.Note)
	if !taskIDPattern.MatchString(input.TaskID) || input.AgentID == "" ||
		input.CommandID == "" || len(input.CommandID) > 100 {
		return invalid("Choose a task and an Agent")
	}
	if input.CreateWorktree && input.WorkingCopyID == "" {
		title := input.Title
		if title == "" {
			if iss, err := a.Issue(ctx, input.TaskID); err == nil {
				title = iss.Title
			}
		}
		if copyID, err := a.createIssueWorkingCopy(ctx, input.AgentID, input.TaskID, title); err != nil {
			return err
		} else if copyID != "" {
			input.WorkingCopyID = copyID
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return conflict("Backend is shutting down")
	}
	if input.Record == model.TaskRecordNote {
		a.notesMu.Lock()
		defer a.notesMu.Unlock()
	}
	err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		if err := a.enqueueTaskTx(ctx, tx, input); err != nil {
			return err
		}
		return store.Event(tx, model.Event{Type: "issues"})
	})
	if err == nil {
		a.wakeTaskQueue()
	}
	return err
}

func (a *App) BatchEnqueueTasks(ctx context.Context, input model.TaskQueueBatchInput) (model.TaskQueueBatchResult, error) {
	if len(input.Items) == 0 {
		return model.TaskQueueBatchResult{}, invalid("Select at least one task")
	}
	if len(input.Items) > maxTaskWorkflowBatch {
		return model.TaskQueueBatchResult{}, invalid("Batch enqueue supports up to 200 tasks at a time")
	}
	seen := make(map[string]bool, len(input.Items))
	targets := make([]model.TaskQueueInput, 0, len(input.Items))
	hasNote := false
	for _, item := range input.Items {
		if item.TaskID == "" || seen[item.TaskID] {
			continue
		}
		seen[item.TaskID] = true
		targets = append(targets, item)
		if item.Record == model.TaskRecordNote {
			hasNote = true
		}
	}
	if len(targets) == 0 {
		return model.TaskQueueBatchResult{}, invalid("Select at least one task")
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return model.TaskQueueBatchResult{}, conflict("Backend is shutting down")
	}
	if hasNote {
		a.notesMu.Lock()
		defer a.notesMu.Unlock()
	}

	result := model.TaskQueueBatchResult{
		Results: make([]model.TaskQueueBatchItemResult, 0, len(targets)),
	}
	err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		for _, item := range targets {
			if _, err := tx.ExecContext(ctx, "SAVEPOINT batch_enqueue_item"); err != nil {
				return err
			}
			itemErr := a.enqueueTaskTx(ctx, tx, item)
			if itemErr != nil {
				if _, rbErr := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT batch_enqueue_item"); rbErr != nil {
					return rbErr
				}
				if _, relErr := tx.ExecContext(ctx, "RELEASE SAVEPOINT batch_enqueue_item"); relErr != nil {
					return relErr
				}
				result.Skipped++
				result.Results = append(result.Results, model.TaskQueueBatchItemResult{
					TaskID:  item.TaskID,
					Outcome: "skipped",
					Message: itemErr.Error(),
				})
				continue
			}
			if _, relErr := tx.ExecContext(ctx, "RELEASE SAVEPOINT batch_enqueue_item"); relErr != nil {
				return relErr
			}
			result.Enqueued++
			result.Results = append(result.Results, model.TaskQueueBatchItemResult{
				TaskID:  item.TaskID,
				QueueID: item.CommandID,
				Outcome: "enqueued",
			})
		}
		if result.Enqueued > 0 {
			return store.Event(tx, model.Event{Type: "issues"})
		}
		return nil
	})
	if err == nil && result.Enqueued > 0 {
		a.wakeTaskQueue()
	}
	return result, err
}

func (a *App) prepareQueuedTask(ctx context.Context, tx *sql.Tx, note model.TaskNote, entry *queuedTask) error {
	settings, _ := taskDispatchSettings(ctx, tx)
	var localNote string
	_ = tx.QueryRowContext(ctx, "SELECT local_note FROM issues WHERE id=? AND deleted=0", entry.TaskID).Scan(&localNote)

	switch entry.Record {
	case model.TaskRecordNote:
		if note.Version != entry.Version {
			return conflict("The task note changed before dispatch")
		}
		if entry.Text == "" {
			entry.Text = strings.TrimSpace(notes.Text(note.Markdown, entry.TaskID))
		}
		if entry.Title == "" {
			if iss, err := getIssue(ctx, tx, entry.TaskID, false); err == nil {
				entry.Title = clipIssueTitle(iss.Title)
			}
		}
		if entry.Title == "" || utf8.RuneCountInString(entry.Title) > 80 {
			return invalid("Enter a task title up to 80 characters")
		}
		delivery, err := noteDispatch(note, entry.TaskID)
		if err != nil {
			return err
		}
		if len(delivery.Images) > MaxAttachments {
			return invalid("A message can have up to 8 attachments")
		}
		entry.taskDelivery = delivery
		entry.DestinationChatID, err = configuredNoteChat(ctx, tx, note.ID, entry.AgentID)
		if err != nil {
			return err
		}
	case model.TaskRecordWorkItem:
		iss, err := getIssue(ctx, tx, entry.TaskID, true)
		if err != nil {
			return err
		}
		entry.Title, entry.Text = iss.Title, taskMessage(iss.Title, iss.Body)
	case model.TaskRecordExternal:
		iss, err := getIssue(ctx, tx, entry.TaskID, true)
		if err != nil {
			return err
		}
		label := []rune(strings.TrimSpace(iss.Title))
		entry.Title = string(label[:min(80, len(label))])
		base := iss.Title
		if iss.ExternalURL != "" {
			base += "\n\n" + iss.ExternalURL
		}
		entry.Text = taskMessage(base, iss.Body)
	}
	effectiveMode := cmp.Or(entry.Mode, settings.DefaultMode)
	fullPrompt := composeIssueDispatchPrompt(entry.Text, localNote, effectiveMode, settings.DefaultNote, entry.Note, entry.IncludeDefaultNote, entry.ReadOnly)
	if err := validateMessage(entry.CommandID, fullPrompt, nil, nil, nil); err != nil {
		return err
	}
	if err := validateSelection(entry.Selection); err != nil {
		return err
	}
	agent, err := store.Get[model.Agent](ctx, tx, "SELECT data FROM agents WHERE id=?", entry.AgentID)
	if err != nil {
		return err
	}
	if agent.Archived {
		return conflict("Agent is archived")
	}
	entry.Scope = agent.Profile.Scope
	if entry.WorkingCopyID != "" {
		copy, err := a.selectGroup(ctx, tx, agent, entry.WorkingCopyID)
		if err != nil {
			return err
		}
		entry.Scope = copy.Scope
	}
	ceiling := ""
	if entry.ReadOnly {
		ceiling = resolveIssueReadOnlyCeiling(ctx, tx, agent, entry.Scope)
	}
	if entry.Selection != nil {
		resolved, _, err := resolveSelection(ctx, tx, *entry.Selection, profileRuntimeSelection(agent.Profile), agent.Profile.Permission, entry.Scope, ceiling)
		if err != nil {
			return err
		}
		entry.Selection = &resolved
	}
	return a.checkSessionScope(model.Session{Scope: entry.Scope})
}

func (a *App) ReorderTaskQueue(ctx context.Context, agentID string, ids []string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		current, err := store.List[string](ctx, tx, `SELECT json_quote(id) FROM issue_queue
WHERE agent_id=? AND state='queued' AND error=''`, agentID)
		if err != nil {
			return err
		}
		idsPresent := make(map[string]bool, len(current))
		for _, id := range current {
			idsPresent[id] = true
		}
		if len(ids) != len(current) {
			return conflict("The queue has changed. Refresh its order.")
		}
		for i, id := range ids {
			if !idsPresent[id] {
				return conflict("The queue has changed. Refresh its order.")
			}
			delete(idsPresent, id)
			if _, err := tx.ExecContext(ctx, "UPDATE issue_queue SET position=? WHERE id=?", i+1, id); err != nil {
				return err
			}
		}
		return store.Event(tx, model.Event{Type: "issues"})
	})
	if err == nil {
		a.wakeTaskQueue()
	}
	return err
}

func (a *App) wakeTaskQueue() {
	select {
	case a.taskQueueWake <- struct{}{}:
	default:
	}
}

func (a *App) runTaskQueue() {
	defer a.wg.Done()
	clock := time.NewTicker(time.Second)
	defer clock.Stop()
	for a.ctx.Err() == nil {
		if err := a.consumeTaskQueues(); err != nil && a.ctx.Err() == nil {
			slog.Error("Consume task queues", "error", err)
		}
		select {
		case <-a.ctx.Done():
		case <-a.taskQueueWake:
		case <-clock.C:
		}
	}
}

func (a *App) consumeTaskQueues() error {
	agents, err := store.List[string](a.ctx, a.Store.ReadDB(), `SELECT DISTINCT json_quote(agent_id)
FROM issue_queue WHERE state='queued' AND error=''`)
	if err != nil {
		return err
	}
	for _, id := range agents {
		for {
			advanced, err := a.consumeTask(id)
			if err != nil && a.ctx.Err() == nil {
				slog.Error("Consume Agent task queue", "agent", id, "error", err)
			}
			if !advanced || err != nil {
				break
			}
		}
	}
	return nil
}

func (a *App) consumeTask(agentID string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return false, nil
	}
	ctx := a.ctx
	agent, err := store.Get[model.Agent](ctx, a.Store.DB, "SELECT data FROM agents WHERE id=?", agentID)
	if err != nil {
		return false, err
	}
	if agent.Archived || agent.Profile.TaskQueuePaused {
		return false, nil
	}
	var active int
	var lastStart int64
	err = a.Store.DB.QueryRowContext(ctx, `
SELECT (SELECT COUNT(*) FROM runs r
  WHERE r.agent_id=? AND (r.status IN ('starting','running','waiting_user','cancelling','unknown','queued') OR coalesce(json_extract(r.data,'$.resumeAfterShutdown'),0)=1)
  AND EXISTS(SELECT 1 FROM issue_queue q WHERE q.run_id=r.id)),
  (SELECT COALESCE(MAX(started_at),0) FROM issue_queue WHERE agent_id=? AND state='started')`,
		agentID, agentID).Scan(&active, &lastStart)
	if err != nil {
		return false, err
	}
	if active >= max(1, agent.Profile.TaskConcurrency) {
		return false, nil
	}
	if interval := time.Duration(agent.Profile.TaskStartIntervalMinutes) * time.Minute; interval > 0 &&
		lastStart > 0 && time.Since(time.UnixMilli(lastStart)) < interval {
		return false, nil
	}
	entry, err := store.Get[queuedTask](ctx, a.Store.DB, `SELECT dispatch_json FROM issue_queue
WHERE agent_id=? AND state='queued' AND error='' ORDER BY position,id LIMIT 1`, agentID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if entry.Record == model.TaskRecordNote {
		a.notesMu.Lock()
		defer a.notesMu.Unlock()
	}
	settings, _ := taskDispatchSettings(ctx, a.Store.DB)
	var localNote string
	_ = a.Store.DB.QueryRowContext(ctx, "SELECT local_note FROM issues WHERE id=? AND deleted=0", entry.TaskID).Scan(&localNote)
	effectiveMode := cmp.Or(entry.Mode, settings.DefaultMode)
	prompt := composeIssueDispatchPrompt(entry.Text, localNote, effectiveMode, settings.DefaultNote, entry.Note, entry.IncludeDefaultNote, entry.ReadOnly)
	origin := sendOrigin{task: &entry.TaskDispatch, taskRecord: entry.Record, taskQueue: &entry}
	if entry.ReadOnly {
		origin.maxPermissionMode = resolveIssueReadOnlyCeiling(ctx, a.Store.DB, agent, entry.Scope)
		origin.disableWriteTools = true
	}
	_, err = a.sendLocked(ctx, model.SendInput{
		CommandID: ID(), AgentID: agentID, WorkingCopyID: entry.WorkingCopyID,
		Selection: entry.Selection, Operation: "topic", Text: prompt,
	}, origin)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, ErrTaskNotesUnavailable) {
		return false, nil
	}
	var refusal *Error
	if !errors.As(err, &refusal) && !errors.Is(err, sql.ErrNoRows) && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	return true, a.Store.Write(ctx, func(tx *sql.Tx) error {
		reason := "Task or Agent settings are no longer available"
		if refusal != nil {
			reason = refusal.Message
		}
		if _, err := tx.ExecContext(ctx, "UPDATE issue_queue SET error=? WHERE id=? AND state='queued'", reason, entry.CommandID); err != nil {
			return err
		}
		return store.Event(tx, model.Event{Type: "issues"})
	})
}
