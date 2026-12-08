package app

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"lever/internal/model"
	"lever/internal/notes"
	"lever/internal/provider"
	"lever/internal/store"
)

const maxIssueLocalNoteBytes = 16 << 10

type queuedIssueDispatch struct {
	model.TaskQueueInput
	taskDelivery
	Scope             model.Scope `json:"scope"`
	DestinationChatID string      `json:"chatId,omitempty"`
}

const issueSelectColumns = `
  i.id, i.source_kind, COALESCE(i.source_id,''), COALESCE(s.name,''), COALESCE(s.plugin_id,''), COALESCE(s.contribution_id,''),
  COALESCE(s.default_agent_id,''), COALESCE(s.intake_mode,''),
  COALESCE(i.external_id,''), i.external_ref, i.external_url, i.external_kind, i.external_state, i.in_scope,
  i.note_id, i.note_task_id, i.automation_id, i.origin_json,
  i.title, i.body, i.summary, i.local_note, i.meta_json, i.project,
  i.status, i.priority, COALESCE(i.assignee_agent_id,''), i.created_by_agent_id,
  i.due_at, i.due_date, i.local_due_override, i.remind_offsets_json,
  i.snoozed_until, i.archived, i.created_at, i.updated_at
`

const issueVisibleWhere = `
i.deleted = 0 AND (
  i.source_kind <> 'external'
  OR (s.id IS NOT NULL AND s.status <> 'removed' AND i.in_scope = 1 AND (s.sync_kind = 'both' OR s.sync_kind = i.external_kind))
  OR i.accepted = 1
  OR i.status IN ('in_progress','in_review','done')
  OR i.archived = 1
  OR i.snoozed_until > 0
  OR i.local_note <> ''
  OR i.local_due_override = 1
  OR i.priority <> ''
  OR EXISTS(SELECT 1 FROM (` + taskSessions + `) ts WHERE ts.task_id = i.id)
  OR EXISTS(SELECT 1 FROM issue_queue q WHERE q.issue_id = i.id AND q.state = 'queued')
)`

func scanIssueRow(scanner interface{ Scan(...any) error }, includeBody bool) (model.Issue, error) {
	var (
		iss            model.Issue
		sourceKind     string
		intakeMode     string
		inScope        int
		originRaw      string
		body           string
		metaRaw        string
		status         string
		priority       string
		localDue       int
		remindRaw      sql.NullString
		archived       int
	)
	if err := scanner.Scan(
		&iss.ID, &sourceKind, &iss.SourceID, &iss.SourceName, &iss.PluginID, &iss.ContributionID,
		&iss.DefaultAgentID, &intakeMode,
		&iss.ExternalID, &iss.ExternalRef, &iss.ExternalURL, &iss.ExternalKind, &iss.ExternalState, &inScope,
		&iss.NoteID, &iss.NoteTaskID, &iss.AutomationID, &originRaw,
		&iss.Title, &body, &iss.Summary, &iss.LocalNote, &metaRaw, &iss.Project,
		&status, &priority, &iss.AssigneeAgentID, &iss.CreatedByAgentID,
		&iss.DueAt, &iss.DueDate, &localDue, &remindRaw,
		&iss.SnoozedUntil, &archived, &iss.CreatedAt, &iss.UpdatedAt,
	); err != nil {
		return iss, err
	}
	iss.SourceKind = model.IssueSourceKind(sourceKind)
	iss.Status = model.IssueStatus(status)
	iss.Priority = model.WorkItemPriority(priority)
	iss.LocalDueOverride = localDue != 0
	iss.Archived = archived != 0
	iss.Done = iss.Status == model.IssueStatusDone
	if includeBody || iss.SourceKind != model.IssueSourceExternal {
		iss.Body = body
	}
	if iss.Summary == "" && body != "" {
		runes := []rune(body)
		if len(runes) > 512 {
			iss.Summary = string(runes[:512])
		} else {
			iss.Summary = body
		}
	}
	if originRaw != "" {
		var loc model.RunLocation
		if json.Unmarshal([]byte(originRaw), &loc) == nil && loc.RunID != "" {
			iss.Origin = &loc
		}
	}
	if metaRaw != "" && metaRaw != "[]" {
		_ = json.Unmarshal([]byte(metaRaw), &iss.Meta)
	}
	if remindRaw.Valid && strings.TrimSpace(remindRaw.String) != "" {
		var offsets []int
		if json.Unmarshal([]byte(remindRaw.String), &offsets) == nil {
			if offsets == nil {
				offsets = []int{}
			}
			iss.RemindOffsets = &offsets
		}
	}
	switch iss.SourceKind {
	case model.IssueSourceExternal:
		iss.Source = cmp.Or(iss.ContributionID, "external")
		if iss.Project == "" {
			iss.Project = iss.SourceName
		}
	case model.IssueSourceNote:
		iss.Source = "written"
	case model.IssueSourceAutomation:
		iss.Source = "automation"
	default:
		if iss.CreatedByAgentID != "" {
			iss.Source = "agent"
		} else {
			iss.Source = "workItem"
		}
	}
	return iss, nil
}

