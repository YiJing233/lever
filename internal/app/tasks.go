package app

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"

	"lever/internal/model"
	"lever/internal/notes"
	"lever/internal/store"
)

var taskIDPattern = notes.IDPattern

// The caller holds notesMu for note-backed tasks.
func (a *App) openTaskSource(ctx context.Context, q store.Queryer, record model.TaskRecord, id, noteID string) (model.TaskNote, error) {
	return a.readBoardSource(ctx, q, record, id, noteID, true)
}

func (a *App) readBoardSource(ctx context.Context, q store.Queryer, record model.TaskRecord, id, noteID string, requireOpen bool) (model.TaskNote, error) {
	switch record {
	case model.TaskRecordExternal, model.TaskRecordWorkItem, model.TaskRecordAutomation:
		if record == model.TaskRecordAutomation && requireOpen {
			return model.TaskNote{}, invalid("Run an automation from its plan")
		}
		var status string
		err := q.QueryRowContext(ctx, "SELECT status FROM issues WHERE id=?", id).Scan(&status)
		if errors.Is(err, sql.ErrNoRows) && record == model.TaskRecordAutomation {
			var arDone bool
			err = q.QueryRowContext(ctx, "SELECT done FROM automation_runs WHERE id=? AND work_item=1 AND run_id IS NOT NULL", id).Scan(&arDone)
			if err == nil && arDone {
				status = string(model.IssueStatusDone)
			}
		}
		if errors.Is(err, sql.ErrNoRows) || (requireOpen && status == string(model.IssueStatusDone)) {
			return model.TaskNote{}, conflict("The task must be present and open")
		}
		return model.TaskNote{}, err
	case model.TaskRecordNote:
		catalog, err := a.readNotes(ctx)
		if err != nil {
			return model.TaskNote{}, err
		}
		if err := catalog.conflicts[noteID]; err != nil {
			return model.TaskNote{}, err
		}
		task := catalog.tasks[id]
		if task.NoteID == "" || task.NoteID != noteID || (requireOpen && task.Done) || task.Deleted {
			if catalog.notes[noteID].ID == "" && catalog.unavailable != nil {
				return model.TaskNote{}, catalog.unavailable
			}
			return model.TaskNote{}, conflict("The task must be present and open")
		}
		return catalog.notes[noteID], nil
	}
	return model.TaskNote{}, invalid("Choose a task")
}

// A task owns one Topic, or the main session of its original task Chat.
const taskSessions = `
SELECT s.id AS session_id,s.chat_id,json_extract(s.data,'$.agentId') AS agent_id,
  json_extract(s.data,'$.taskId') AS task_id,json_extract(s.data,'$.createdAt') AS dispatched_at,1 AS topic
FROM sessions s WHERE s.kind='topic' AND json_type(s.data,'$.taskId')='text'
UNION ALL
SELECT s.id,c.id,c.agent_id,json_extract(c.data,'$.taskId'),json_extract(c.data,'$.createdAt'),0
FROM chats c JOIN sessions s ON s.chat_id=c.id AND s.kind='main' WHERE json_type(c.data,'$.taskId')='text'`

