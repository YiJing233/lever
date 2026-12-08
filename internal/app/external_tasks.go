package app

import (
	"context"
	"database/sql"
	"encoding/json"

	"lever/internal/model"
	"lever/internal/store"
)

func issueToExternalTask(iss model.Issue, intakeMode model.TaskSourceIntakeMode, includeFull bool) model.ExternalTask {
	out := model.ExternalTask{
		ID:             iss.ID,
		SourceID:       iss.SourceID,
		Source:         iss.ContributionID,
		Project:        iss.SourceName,
		IntakeMode:     intakeMode,
		DefaultAgentID: iss.DefaultAgentID,
		Reference:      iss.ExternalRef,
		Kind:           iss.ExternalKind,
		State:          iss.ExternalState,
		Title:          iss.Title,
		Done:           iss.Status == model.IssueStatusDone,
		Summary:        iss.Summary,
		Meta:           iss.Meta,
		DueAt:          iss.DueAt,
		DueDate:        iss.DueDate,
	}
	if includeFull {
		out.URL = iss.ExternalURL
		out.Body = iss.Body
	}
	return out
}

func (a *App) ExternalTasks(ctx context.Context) ([]model.ExternalTask, error) {
	rows, err := a.Store.DB.QueryContext(ctx, `
SELECT `+issueSelectColumns+`, COALESCE(s.intake_mode,'triage')
FROM issues i
JOIN task_sources s ON s.id = i.source_id
WHERE i.source_kind = 'external' AND `+issueVisibleWhere+`
ORDER BY s.name COLLATE NOCASE, i.rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ExternalTask{}
	for rows.Next() {
		iss, intake, err := scanExternalIssueRow(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, issueToExternalTask(iss, intake, false))
	}
	return out, rows.Err()
}

func scanExternalIssueRow(scanner interface{ Scan(...any) error }, includeBody bool) (model.Issue, model.TaskSourceIntakeMode, error) {
	var (
		iss        model.Issue
		sourceKind string
		intakeMode string
		intakeTail string
		inScope    int
		originRaw  string
		body       string
		metaRaw    string
		status     string
		priority   string
		localDue   int
		remindRaw  sql.NullString
		archived   int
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
		&intakeTail,
	); err != nil {
		return iss, "", err
	}
	iss.SourceKind = model.IssueSourceKind(sourceKind)
	iss.Status = model.IssueStatus(status)
	iss.Priority = model.WorkItemPriority(priority)
	iss.LocalDueOverride = localDue != 0
	iss.Archived = archived != 0
	iss.Done = iss.Status == model.IssueStatusDone
	if includeBody {
		iss.Body = body
	}
	if iss.Summary == "" && body != "" {
		iss.Summary = summaryOf(body)
	}
	if metaRaw != "" && metaRaw != "[]" {
		_ = jsonParseStrings(metaRaw, &iss.Meta)
	}
	return iss, model.TaskSourceIntakeMode(intakeTail), nil
}

func jsonParseStrings(raw string, dst *[]string) error {
	return json.Unmarshal([]byte(raw), dst)
}

func (a *App) ExternalTask(ctx context.Context, id string) (model.ExternalTask, error) {
	return readExternalTask(ctx, a.Store.DB, id)
}

func readExternalTask(ctx context.Context, q store.Queryer, id string) (model.ExternalTask, error) {
	row := q.QueryRowContext(ctx, `
SELECT `+issueSelectColumns+`, COALESCE(s.intake_mode,'triage')
FROM issues i
JOIN task_sources s ON s.id = i.source_id
WHERE i.source_kind = 'external' AND i.id = ?`, id)
	iss, intake, err := scanExternalIssueRow(row, true)
	if err != nil {
		return model.ExternalTask{}, err
	}
	return issueToExternalTask(iss, intake, true), nil
}

func (a *App) DispatchExternalTask(ctx context.Context, id string, input model.ExternalTaskDispatch) (model.Run, error) {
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
	if err != nil || iss.SourceKind != model.IssueSourceExternal {
		if err == nil {
			err = sql.ErrNoRows
		}
		return model.Run{}, err
	}
	text := iss.Title
	if iss.ExternalURL != "" {
		text += "\n\n" + iss.ExternalURL
	}
	if iss.Body != "" {
		text += "\n\n" + iss.Body
	}
	return a.dispatchStoredTask(ctx, model.TaskRecordExternal, id, iss.Title, text, iss.LocalNote, input)
}

func (a *App) SetExternalTaskDone(ctx context.Context, id string, done bool) error {
	return a.Store.Write(ctx, func(tx *sql.Tx) error {
		if err := checkTaskInBoard(ctx, tx, id); err != nil {
			return err
		}
		var status string
		var snoozed int64
		if err := tx.QueryRowContext(ctx, "SELECT status, snoozed_until FROM issues WHERE id=? AND source_kind='external'", id).Scan(&status, &snoozed); err != nil {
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
		return store.Event(tx, model.Event{Type: "external-tasks"})
	})
}