func (a *App) Issues(ctx context.Context) ([]model.Issue, error) {
	rows, err := a.Store.ReadDB().QueryContext(ctx, `
SELECT `+issueSelectColumns+`
FROM issues i
LEFT JOIN task_sources s ON s.id = i.source_id
WHERE `+issueVisibleWhere+`
ORDER BY i.rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Issue{}
	for rows.Next() {
		iss, err := scanIssueRow(rows, true)
		if err != nil {
			return nil, err
		}
		out = append(out, iss)
	}
	return out, rows.Err()
}

func (a *App) Issue(ctx context.Context, id string) (model.Issue, error) {
	return getIssue(ctx, a.Store.DB, id, true)
}

func getIssue(ctx context.Context, q store.Queryer, id string, includeBody bool) (model.Issue, error) {
	row := q.QueryRowContext(ctx, `
SELECT `+issueSelectColumns+`
FROM issues i
LEFT JOIN task_sources s ON s.id = i.source_id
WHERE i.id = ? AND i.deleted = 0`, id)
	return scanIssueRow(row, includeBody)
}

// migrateNoteIssuesOnce promotes only historical Note task blocks that were
// already referenced by sessions, triage, deadlines, or the task queue so
// existing active note tasks remain visible without scanning notes on load.
func (a *App) migrateNoteIssuesOnce(ctx context.Context) error {
	var done string
	err := a.Store.DB.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", store.WorksNoteIssuesMigratedKey).Scan(&done)
	if err == nil && done == "1" {
		return nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	referenced, err := store.List[string](ctx, a.Store.DB, `
SELECT json_quote(task_id) FROM (
  SELECT json_extract(data,'$.taskId') AS task_id FROM sessions WHERE json_type(data,'$.taskId')='text'
  UNION SELECT json_extract(data,'$.taskId') AS task_id FROM chats WHERE json_type(data,'$.taskId')='text'
  UNION SELECT task_id FROM task_triage
  UNION SELECT task_id FROM task_deadlines
  UNION SELECT task_id FROM task_queue
) WHERE task_id IS NOT NULL AND task_id <> ''
  AND NOT EXISTS(SELECT 1 FROM issues i WHERE i.id = task_id)`)
	if err != nil {
		return err
	}
	if len(referenced) == 0 {
		return a.Store.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO settings(key,value) VALUES(?, '1')", store.WorksNoteIssuesMigratedKey)
			return err
		})
	}
	want := make(map[string]bool, len(referenced))
	for _, id := range referenced {
		want[id] = true
	}

	a.notesMu.Lock()
	catalog, noteErr := a.readNotes(ctx)
	a.notesMu.Unlock()
	if noteErr != nil && len(catalog.summaries) == 0 {
		// Leave migration pending if notes directory is temporarily offline.
		return nil
	}

	nowISO := now()
	return a.Store.Write(ctx, func(tx *sql.Tx) error {
		for _, summary := range catalog.summaries {
			if summary.State == model.TaskNoteDeleted || summary.Conflict != "" {
				continue
			}
			for _, task := range catalog.noteTasks[summary.ID] {
				if !want[task.ID] {
					continue
				}
				status := model.IssueStatusTodo
				if task.Done {
					status = model.IssueStatusDone
				}
				var closed, accepted int
				var disposition string
				var triageSnooze int64
				_ = tx.QueryRowContext(ctx, "SELECT accepted, closed, disposition, snoozed_until FROM task_triage WHERE task_id=?", task.ID).
					Scan(&accepted, &closed, &disposition, &triageSnooze)
				var dueAt, firedDueAt, deadlineSnooze int64
				var dueDate string
				var remindRaw sql.NullString
				var firedRaw string
				err := tx.QueryRowContext(ctx, "SELECT due_at, due_date, remind_offsets_json, fired_due_at, fired_offsets_json, snoozed_until FROM task_deadlines WHERE task_id=?", task.ID).
					Scan(&dueAt, &dueDate, &remindRaw, &firedDueAt, &firedRaw, &deadlineSnooze)
				if errors.Is(err, sql.ErrNoRows) {
					firedRaw = "[]"
				}
				deleted := 0
				if disposition == "deleted" {
					deleted = 1
				}
				snoozed := max(triageSnooze, deadlineSnooze)
				project := cmp.Or(task.Repository, summary.Project)
				var assignee sql.NullString
				if task.AgentID != "" {
					var exists string
					if tx.QueryRowContext(ctx, "SELECT id FROM agents WHERE id=?", task.AgentID).Scan(&exists) == nil {
						assignee = sql.NullString{String: exists, Valid: true}
					}
				}
				if _, err := tx.ExecContext(ctx, `
INSERT INTO issues(
  id, source_kind, note_id, note_task_id, title, project, status, assignee_agent_id,
  due_at, due_date, local_due_override, remind_offsets_json, fired_due_at, fired_offsets_json,
  snoozed_until, archived, deleted, created_at, updated_at
) VALUES(?, 'note', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO NOTHING`,
					task.ID, summary.ID, task.ID, clipIssueTitle(task.Title), project, status, assignee,
					dueAt, dueDate, boolInt(dueAt > 0), remindRaw, firedDueAt, cmp.Or(firedRaw, "[]"),
					snoozed, closed, deleted, nowISO, nowISO,
				); err != nil {
					return err
				}
			}
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO issue_queue(
  id, issue_id, agent_id, input_hash, position, dispatch_mode, dispatch_json, state, error, started_at, run_id
)
SELECT
  q.id, q.task_id, q.agent_id, q.input_hash, q.position, '', q.data, q.state, q.error, q.started_at,
  (SELECT r.id FROM runs r WHERE r.id=q.run_id)
FROM task_queue q
WHERE EXISTS(SELECT 1 FROM issues i WHERE i.id=q.task_id)
  AND EXISTS(SELECT 1 FROM agents ag WHERE ag.id=q.agent_id)
ON CONFLICT(id) DO NOTHING`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO settings(key,value) VALUES(?, '1')", store.WorksNoteIssuesMigratedKey)
		return err
	})
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func clipIssueTitle(s string) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if s == "" {
		return "Untitled"
	}
	r := []rune(s)
	if len(r) > 80 {
		return string(r[:80])
	}
	return s
}