func checkTaskUnlinked(ctx context.Context, q store.Queryer, id string) error {
	var returned bool
	_ = q.QueryRowContext(ctx, `SELECT EXISTS(
  SELECT 1 FROM issues WHERE id=? AND deleted=0 AND archived=0 AND status='todo' AND session_id IS NULL
)`, id).Scan(&returned)
	if returned {
		var active bool
		if err := q.QueryRowContext(ctx, "SELECT 1", nil).Scan(&active); err == nil {
			if running, rErr := taskHasUnfinishedRuns(ctx, q, id); rErr == nil && !running {
				return nil
			}
		}
	}
	var linked bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM (`+taskSessions+`) WHERE task_id=?)`, id).Scan(&linked); err != nil {
		return err
	}
	if linked {
		return conflict("This task already has a conversation")
	}
	return nil
}

func prepareTaskHandoff(ctx context.Context, tx *sql.Tx, id string) error {
	var returned bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
  SELECT 1 FROM issues i WHERE i.id=? AND i.deleted=0 AND i.archived=0 AND i.status='todo' AND i.session_id IS NULL
    AND EXISTS(SELECT 1 FROM (`+taskSessions+`) ts WHERE ts.task_id=i.id)
)`, id).Scan(&returned); err != nil {
		return err
	}
	if !returned {
		var linked bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM (`+taskSessions+`) WHERE task_id=?)`, id).Scan(&linked); err != nil {
			return err
		}
		if linked {
			return conflict("This task already has a conversation")
		}
		return nil
	}
	if running, err := taskHasUnfinishedRuns(ctx, tx, id); err != nil {
		return err
	} else if running {
		return conflict("Stop the previous execution or wait for it to finish before dispatching again")
	}
	if _, err := tx.ExecContext(ctx, "UPDATE sessions SET data=json_remove(data,'$.taskId') WHERE kind='topic' AND data->>'taskId'=?", id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE chats SET data=json_remove(data,'$.taskId') WHERE data->>'taskId'=?", id)
	return err
}

func checkTaskNotClosed(ctx context.Context, q store.Queryer, id string) error {
	var closed bool
	if err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM issues WHERE id=? AND archived=1 AND deleted=0)", id).Scan(&closed); err != nil {
		return err
	}
	if closed {
		return conflict("Reopen this task first")
	}
	return nil
}

func checkTaskInBoard(ctx context.Context, q store.Queryer, id string) error {
	var removed bool
	if err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM issues WHERE id=? AND deleted=1)", id).Scan(&removed); err != nil {
		return err
	}
	if removed {
		return sql.ErrNoRows
	}
	return nil
}

func checkTaskNotQueued(ctx context.Context, q store.Queryer, id string) error {
	var queued bool
	if err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM issue_queue WHERE issue_id=? AND state='queued')", id).Scan(&queued); err != nil {
		return err
	}
	if queued {
		return conflict("Withdraw this task from the Agent's queue first")
	}
	return nil
}

func markTaskAccepted(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `
UPDATE issues SET
  accepted = 1,
  status = CASE WHEN status='triage' THEN 'todo' ELSE status END,
  snoozed_until = 0,
  updated_at = ?
