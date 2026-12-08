package app

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"lever/internal/model"
	"lever/internal/store"
)

func issueToWorkItem(iss model.Issue) model.WorkItem {
	return model.WorkItem{
		ID:               iss.ID,
		Title:            iss.Title,
		Body:             iss.Body,
		Project:          iss.Project,
		Priority:         iss.Priority,
		CreatedByAgentID: iss.CreatedByAgentID,
		AssigneeAgentID:  iss.AssigneeAgentID,
		Origin:           iss.Origin,
		CreatedAt:        iss.CreatedAt,
		Done:             iss.Status == model.IssueStatusDone,
	}
}

func (a *App) WorkItems(ctx context.Context) ([]model.WorkItem, error) {
	rows, err := a.Store.DB.QueryContext(ctx, `
SELECT `+issueSelectColumns+`
FROM issues i
LEFT JOIN task_sources s ON s.id = i.source_id
WHERE i.source_kind = 'manual' AND i.deleted = 0
ORDER BY i.rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.WorkItem{}
	for rows.Next() {
		iss, err := scanIssueRow(rows, true)
		if err != nil {
			return nil, err
		}
		out = append(out, issueToWorkItem(iss))
	}
	return out, rows.Err()
}

func (a *App) WorkItem(ctx context.Context, id string) (model.WorkItem, error) {
	return getWorkItem(ctx, a.Store.DB, id)
}

func getWorkItem(ctx context.Context, q store.Queryer, id string) (model.WorkItem, error) {
	row := q.QueryRowContext(ctx, `
SELECT `+issueSelectColumns+`
FROM issues i
LEFT JOIN task_sources s ON s.id = i.source_id
WHERE i.source_kind = 'manual' AND i.deleted = 0 AND i.id = ?`, id)
	iss, err := scanIssueRow(row, true)
	if err != nil {
		return model.WorkItem{}, err
	}
	return issueToWorkItem(iss), nil
}

func checkWorkItemAgent(ctx context.Context, q store.Queryer, agentID string) error {
	agent, err := store.Get[model.Agent](ctx, q, "SELECT data FROM agents WHERE id=?", agentID)
	if err != nil {
		return err
	}
	if agent.Archived {
		return conflict("The Agent is archived")
	}
	return nil
}

func validateWorkItemTitle(title string) error {
	if title == "" || utf8.RuneCountInString(title) > 80 || strings.ContainsAny(title, "\r\n\x00") {
		return invalid("Enter a single-line title up to 80 characters")
	}
	return nil
}

func validateWorkItemBody(body string) error {
	if len(body) > 32<<10 || strings.ContainsRune(body, 0) {
		return invalid("Enter a description up to 32 KiB")
	}
	return nil
}

func validateWorkItemPriority(priority model.WorkItemPriority) error {
	switch priority {
	case "", model.WorkItemPriorityUrgent, model.WorkItemPriorityHigh, model.WorkItemPriorityMedium, model.WorkItemPriorityLow:
		return nil
	default:
		return invalid("Choose a valid priority")
	}
}

func (a *App) CreateWorkItem(ctx context.Context, agentID string, origin *model.RunLocation, input model.WorkItemInput) (model.WorkItem, error) {
	input.Title = strings.TrimSpace(input.Title)
	input.Body = strings.TrimSpace(input.Body)
	input.RequestKey = strings.TrimSpace(input.RequestKey)
	var item model.WorkItem
	if err := validateWorkItemTitle(input.Title); err != nil {
		return item, err
	}
	if err := validateWorkItemBody(input.Body); err != nil {
		return item, err
	}
	if len(input.RequestKey) > 100 || strings.ContainsAny(input.RequestKey, "\r\n\x00") {
		return item, invalid("Use a request key up to 100 bytes")
	}
	scope := "agent:" + agentID
	if origin != nil {
		scope = "run:" + origin.RunID
	}
	digest := hash(input)
	err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		if err := checkWorkItemAgent(ctx, tx, agentID); err != nil {
			return err
		}
		if input.RequestKey != "" {
			var id, existingHash string
			var deleted int
			err := tx.QueryRowContext(ctx, "SELECT id, input_hash, deleted FROM issues WHERE dedupe_scope=? AND dedupe_key=?", scope, input.RequestKey).Scan(&id, &existingHash, &deleted)
			switch {
			case err == nil && existingHash != digest:
				return conflict("This request key already belongs to a different work item")
			case err == nil && deleted != 0:
				return conflict("This work item was deleted from Works")
			case err == nil:
				item, err = getWorkItem(ctx, tx, id)
				return err
			case !errors.Is(err, sql.ErrNoRows):
				return err
			}
		}
		ts := now()
		item = model.WorkItem{
			ID: ID(), Title: input.Title, Body: input.Body, CreatedByAgentID: agentID,
			AssigneeAgentID: agentID, Origin: origin, CreatedAt: ts,
		}
		originRunID := ""
		originJSON := ""
		if origin != nil {
			originRunID = origin.RunID
			originJSON = store.JSON(origin)
		}
		var dedupeKey any
		if input.RequestKey != "" {
			dedupeKey = input.RequestKey
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO issues(
  id, source_kind, origin_run_id, origin_json, dedupe_scope, dedupe_key, input_hash,
  title, body, summary, status, assignee_agent_id, created_by_agent_id, created_at, updated_at
) VALUES(?, 'manual', ?, ?, ?, ?, ?, ?, ?, ?, 'triage', ?, ?, ?, ?)`,
			item.ID, originRunID, originJSON, scope, dedupeKey, digest,
			item.Title, item.Body, summaryOf(item.Body), agentID, agentID, ts, ts,
		); err != nil {
			return err
		}
		if err := store.Event(tx, model.Event{Type: "issues"}); err != nil {
			return err
		}
		return store.Event(tx, model.Event{Type: "work-items"})
	})
	return item, err
}