func summaryOf(body string) string {
	r := []rune(strings.TrimSpace(body))
	if len(r) > 512 {
		return string(r[:512])
	}
	return string(r)
}

func ensureNoteIssueTx(ctx context.Context, tx *sql.Tx, note model.TaskNote, taskID string) (model.Issue, error) {
	existing, err := getIssue(ctx, tx, taskID, true)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return model.Issue{}, err
	}
	blocks, _, err := notes.ParseContent(note.Content)
	if err != nil {
		return model.Issue{}, err
	}
	var matched *notes.Task
	for _, item := range notes.Tasks(blocks) {
		if item.ID == taskID {
			t := item
			matched = &t
			break
		}
	}
	if matched == nil || len(notes.TaskBlocks(blocks, taskID)) == 0 {
		return model.Issue{}, conflict("The task must be present in the note")
	}
	title := clipIssueTitle(matched.Title)
	body := strings.TrimSpace(notes.Text(blocks, taskID))
	status := model.IssueStatusTodo
	if matched.Done {
		status = model.IssueStatusDone
	}
	var assignee sql.NullString
	if matched.AgentID != "" {
		var validAgent string
		if tx.QueryRowContext(ctx, "SELECT id FROM agents WHERE id=? AND coalesce(json_extract(data,'$.archived'),0)=0", matched.AgentID).Scan(&validAgent) == nil {
			assignee = sql.NullString{String: validAgent, Valid: true}
		}
	}
	project := note.Project
	if matched.Repository != "" {
		project = matched.Repository
	}
	ts := now()
	if _, err := tx.ExecContext(ctx, `
INSERT INTO issues(
  id, source_kind, note_id, note_task_id, title, body, summary, project, status, assignee_agent_id, created_at, updated_at
) VALUES(?, 'note', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
  deleted = 0,
  note_id = excluded.note_id,
  note_task_id = excluded.note_task_id,
  title = excluded.title,
  updated_at = excluded.updated_at`,
		taskID, note.ID, taskID, title, body, summaryOf(body), project, status, assignee, ts, ts,
	); err != nil {
		return model.Issue{}, err
	}
	if err := store.Event(tx, model.Event{Type: "issues"}); err != nil {
		return model.Issue{}, err
	}
	return getIssue(ctx, tx, taskID, true)
}