WHERE id = ?`, now(), id)
	return err
}

func clearTaskSnooze(ctx context.Context, tx *sql.Tx, id string) (bool, error) {
	result, err := tx.ExecContext(ctx, "UPDATE issues SET snoozed_until=0, updated_at=? WHERE id=? AND snoozed_until<>0", now(), id)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

const (
	worksChatTitle      = "Works"
	workItemsChatTitle  = "Work items"
	taskSourceChatTitle = "Task source"
)

func validateSelection(selection *model.Selection) error {
	if selection == nil {
		return nil
	}
	if len(selection.Model) > 4096 || strings.ContainsAny(selection.Model, "\x00\r\n") {
		return invalid("Invalid model")
	}
	if len(selection.Effort) > 200 || strings.ContainsAny(selection.Effort+selection.Permission, "\x00\r\n") || len(selection.Permission) > 200 {
		return invalid("Invalid runtime options")
	}
	if _, ok := model.NormalizeSpeed(selection.Speed); !ok {
		return invalid("Unsupported speed mode")
	}
	selection.SyncSpeed()
	return nil
}

func (a *App) acceptTask(ctx context.Context, tx *sql.Tx, record model.TaskRecord, input model.TaskDispatch, queued *queuedTask) (taskDelivery, error) {
	note, err := a.openTaskSource(ctx, tx, record, input.TaskID, input.NoteID)
	if err != nil {
		return taskDelivery{}, err
	}
	if record == model.TaskRecordNote && note.ID != "" {
		if _, err := ensureNoteIssueTx(ctx, tx, note, input.TaskID); err != nil {
			return taskDelivery{}, err
		}
	}
	if err := prepareTaskHandoff(ctx, tx, input.TaskID); err != nil {
		return taskDelivery{}, err
	}
	if err := checkTaskNotClosed(ctx, tx, input.TaskID); err != nil {
		return taskDelivery{}, err
	}
	if queued == nil {
		if err := checkTaskNotQueued(ctx, tx, input.TaskID); err != nil {
			return taskDelivery{}, err
		}
		if note.ID != "" && note.Version != input.Version {
			return taskDelivery{}, conflict("The task note changed before dispatch")
		}
	}
	if _, err := clearTaskSnooze(ctx, tx, input.TaskID); err != nil {
		return taskDelivery{}, err
	}
	if record == model.TaskRecordWorkItem {
		iss, err := getIssue(ctx, tx, input.TaskID, true)
		if err != nil {
			return taskDelivery{}, err
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE issues SET assignee_agent_id=?, accepted=1, status='in_progress', snoozed_until=0, updated_at=?
WHERE id=?`, input.AgentID, now(), input.TaskID); err != nil {
			return taskDelivery{}, err
		}
		if err := store.Event(tx, model.Event{Type: "issues"}); err != nil {
			return taskDelivery{}, err
		}
		if err := store.Event(tx, model.Event{Type: "work-items"}); err != nil {
			return taskDelivery{}, err
		}
		return taskDelivery{
			Task:   &model.RunTask{ID: input.TaskID, Record: record},
			origin: iss.Origin,
		}, nil
	}
	if record == model.TaskRecordExternal {
		var sourceID, sourceTitle string
		if err := tx.QueryRowContext(ctx, `
SELECT COALESCE(i.source_id,''), COALESCE(s.name,'')
FROM issues i LEFT JOIN task_sources s ON s.id=i.source_id
WHERE i.id=? AND i.source_kind='external'`, input.TaskID).Scan(&sourceID, &sourceTitle); err != nil {
			return taskDelivery{}, err
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE issues SET
  assignee_agent_id = COALESCE(assignee_agent_id, ?),
  accepted = 1,
  status = 'in_progress',
  snoozed_until = 0,
  updated_at = ?
WHERE id = ?`, input.AgentID, now(), input.TaskID); err != nil {
			return taskDelivery{}, err
		}
		if err := store.Event(tx, model.Event{Type: "issues"}); err != nil {
			return taskDelivery{}, err
		}
		return taskDelivery{
			Task:        &model.RunTask{ID: input.TaskID, Record: record},
			sourceID:    sourceID,
			sourceTitle: strings.TrimSpace(sourceTitle),
		}, nil
	}
	if note.ID == "" {
		return taskDelivery{}, nil
	}
	var delivery taskDelivery
	if queued != nil && (queued.Task != nil || note.Version != input.Version) {
		delivery = queued.taskDelivery
	} else if delivery, err = noteDispatch(note, input.TaskID); err != nil {
		return taskDelivery{}, err
	}
	delivery.noteTitle = note.Title
	if _, err := tx.ExecContext(ctx, `
UPDATE issues SET
  assignee_agent_id = COALESCE(assignee_agent_id, ?),
  status = 'in_progress',
  snoozed_until = 0,
  updated_at = ?
WHERE id = ?`, input.AgentID, now(), input.TaskID); err != nil {
		return taskDelivery{}, err
	}
	if err := store.Event(tx, model.Event{Type: "issues"}); err != nil {
		return taskDelivery{}, err
	}
	return delivery, nil
}

type taskDestination struct {
	chat         model.Chat
	operation    string
	source       string
	title        string
	noteID       string
	taskSourceID string
	taskID       string
}

func resolveTaskDestination(ctx context.Context, q store.Queryer, mode model.TaskChatMode, record model.TaskRecord, task model.TaskDispatch, delivery taskDelivery, queued *queuedTask) (taskDestination, error) {
	if record == model.TaskRecordNote {
		chat, err := explicitNoteHandoverChat(ctx, q, task, queued)
		if err != nil {
			return taskDestination{}, err
		}
		if chat.ID != "" {
			return taskDestination{chat: chat, operation: "topic"}, nil
		}
	}
	switch mode {
	case model.TaskChatModeNewChat:
		return taskDestination{
			operation: "main",
			source:    "task",
			title:     task.Title,
			taskID:    task.TaskID,
		}, nil
	case model.TaskChatModeBySource:
		switch record {
		case model.TaskRecordNote:
			chat, err := noteDedicatedChat(ctx, q, task.AgentID, task.NoteID)
			return taskDestination{
				chat:      chat,
				operation: "topic",
				source:    "note",
				title:     delivery.noteTitle,
				noteID:    task.NoteID,
			}, err
		case model.TaskRecordExternal:
			chat, err := store.Get[model.Chat](ctx, q, `SELECT data FROM chats
WHERE agent_id=? AND json_type(data,'$.taskSourceId')='text' AND json_extract(data,'$.taskSourceId')=?`, task.AgentID, delivery.sourceID)
			if errors.Is(err, sql.ErrNoRows) {
				err = nil
			}
			title := delivery.sourceTitle
			if title == "" {
				title = taskSourceChatTitle
			}
			return taskDestination{
				chat:         chat,
				operation:    "topic",
				source:       "taskSource",
				title:        title,
				taskSourceID: delivery.sourceID,
			}, err
		case model.TaskRecordWorkItem:
			chat, err := store.Get[model.Chat](ctx, q, `SELECT data FROM chats
WHERE agent_id=? AND json_extract(data,'$.source')='workItem'`, task.AgentID)
			if errors.Is(err, sql.ErrNoRows) {
				err = nil
			}
			return taskDestination{
				chat:      chat,
				operation: "topic",
				source:    "workItem",
				title:     workItemsChatTitle,
			}, err
		default:
			return taskDestination{
				operation: "main",
				source:    "task",
				title:     task.Title,
				taskID:    task.TaskID,
			}, nil
		}
	default:
		chat, err := store.Get[model.Chat](ctx, q, `SELECT data FROM chats
WHERE agent_id=? AND json_extract(data,'$.source')='works'`, task.AgentID)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return taskDestination{
			chat:      chat,
			operation: "topic",
			source:    "works",
			title:     worksChatTitle,
		}, err
	}
}

func originConversationReference(ctx context.Context, q store.Queryer, origin *model.RunLocation) (*model.Reference, error) {
	if origin == nil {
		return nil, nil
	}
	return conversationReference(ctx, q, origin.SessionID)
}

func conversationReference(ctx context.Context, q store.Queryer, sessionID string) (*model.Reference, error) {
	if !notes.IDPattern.MatchString(sessionID) {
		return nil, nil
	}
	var kind, sessionTitle, chatTitle string
	err := q.QueryRowContext(ctx, `SELECT s.kind,
COALESCE(NULLIF(json_extract(s.data,'$.title'),''), NULLIF(json_extract(s.activity,'$.title'),''), ''),
COALESCE(json_extract(c.data,'$.title'),'')
FROM sessions s JOIN chats c ON c.id=s.chat_id WHERE s.id=?`, sessionID).Scan(&kind, &sessionTitle, &chatTitle)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if kind == "topic" && strings.TrimSpace(sessionTitle) == "" {
		first, firstErr := store.Get[model.Run](ctx, q, `SELECT data FROM runs
WHERE session_id=? AND status NOT IN ('queued','steering','steered','cancelled')
ORDER BY sequence LIMIT 1`, sessionID)
		if firstErr == nil {
			sessionTitle = store.ChatTitle(first)
		} else if !errors.Is(firstErr, sql.ErrNoRows) {
			return nil, firstErr
		}
	}
	clip := func(s string) string {
		s = strings.Join(strings.Fields(s), " ")
		runes := []rune(s)
		if len(runes) > 120 {
			return string(runes[:120])
		}
		return s
	}
	ref := model.Reference{ID: sessionID}
	switch kind {
	case "topic":
		ref.Kind = "topic"
		ref.Name = clip(sessionTitle)
		if ref.Name == "" {
			ref.Name = clip(chatTitle)
		}
		if ref.Name == "" {
			ref.Name = "Origin topic"
		}
	case "main":
		ref.Kind = "chat"
		ref.Name = clip(chatTitle)
		if ref.Name == "" {
			ref.Name = "Origin chat"
		}
	default:
		return nil, nil
	}
	return &ref, nil
}

func (a *App) DispatchTask(ctx context.Context, input model.TaskDispatch) (model.Run, error) {
	input.Title = strings.TrimSpace(input.Title)
	input.Note = strings.TrimSpace(input.Note)
	if !taskIDPattern.MatchString(input.TaskID) || !taskIDPattern.MatchString(input.NoteID) ||
		input.AgentID == "" || input.Title == "" || utf8.RuneCountInString(input.Title) > 80 {
		return model.Run{}, invalid("Select a task and an Agent")
	}
	if !input.Mode.Valid() {
		return model.Run{}, invalid("Choose a valid dispatch mode")
	}
	if input.CreateWorktree && input.WorkingCopyID == "" {
		if copyID, err := a.createIssueWorkingCopy(ctx, input.AgentID, input.TaskID, input.Title); err != nil {
			return model.Run{}, err
		} else if copyID != "" {
			input.WorkingCopyID = copyID
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.notesMu.Lock()
	defer a.notesMu.Unlock()
	settings, _ := taskDispatchSettings(ctx, a.Store.DB)
	mode := cmp.Or(input.Mode, settings.DefaultMode)
	var localNote string
	_ = a.Store.DB.QueryRowContext(ctx, "SELECT local_note FROM issues WHERE id=? AND deleted=0", input.TaskID).Scan(&localNote)
	prompt := composeIssueDispatchPrompt(input.Text, localNote, mode, settings.DefaultNote, input.Note, input.IncludeDefaultNote, input.ReadOnly)
	origin := sendOrigin{task: &input, taskRecord: model.TaskRecordNote}
	if input.ReadOnly {
		if ag, aErr := store.Get[model.Agent](ctx, a.Store.DB, "SELECT data FROM agents WHERE id=?", input.AgentID); aErr == nil {
			origin.maxPermissionMode = resolveIssueReadOnlyCeiling(ctx, a.Store.DB, ag, ag.Profile.Scope)
			origin.disableWriteTools = true
		}
	}
	return a.sendLocked(ctx, model.SendInput{
		CommandID: input.CommandID, AgentID: input.AgentID, WorkingCopyID: input.WorkingCopyID,
		Selection: input.Selection, Operation: "topic", Text: prompt,
	}, origin)
}

// The caller holds App.mu. Stored tasks are handed off from their saved content.
func (a *App) dispatchStoredTask(ctx context.Context, record model.TaskRecord, id, title, text, localNote string, input model.ExternalTaskDispatch) (model.Run, error) {
	label := []rune(strings.TrimSpace(title))
	note := strings.TrimSpace(input.Note)
	settings, _ := taskDispatchSettings(ctx, a.Store.DB)
	mode := cmp.Or(input.Mode, settings.DefaultMode)
	prompt := composeIssueDispatchPrompt(text, localNote, mode, settings.DefaultNote, note, input.IncludeDefaultNote, input.ReadOnly)
	origin := sendOrigin{
		taskRecord: record,
		task: &model.TaskDispatch{
			TaskID: id, Title: string(label[:min(len(label), 80)]), AgentID: input.AgentID,
			Selection: input.Selection, Note: note, Mode: mode,
			IncludeDefaultNote: input.IncludeDefaultNote, ReadOnly: input.ReadOnly,
		},
	}
	if input.ReadOnly {
		if ag, aErr := store.Get[model.Agent](ctx, a.Store.DB, "SELECT data FROM agents WHERE id=?", input.AgentID); aErr == nil {
			origin.maxPermissionMode = resolveIssueReadOnlyCeiling(ctx, a.Store.DB, ag, ag.Profile.Scope)
			origin.disableWriteTools = true
		}
	}
	return a.sendLocked(ctx, model.SendInput{
		CommandID: input.CommandID, AgentID: input.AgentID, WorkingCopyID: input.WorkingCopyID,
		Selection: input.Selection, Operation: "topic", Text: prompt,
	}, origin)
}

func taskMessage(text, note string) string {
	if note == "" {
		return text
	}
	return text + "\n\n" + note
}

func checkTaskCompletable(ctx context.Context, tx *sql.Tx, id string) error {
	if err := checkTaskNotClosed(ctx, tx, id); err != nil {
		return err
	}
	if err := checkTaskNotQueued(ctx, tx, id); err != nil {
		return err
	}
	running, err := taskHasUnfinishedRuns(ctx, tx, id)
	if err == nil && running {
		return conflict("Wait for the task's Agent to finish before marking it complete")
	}
	return err
}

func taskHasUnfinishedRuns(ctx context.Context, q store.Queryer, id string) (bool, error) {
	var running bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(
SELECT 1 FROM (`+taskSessions+`) s JOIN runs r USING(session_id)
WHERE s.task_id=?
AND r.status IN ('starting','running','waiting_user','cancelling','unknown','paused','queued','steering'))`, id).Scan(&running)
	return running, err
}