func (a *App) CreateUserWorkItem(ctx context.Context, input model.UserWorkItemCreate) (model.WorkItem, error) {
	input.Title = strings.TrimSpace(input.Title)
	input.Body = strings.TrimSpace(input.Body)
	input.Project = strings.TrimSpace(input.Project)
	input.AssigneeAgentID = strings.TrimSpace(input.AssigneeAgentID)
	var item model.WorkItem
	if err := validateWorkItemTitle(input.Title); err != nil {
		return item, err
	}
	if err := validateWorkItemBody(input.Body); err != nil {
		return item, err
	}
	if input.Project != "" && !validTaskLabel(input.Project) {
		return item, invalid("Enter a project name up to 100 characters")
	}
	if err := validateWorkItemPriority(input.Priority); err != nil {
		return item, err
	}
	if input.Deadline != nil {
		if _, _, _, err := normalizeDeadlineInput(*input.Deadline, time.Local); err != nil {
			return item, err
		}
	}
	err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		if input.ID != "" {
			if !taskIDPattern.MatchString(input.ID) {
				return invalid("Use a UUID for the work item")
			}
			var deleted int
			err := tx.QueryRowContext(ctx, "SELECT deleted FROM issues WHERE id=? AND source_kind='manual'", input.ID).Scan(&deleted)
			if err == nil {
				if deleted != 0 {
					return conflict("This work item was deleted from Works")
				}
				item, err = getWorkItem(ctx, tx, input.ID)
				return err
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
		ts := now()
		item = model.WorkItem{
			ID:              cmp.Or(input.ID, ID()),
			Title:           input.Title,
			Body:            input.Body,
			Project:         input.Project,
			Priority:        input.Priority,
			AssigneeAgentID: input.AssigneeAgentID,
			CreatedAt:       ts,
		}
		scope := "user"
		var key any
		originRunID := ""
		originJSON := ""
		if input.OriginRunID != "" {
			origin := &model.RunLocation{RunID: input.OriginRunID}
			if err := tx.QueryRowContext(ctx, `SELECT r.chat_id,r.session_id,s.kind='topic' FROM runs r JOIN sessions s ON s.id=r.session_id WHERE r.id=?`, origin.RunID).Scan(&origin.ChatID, &origin.SessionID, &origin.Topic); err != nil {
				return err
			}
			item.Origin = origin
			originRunID = origin.RunID
			originJSON = store.JSON(origin)
			scope = "user:run:" + origin.RunID
			digest := hash(input)
			key = digest
			var existingID string
			var deleted int
			err := tx.QueryRowContext(ctx, "SELECT id, deleted FROM issues WHERE dedupe_scope=? AND dedupe_key=?", scope, digest).Scan(&existingID, &deleted)
			if err == nil {
				if deleted != 0 {
					return conflict("This work item was deleted from Works")
				}
				item, err = getWorkItem(ctx, tx, existingID)
				return err
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		var assignee any
		if item.AssigneeAgentID != "" {
			assignee = item.AssigneeAgentID
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO issues(
  id, source_kind, origin_run_id, origin_json, dedupe_scope, dedupe_key, input_hash,
  title, body, summary, project, status, priority, assignee_agent_id, created_at, updated_at
) VALUES(?, 'manual', ?, ?, ?, ?, ?, ?, ?, ?, ?, 'todo', ?, ?, ?, ?)`,
			item.ID, originRunID, originJSON, scope, key, hash(item.ID),
			item.Title, item.Body, summaryOf(item.Body), item.Project, item.Priority, assignee, ts, ts,
		); err != nil {
			return err
		}
		if input.Deadline != nil {
			if _, err := upsertTaskDeadlineTx(ctx, tx, item.ID, *input.Deadline, time.Local); err != nil {
				return err
			}
			if err := store.Event(tx, model.Event{Type: "task-deadlines"}); err != nil {
				return err
			}
		}
		if err := store.Event(tx, model.Event{Type: "issues"}); err != nil {
			return err
		}
		return store.Event(tx, model.Event{Type: "work-items"})
	})
	if err == nil && input.Deadline != nil {
		a.wakeTaskReminders()
	}
	return item, err
}

func (a *App) UpdateWorkItem(ctx context.Context, id string, input model.WorkItemUpdate) (model.WorkItem, error) {
	if input.Done == nil && input.Title == nil && input.Body == nil &&
		input.Project == nil && input.Priority == nil && input.AssigneeAgentID == nil {
		return model.WorkItem{}, invalid("Provide at least one work item field to update")
	}
	var item model.WorkItem
	err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		iss, err := getIssue(ctx, tx, id, true)
		if err != nil || iss.SourceKind != model.IssueSourceManual {
			if err == nil {
				return sql.ErrNoRows
			}
			return err
		}
		item = issueToWorkItem(iss)
		status := iss.Status
		changed := false
		if input.Title != nil {
			title := strings.TrimSpace(*input.Title)
			if err := validateWorkItemTitle(title); err != nil {
				return err
			}
			if item.Title != title {
				item.Title = title
				changed = true
			}
		}
		if input.Body != nil {
			body := strings.TrimSpace(*input.Body)
			if err := validateWorkItemBody(body); err != nil {
				return err
			}
			if item.Body != body {
				item.Body = body
				changed = true
			}
		}
		if input.Project != nil {
			project := strings.TrimSpace(*input.Project)
			if project != "" && !validTaskLabel(project) {
				return invalid("Enter a project name up to 100 characters")
			}
			if item.Project != project {
				item.Project = project
				changed = true
			}
		}
		if input.Priority != nil {
			if err := validateWorkItemPriority(*input.Priority); err != nil {
				return err
			}
			if item.Priority != *input.Priority {
				item.Priority = *input.Priority
				changed = true
			}
		}
		if input.AssigneeAgentID != nil {
			agentID := strings.TrimSpace(*input.AssigneeAgentID)
			if item.AssigneeAgentID != agentID {
				if err := checkTaskUnlinked(ctx, tx, id); err != nil {
					return err
				}
				if err := checkTaskNotQueued(ctx, tx, id); err != nil {
					return err
				}
				if agentID != "" {
					if err := checkWorkItemAgent(ctx, tx, agentID); err != nil {
						return err
					}
				}
				item.AssigneeAgentID = agentID
				changed = true
			}
		}
		clearSnooze := false
		if input.Done != nil && item.Done != *input.Done {
			if *input.Done {
				if err := checkTaskCompletable(ctx, tx, id); err != nil {
					return err
				}
				status = model.IssueStatusDone
				clearSnooze = iss.SnoozedUntil != 0
			} else {
				status = model.IssueStatusTodo
			}
			item.Done = *input.Done
			changed = true
		}
		if !changed {
			return nil
		}
		var assignee any
		if item.AssigneeAgentID != "" {
			assignee = item.AssigneeAgentID
		}
		snoozed := iss.SnoozedUntil
		if clearSnooze {
			snoozed = 0
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE issues SET title=?, body=?, summary=?, project=?, priority=?, assignee_agent_id=?, status=?, snoozed_until=?, updated_at=?
WHERE id=?`,
			item.Title, item.Body, summaryOf(item.Body), item.Project, item.Priority, assignee, status, snoozed, now(), id,
		); err != nil {
			return err
		}
		if clearSnooze {
			if err := store.Event(tx, model.Event{Type: "task-workflow"}); err != nil {
				return err
			}
		}
		if err := store.Event(tx, model.Event{Type: "issues"}); err != nil {
			return err
		}
		return store.Event(tx, model.Event{Type: "work-items"})
	})
	return item, err
}

func (a *App) DispatchWorkItem(ctx context.Context, id string, input model.ExternalTaskDispatch) (model.Run, error) {
	if !taskIDPattern.MatchString(id) || input.AgentID == "" {
		return model.Run{}, invalid("Select a task and an Agent")
	}
	if !input.Mode.Valid() {
		return model.Run{}, invalid("Choose a valid dispatch mode")
	}
	if input.CreateWorktree && input.WorkingCopyID == "" {
		if iss, err := a.Issue(ctx, id); err == nil {
			if copyID, err := a.createIssueWorkingCopy(ctx, input.AgentID, id, iss.Title); err != nil {
				return model.Run{}, err
			} else if copyID != "" {
				input.WorkingCopyID = copyID
			}
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	iss, err := getIssue(ctx, a.Store.DB, id, true)
	if err != nil || iss.SourceKind != model.IssueSourceManual {
		if err == nil {
			err = sql.ErrNoRows
		}
		return model.Run{}, err
	}
	return a.dispatchStoredTask(ctx, model.TaskRecordWorkItem, id, iss.Title, taskMessage(iss.Title, iss.Body), iss.LocalNote, input)
}

func (a *App) SetWorkItemDone(ctx context.Context, id string, done bool) error {
	return a.Store.Write(ctx, func(tx *sql.Tx) error {
		if err := checkTaskInBoard(ctx, tx, id); err != nil {
			return err
		}
		return setWorkItemDone(ctx, tx, id, done)
	})
}

func setWorkItemDone(ctx context.Context, tx *sql.Tx, id string, done bool) error {
	var status string
	var snoozed int64
	if err := tx.QueryRowContext(ctx, "SELECT status, snoozed_until FROM issues WHERE id=? AND deleted=0", id).Scan(&status, &snoozed); err != nil {
		return err
	}
	current := status == string(model.IssueStatusDone)
	if current == done {
		return nil
	}
	if done {
		if err := checkTaskCompletable(ctx, tx, id); err != nil {
			return err
		}
	}
	nextStatus := model.IssueStatusTodo
	nextSnooze := snoozed
	if done {
		nextStatus = model.IssueStatusDone
		nextSnooze = 0
	}
	if _, err := tx.ExecContext(ctx, "UPDATE issues SET status=?, snoozed_until=?, updated_at=? WHERE id=?", nextStatus, nextSnooze, now(), id); err != nil {
		return err
	}
	if done && snoozed != 0 {
		if err := store.Event(tx, model.Event{Type: "task-workflow"}); err != nil {
			return err
		}
	}
	if err := store.Event(tx, model.Event{Type: "issues"}); err != nil {
		return err
	}
	return store.Event(tx, model.Event{Type: "work-items"})
}

func (a *App) CreateWorkItemCLI(ctx context.Context, authHeader string, input model.WorkItemInput) (model.WorkItem, error) {
	owner := a.activeExecutionByToken(authHeader)
	if owner == nil {
		return model.WorkItem{}, &Error{Status: http.StatusUnauthorized, Message: "Invalid or expired execution capability"}
	}
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if err := owner.ctx.Err(); err != nil {
		return model.WorkItem{}, err
	}
	if a.isReadOnlyExecutionLocked(ctx, owner) {
		return model.WorkItem{}, invalid("This run is read-only")
	}
	if owner.permissionChange != nil {
		return model.WorkItem{}, conflict("Wait for the permission change to finish")
	}
	if strings.TrimSpace(input.RequestKey) == "" {
		return model.WorkItem{}, invalid("A requestKey is required")
	}
	origin := model.RunLocation{
		ChatID: owner.run.ChatID, SessionID: owner.run.SessionID, RunID: owner.run.ID, Topic: owner.session.Kind == "topic",
	}
	item, err := a.CreateWorkItem(ctx, owner.session.AgentID, &origin, input)
	if err == nil {
		a.promoteActionableRunLocked(owner)
	}
	return item, err
}