func (a *App) CreateIssue(ctx context.Context, input model.IssueCreate) (model.Issue, error) {
	input.Title = strings.TrimSpace(input.Title)
	input.Body = strings.TrimSpace(input.Body)
	input.LocalNote = strings.TrimSpace(input.LocalNote)
	input.Project = strings.TrimSpace(input.Project)
	input.AssigneeAgentID = strings.TrimSpace(input.AssigneeAgentID)
	input.OriginRunID = strings.TrimSpace(input.OriginRunID)
	input.NoteID = strings.TrimSpace(input.NoteID)
	input.NoteTaskID = strings.TrimSpace(input.NoteTaskID)

	sourceKind := input.SourceKind
	if sourceKind == "" {
		if input.NoteID != "" && input.NoteTaskID != "" {
			sourceKind = model.IssueSourceNote
		} else {
			sourceKind = model.IssueSourceManual
		}
	}
	if sourceKind != model.IssueSourceManual && sourceKind != model.IssueSourceNote {
		return model.Issue{}, invalid("Only manual or note issues can be created directly")
	}

	if sourceKind == model.IssueSourceNote {
		if !taskIDPattern.MatchString(input.NoteID) || !taskIDPattern.MatchString(input.NoteTaskID) {
			return model.Issue{}, invalid("Choose a valid note task")
		}
		note, err := a.TaskNote(ctx, input.NoteID)
		if err != nil {
			return model.Issue{}, err
		}
		if note.State != model.TaskNoteActive {
			return model.Issue{}, conflict("Restore this note before promoting its task")
		}
		var out model.Issue
		err = a.Store.Write(ctx, func(tx *sql.Tx) error {
			if input.AssigneeAgentID != "" {
				if err := checkWorkItemAgent(ctx, tx, input.AssigneeAgentID); err != nil {
					return err
				}
			}
			var err error
			out, err = ensureNoteIssueTx(ctx, tx, note, input.NoteTaskID)
			if err != nil {
				return err
			}
			if input.AssigneeAgentID != "" && out.AssigneeAgentID == "" {
				if _, err := tx.ExecContext(ctx, "UPDATE issues SET assignee_agent_id=?, updated_at=? WHERE id=?", input.AssigneeAgentID, now(), out.ID); err != nil {
					return err
				}
				out.AssigneeAgentID = input.AssigneeAgentID
			}
			return nil
		})
		return out, err
	}

	if err := validateWorkItemTitle(input.Title); err != nil {
		return model.Issue{}, err
	}
	if err := validateWorkItemBody(input.Body); err != nil {
		return model.Issue{}, err
	}
	if len(input.LocalNote) > maxIssueLocalNoteBytes || strings.ContainsRune(input.LocalNote, 0) {
		return model.Issue{}, invalid("Keep the local note within 16 KiB")
	}
	if input.Project != "" && !validTaskLabel(input.Project) {
		return model.Issue{}, invalid("Enter a project name up to 100 characters")
	}
	if err := validateWorkItemPriority(input.Priority); err != nil {
		return model.Issue{}, err
	}
	status := input.Status
	if status == "" {
		status = model.IssueStatusTodo
	}
	if status != model.IssueStatusTriage && status != model.IssueStatusTodo {
		return model.Issue{}, invalid("New issues must start in Triage or To-do")
	}
	var dueAt int64
	var dueDate string
	var remindRaw any
	if input.Deadline != nil {
		var remindOffsets *[]int
		var err error
		dueAt, dueDate, remindOffsets, err = normalizeDeadlineInput(*input.Deadline, time.Local)
		if err != nil {
			return model.Issue{}, err
		}
		if remindOffsets != nil {
			remindRaw = store.JSON(*remindOffsets)
		}
	}

	var out model.Issue
	err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		if input.ID != "" {
			if !taskIDPattern.MatchString(input.ID) {
				return invalid("Use a UUID for the issue")
			}
			existing, err := getIssue(ctx, tx, input.ID, true)
			if err == nil {
				out = existing
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if input.AssigneeAgentID != "" {
			if err := checkWorkItemAgent(ctx, tx, input.AssigneeAgentID); err != nil {
				return err
			}
		}
		var origin *model.RunLocation
		scope := "user"
		var dedupeKey any
		digest := hash(input)
		if input.OriginRunID != "" {
			loc, err := resolveOriginRunLocation(ctx, tx, input.OriginRunID)
			if err != nil {
				return err
			}
			origin = loc
			scope = "user-run:" + loc.RunID
			dedupeKey = digest
			var existingID string
			err = tx.QueryRowContext(ctx, "SELECT id FROM issues WHERE dedupe_scope=? AND dedupe_key=? AND deleted=0", scope, digest).Scan(&existingID)
			if err == nil {
				out, err = getIssue(ctx, tx, existingID, true)
				return err
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		id := cmp.Or(input.ID, ID())
		ts := now()
		originJSON := ""
		originRunID := ""
		if origin != nil {
			originJSON = store.JSON(origin)
			originRunID = origin.RunID
		}
		var assignee any
		if input.AssigneeAgentID != "" {
			assignee = input.AssigneeAgentID
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO issues(
  id, source_kind, origin_run_id, origin_json, dedupe_scope, dedupe_key, input_hash,
  title, body, summary, local_note, project, status, priority, assignee_agent_id,
  due_at, due_date, local_due_override, remind_offsets_json, created_at, updated_at
) VALUES(?, 'manual', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, originRunID, originJSON, scope, dedupeKey, digest,
			input.Title, input.Body, summaryOf(input.Body), input.LocalNote, input.Project,
			status, input.Priority, assignee,
			dueAt, dueDate, boolInt(dueAt > 0), remindRaw, ts, ts,
		); err != nil {
			return err
		}
		if err := store.Event(tx, model.Event{Type: "issues"}); err != nil {
			return err
		}
		if err := store.Event(tx, model.Event{Type: "work-items"}); err != nil {
			return err
		}
		if dueAt > 0 {
			if err := store.Event(tx, model.Event{Type: "task-deadlines"}); err != nil {
				return err
			}
		}
		var err error
		out, err = getIssue(ctx, tx, id, true)
		return err
	})
	if err == nil && dueAt > 0 {
		a.wakeTaskReminders()
	}
	return out, err
}

func resolveOriginRunLocation(ctx context.Context, q store.Queryer, runID string) (*model.RunLocation, error) {
	var loc model.RunLocation
	var kind string
	err := q.QueryRowContext(ctx, `
SELECT r.chat_id, r.session_id, r.id, s.kind
FROM runs r JOIN sessions s ON s.id = r.session_id
WHERE r.id = ?`, runID).Scan(&loc.ChatID, &loc.SessionID, &loc.RunID, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, invalid("Origin run not found")
	}
	if err != nil {
		return nil, err
	}
	loc.Topic = kind == "topic"
	return &loc, nil
}

func (a *App) UpdateIssue(ctx context.Context, id string, patch model.IssueUpdate) (model.Issue, error) {
	var (
		out          model.Issue
		syncNoteID   string
		syncNoteTask string
		syncNoteDone bool
		wakeRemind   bool
	)
	err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		current, err := getIssue(ctx, tx, id, true)
		if err != nil {
			return err
		}
		title := current.Title
		if patch.Title != nil {
			if current.SourceKind == model.IssueSourceExternal || current.SourceKind == model.IssueSourceAutomation {
				return invalid("Synced issue titles are managed by their source")
			}
			clean := strings.TrimSpace(*patch.Title)
			if err := validateWorkItemTitle(clean); err != nil {
				return err
			}
			title = clean
		}
		body := current.Body
		if patch.Body != nil {
			if current.SourceKind == model.IssueSourceExternal || current.SourceKind == model.IssueSourceAutomation {
				return invalid("Use localNote to annotate synced issues without overwriting remote content")
			}
			clean := strings.TrimSpace(*patch.Body)
			if err := validateWorkItemBody(clean); err != nil {
				return err
			}
			body = clean
		}
		localNote := current.LocalNote
		if patch.LocalNote != nil {
			clean := strings.TrimSpace(*patch.LocalNote)
			if len(clean) > maxIssueLocalNoteBytes || strings.ContainsRune(clean, 0) {
				return invalid("Keep the local note within 16 KiB")
			}
			localNote = clean
		}
		project := current.Project
		if patch.Project != nil {
			clean := strings.TrimSpace(*patch.Project)
			if clean != "" && !validTaskLabel(clean) {
				return invalid("Enter a project name up to 100 characters")
			}
			project = clean
		}
		priority := current.Priority
		if patch.Priority != nil {
			if err := validateWorkItemPriority(*patch.Priority); err != nil {
				return err
			}
			priority = *patch.Priority
		}
		assignee := current.AssigneeAgentID
		if patch.AssigneeAgentID != nil {
			clean := strings.TrimSpace(*patch.AssigneeAgentID)
			if clean != assignee {
				if hasActive, err := taskHasUnfinishedRuns(ctx, tx, id); err != nil {
					return err
				} else if hasActive {
					return conflict("Wait for the current execution to finish before reassigning")
				}
				if queued, err := issueIsQueued(ctx, tx, id); err != nil {
					return err
				} else if queued {
					return conflict("Withdraw this issue from the Agent's queue before reassigning")
				}
				if clean != "" {
					if err := checkWorkItemAgent(ctx, tx, clean); err != nil {
						return err
					}
				}
				assignee = clean
			}
		}

		status := current.Status
		archived := current.Archived
		snoozed := current.SnoozedUntil

		if patch.Archived != nil {
			if *patch.Archived && !archived {
				if _, err := tx.ExecContext(ctx, "UPDATE issue_queue SET state='withdrawn', dispatch_json='{}' WHERE issue_id=? AND state='queued'", id); err != nil {
					return err
				}
				snoozed = 0
			}
			archived = *patch.Archived
		}
		if patch.Status != nil {
			if !patch.Status.Valid() {
				return invalid("Choose a valid issue status")
			}
			if *patch.Status == model.IssueStatusDone && status != model.IssueStatusDone {
				if err := checkTaskCompletable(ctx, tx, id); err != nil {
					return err
				}
				snoozed = 0
			}
			if *patch.Status == model.IssueStatusTodo && status != model.IssueStatusTodo {
				snoozed = 0
			}
			status = *patch.Status
		}
		if patch.Done != nil {
			if *patch.Done && status != model.IssueStatusDone {
				if err := checkTaskCompletable(ctx, tx, id); err != nil {
					return err
				}
				status = model.IssueStatusDone
				snoozed = 0
			} else if !*patch.Done && status == model.IssueStatusDone {
				status = model.IssueStatusTodo
			}
		}
		if patch.SnoozedUntil != nil {
			if *patch.SnoozedUntil > 0 {
				if status == model.IssueStatusDone || archived {
					return conflict("Completed or archived issues cannot be snoozed")
				}
				if err := validateTaskSnoozeUntil(*patch.SnoozedUntil, time.Now()); err != nil {
					return err
				}
				snoozed = *patch.SnoozedUntil
				wakeRemind = true
			} else {
				snoozed = 0
			}
		}

		dueAt := current.DueAt
		dueDate := current.DueDate
		localDue := current.LocalDueOverride
		var remindJSON any
		if current.RemindOffsets != nil {
			remindJSON = store.JSON(*current.RemindOffsets)
		}
		resetFired := false
		if patch.ClearDeadline {
			dueAt = 0
			dueDate = ""
			localDue = false
			remindJSON = nil
			resetFired = true
			wakeRemind = true
		} else if patch.Deadline != nil {
			nextDueAt, nextDueDate, nextOffsets, err := normalizeDeadlineInput(*patch.Deadline, time.Local)
			if err != nil {
				return err
			}
			if nextDueAt != dueAt || nextDueDate != dueDate {
				resetFired = true
			}
			dueAt = nextDueAt
			dueDate = nextDueDate
			localDue = true
			if nextOffsets != nil {
				remindJSON = store.JSON(*nextOffsets)
			}
			wakeRemind = true
		}

		var assigneeArg any
		if assignee != "" {
			assigneeArg = assignee
		}
		ts := now()
		query := `
UPDATE issues SET
  title=?, body=?, summary=?, local_note=?, project=?, status=?, priority=?,
  assignee_agent_id=?, due_at=?, due_date=?, local_due_override=?, remind_offsets_json=?,
  snoozed_until=?, accepted=CASE WHEN ?='todo' THEN 1 WHEN ?='triage' THEN 0 ELSE accepted END, archived=?, updated_at=?`
		args := []any{
			title, body, summaryOf(body), localNote, project, status, priority,
			assigneeArg, dueAt, dueDate, boolInt(localDue), remindJSON,
			snoozed, status, status, boolInt(archived), ts,
		}
		if resetFired {
			query += `, fired_due_at=0, fired_offsets_json='[]'`
		}
		query += ` WHERE id=?`
		args = append(args, id)
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return err
		}

		if current.SourceKind == model.IssueSourceAutomation && (status == model.IssueStatusDone) != current.Done {
			_, _ = tx.ExecContext(ctx, "UPDATE automation_runs SET done=? WHERE id=?", boolInt(status == model.IssueStatusDone), id)
			_ = store.Event(tx, model.Event{Type: "automation-runs"})
		}
		if current.SourceKind == model.IssueSourceNote && current.NoteID != "" && (status == model.IssueStatusDone) != current.Done {
			syncNoteID = current.NoteID
			syncNoteTask = cmp.Or(current.NoteTaskID, current.ID)
			syncNoteDone = status == model.IssueStatusDone
		}
		for _, ev := range []string{"issues", "work-items", "external-tasks", "task-workflow", "task-deadlines"} {
			if err := store.Event(tx, model.Event{Type: ev}); err != nil {
				return err
			}
		}
		out, err = getIssue(ctx, tx, id, true)
		return err
	})
	if err == nil && syncNoteID != "" {
		_ = a.setNoteTaskCheck(ctx, syncNoteID, syncNoteTask, nil, syncNoteDone)
	}
	if err == nil && wakeRemind {
		a.wakeTaskReminders()
	}
	return out, err
}