func (a *App) TaskExecutions(ctx context.Context) ([]model.TaskExecution, error) {
	return store.List[model.TaskExecution](ctx, a.Store.ReadDB(), `WITH task_sessions AS (`+taskSessions+`) SELECT data FROM (
SELECT json_object('taskId',s.task_id, 'noteId',i.note_id,
  'record',CASE i.source_kind WHEN 'manual' THEN 'workItem' WHEN 'external' THEN 'external' WHEN 'automation' THEN 'automation' ELSE 'note' END,
  'chatId',s.chat_id, 'agentId',s.agent_id, 'sessionId',s.session_id, 'runId',COALESCE(r.id,''), 'status',COALESCE(r.status,''),
  'dispatchedAt',s.dispatched_at, 'topic',json(IIF(s.topic,'true','false')),
  'activityAt',COALESCE(NULLIF(json_extract(r.data,'$.finishedAt'),''),NULLIF(json_extract(r.data,'$.startedAt'),''),json_extract(r.data,'$.createdAt')),
  'done',json(CASE WHEN i.status='done' THEN 'true' ELSE 'false' END)) AS data,
  r.sequence AS sequence
FROM task_sessions s
JOIN issues i ON i.id=s.task_id AND i.deleted=0
LEFT JOIN runs r ON r.id=(
  SELECT id FROM runs WHERE session_id=s.session_id AND position IS NOT NULL AND status NOT IN ('steering','steered','cancelled')
    AND json_extract(data,'$.automationId') IS NULL
  ORDER BY CASE WHEN status IN ('starting','running','waiting_user','cancelling','unknown') THEN 0 ELSE 1 END,
    position DESC LIMIT 1
)
WHERE i.source_kind <> 'automation'
UNION ALL SELECT `+automationExecution+`,r.sequence`+automationRunJoin+`
WHERE r.id IS NOT NULL AND ar.work_item=1
  AND NOT EXISTS(SELECT 1 FROM issues i WHERE i.id=ar.id AND i.deleted=1)
) execution
ORDER BY sequence DESC`)
}

func (a *App) LocateTask(ctx context.Context, taskID string) (model.TaskLocation, error) {
	if err := checkTaskInBoard(ctx, a.Store.DB, taskID); err != nil {
		return model.TaskLocation{}, err
	}
	var sourceKind, noteID string
	err := a.Store.DB.QueryRowContext(ctx, "SELECT source_kind, note_id FROM issues WHERE id=? AND deleted=0", taskID).Scan(&sourceKind, &noteID)
	if err == nil && sourceKind != string(model.IssueSourceNote) {
		return model.TaskLocation{Record: issueRecordKind(model.IssueSourceKind(sourceKind))}, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		// Check unmigrated automation fire fallback.
		var autoExists bool
		if a.Store.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM automation_runs WHERE id=? AND run_id IS NOT NULL AND work_item=1)", taskID).Scan(&autoExists) == nil && autoExists {
			return model.TaskLocation{Record: model.TaskRecordAutomation}, nil
		}
	} else if err != nil {
		return model.TaskLocation{}, err
	}
	a.notesMu.Lock()
	defer a.notesMu.Unlock()
	catalog, err := a.readNotes(ctx)
	if err != nil {
		return model.TaskLocation{}, err
	}
	if task, ok := catalog.tasks[taskID]; ok && !task.Deleted {
		if err := catalog.conflicts[task.NoteID]; err != nil {
			return model.TaskLocation{}, err
		}
		return model.TaskLocation{Record: model.TaskRecordNote, NoteID: task.NoteID}, nil
	}
	return model.TaskLocation{}, sql.ErrNoRows
}