func (a *App) DeleteIssue(ctx context.Context, id string) error {
	return a.Store.Write(ctx, func(tx *sql.Tx) error {
		var sourceKind string
		err := tx.QueryRowContext(ctx, "SELECT source_kind FROM issues WHERE id=? AND deleted=0", id).Scan(&sourceKind)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE issue_queue SET state='withdrawn', dispatch_json='{}' WHERE issue_id=? AND state='queued'", id); err != nil {
			return err
		}
		if sourceKind == string(model.IssueSourceExternal) || sourceKind == string(model.IssueSourceAutomation) {
			if _, err := tx.ExecContext(ctx, "UPDATE issues SET deleted=1, snoozed_until=0, updated_at=? WHERE id=?", now(), id); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx, "UPDATE issues SET deleted=1, snoozed_until=0, updated_at=? WHERE id=?", now(), id); err != nil {
				return err
			}
		}
		for _, ev := range []string{"issues", "work-items", "external-tasks", "task-workflow", "task-deadlines"} {
			if err := store.Event(tx, model.Event{Type: ev}); err != nil {
				return err
			}
		}
		return nil
	})
}

func (a *App) BatchUpdateIssues(ctx context.Context, input model.IssueBatchUpdate) (model.IssueBatchResult, error) {
	if len(input.IDs) == 0 || len(input.IDs) > maxTaskWorkflowBatch {
		return model.IssueBatchResult{}, invalid("Select between 1 and 200 issues")
	}
	if input.Action == "snooze" {
		if err := validateTaskSnoozeUntil(input.SnoozedUntil, time.Now()); err != nil {
			return model.IssueBatchResult{}, err
		}
	}
	var res model.IssueBatchResult
	for _, id := range input.IDs {
		var err error
		switch input.Action {
		case "todo":
			st := model.IssueStatusTodo
			ar := false
			_, err = a.UpdateIssue(ctx, id, model.IssueUpdate{Status: &st, Archived: &ar})
		case "done":
			d := true
			_, err = a.UpdateIssue(ctx, id, model.IssueUpdate{Done: &d})
		case "reopen", "unarchive":
			ar := false
			st := model.IssueStatusTodo
			_, err = a.UpdateIssue(ctx, id, model.IssueUpdate{Archived: &ar, Status: &st})
		case "archive":
			ar := true
			_, err = a.UpdateIssue(ctx, id, model.IssueUpdate{Archived: &ar})
		case "delete":
			err = a.DeleteIssue(ctx, id)
		case "snooze":
			sn := input.SnoozedUntil
			_, err = a.UpdateIssue(ctx, id, model.IssueUpdate{SnoozedUntil: &sn})
		case "unsnooze":
			var zero int64
			_, err = a.UpdateIssue(ctx, id, model.IssueUpdate{SnoozedUntil: &zero})
		case "assign":
			ag := input.AssigneeAgentID
			_, err = a.UpdateIssue(ctx, id, model.IssueUpdate{AssigneeAgentID: &ag})
		case "priority":
			if input.Priority == nil {
				return res, invalid("Choose a priority")
			}
			_, err = a.UpdateIssue(ctx, id, model.IssueUpdate{Priority: input.Priority})
		default:
			return res, invalid("Choose a valid batch action")
		}
		if err != nil {
			res.Skipped++
		} else {
			res.Updated++
		}
	}
	return res, nil
}

func issueIsQueued(ctx context.Context, q store.Queryer, id string) (bool, error) {
	var queued bool
	err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM issue_queue WHERE issue_id=? AND state='queued')", id).Scan(&queued)
	return queued, err
}

func issueRecordKind(kind model.IssueSourceKind) model.TaskRecord {
	switch kind {
	case model.IssueSourceExternal:
		return model.TaskRecordExternal
	case model.IssueSourceNote:
		return model.TaskRecordNote
	case model.IssueSourceAutomation:
		return model.TaskRecordAutomation
	default:
		return model.TaskRecordWorkItem
	}
}

func composeIssueDispatchPrompt(baseText, localNote string, mode model.TaskDispatchMode, defaultNote, userNote string, includeDefault *bool, readOnly bool) string {
	var parts []string
	if strings.TrimSpace(baseText) != "" {
		parts = append(parts, strings.TrimSpace(baseText))
	}
	if clean := strings.TrimSpace(localNote); clean != "" {
		parts = append(parts, "补充说明：\n"+clean)
	}
	switch mode {
	case model.TaskDispatchModePlan:
		parts = append(parts, "执行偏好（先出方案）：请先只读梳理相关代码、影响面与具体改动方案，先向我汇报对齐，确认后再修改代码。")
	case model.TaskDispatchModeClarify:
		parts = append(parts, "执行偏好（先对齐需求）：请先简要复述你对需求的理解，列出不明确的边界、假设或待确认问题，与我对齐后再动手实现。")
	}
	if readOnly {
		parts = append(parts, "权限约束：本次仅做只读排查与分析，不要修改任何文件。")
	}
	if (includeDefault == nil || *includeDefault) && strings.TrimSpace(defaultNote) != "" {
		parts = append(parts, strings.TrimSpace(defaultNote))
	}
	if clean := strings.TrimSpace(userNote); clean != "" {
		parts = append(parts, clean)
	}
	return strings.Join(parts, "\n\n")
}

func resolveIssueReadOnlyCeiling(ctx context.Context, q store.Queryer, agent model.Agent, scope model.Scope) string {
	config, err := configuredProvider(ctx, q, agent.Profile.Provider)
	if err != nil {
		return "read_only"
	}
	catalog, _ := cachedCatalogForProvider(ctx, q, config, scope)
	if perm, ok := provider.PermissionForPolicy(config, catalog, model.AgentPermissionReadOnly, model.DefaultPermissionAuto); ok && perm != "" {
		if provider.DelegationPermissionMode(config, catalog, perm) == "read_only" {
			return "read_only"
		}
	}
	return "ask"
}

func (a *App) createIssueWorkingCopy(ctx context.Context, agentID, issueID, title string) (string, error) {
	a.worktreeMu.Lock()
	owner, err := a.agentWorktreeOwner(ctx, a.Store.DB, agentID)
	if err != nil {
		a.worktreeMu.Unlock()
		return "", err
	}
	repos, err := scopeRepositories(ctx, owner.scope)
	a.worktreeMu.Unlock()
	if err != nil || len(repos) == 0 {
		return "", nil
	}
	choices := make([]model.CopyChoice, 0, len(repos))
	for _, repo := range repos {
		base := repo.Head
		if base == "" && len(repo.Bases) > 0 {
			base = repo.Bases[0].Subject
		}
		if base == "" {
			base = "HEAD"
		}
		choices = append(choices, model.CopyChoice{
			Source: repo.Source,
			Base:   base,
		})
	}
	short := issueID
	if len(short) > 8 {
		short = short[:8]
	}
	cleanTitle := clipIssueTitle(title)
	if utf8.RuneCountInString(cleanTitle) > 40 {
		cleanTitle = string([]rune(cleanTitle)[:40])
	}
	name := fmt.Sprintf("%s (%s)", cleanTitle, short)
	reqID := ID()
	copyGroup, err := a.SaveWorkingCopy(ctx, agentID, "", model.CreateWorkingCopy{
		ID:      reqID,
		Name:    name,
		Choices: choices,
	})
	if err != nil {
		return "", err
	}
	return copyGroup.ID, nil
}

// DispatchIssue enqueues or immediately dispatches any unified Issue with full
// execution preferences (mode, global default note, local note, read-only, or
// isolated Git worktree).
func (a *App) DispatchIssue(ctx context.Context, id string, input model.IssueDispatchInput) error {
	if !taskIDPattern.MatchString(id) || strings.TrimSpace(input.AgentID) == "" {
		return invalid("Select an issue and an Agent")
	}
	if !input.Mode.Valid() {
		return invalid("Choose a valid dispatch mode")
	}
	iss, err := a.Issue(ctx, id)
	if err != nil {
		return err
	}
	if iss.SourceKind == model.IssueSourceAutomation {
		return invalid("Run an automation from its plan")
	}
	workingCopyID := strings.TrimSpace(input.WorkingCopyID)
	if input.CreateWorktree && workingCopyID == "" {
		if createdID, err := a.createIssueWorkingCopy(ctx, input.AgentID, id, iss.Title); err != nil {
			return err
		} else if createdID != "" {
			workingCopyID = createdID
		}
	}
	qInput := model.TaskQueueInput{
		Record: issueRecordKind(iss.SourceKind),
		TaskDispatch: model.TaskDispatch{
			TaskID:             id,
			NoteID:             iss.NoteID,
			CommandID:          cmp.Or(strings.TrimSpace(input.CommandID), ID()),
			AgentID:            strings.TrimSpace(input.AgentID),
			WorkingCopyID:      workingCopyID,
			Selection:          input.Selection,
			Title:              clipIssueTitle(iss.Title),
			Note:               strings.TrimSpace(input.Note),
			Mode:               input.Mode,
			IncludeDefaultNote: input.IncludeDefaultNote,
			ReadOnly:           input.ReadOnly,
		},
	}
	if iss.SourceKind == model.IssueSourceNote && iss.NoteID != "" {
		note, nErr := a.TaskNote(ctx, iss.NoteID)
		if nErr == nil {
			qInput.Version = note.Version
			if blocks, _, pErr := notes.ParseContent(note.Content); pErr == nil {
				qInput.Text = cmp.Or(strings.TrimSpace(notes.Text(blocks, cmp.Or(iss.NoteTaskID, iss.ID))), iss.Title)
			}
		}
	}
	return a.EnqueueTask(ctx, qInput)
}

func slicesContainsString(list []string, target string) bool {
	return slices.Contains(list, target)
}
