package app

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"lever/internal/model"
	"lever/internal/store"
)

const (
	maxScriptTitleRunes = 240
	maxScriptBodyRunes  = 8000
	maxScriptOptions    = 12
)

func isScriptDecisionExpired(d model.ScriptDecision, nowTime time.Time) bool {
	if d.Status != "pending" || d.ExpiresAt == "" {
		return false
	}
	exp, err := time.Parse(time.RFC3339Nano, d.ExpiresAt)
	if err != nil {
		exp, err = time.Parse(time.RFC3339, d.ExpiresAt)
		if err != nil {
			return false
		}
	}
	return !exp.After(nowTime)
}

func (a *App) expireOverdueScriptDecisions(ctx context.Context) {
	rows, err := store.List[model.ScriptDecision](ctx, a.Store.ReadDB(),
		"SELECT data FROM script_decisions WHERE status='pending' AND coalesce(json_extract(data,'$.expiresAt'),'')<>'' LIMIT 100")
	if err != nil || len(rows) == 0 {
		return
	}
	nowTime := time.Now().UTC()
	var dueIDs []string
	for _, d := range rows {
		if isScriptDecisionExpired(d, nowTime) {
			dueIDs = append(dueIDs, d.ID)
		}
	}
	for _, id := range dueIDs {
		_, _ = a.resolveScriptTerminal(ctx, id, "expired")
	}
}

// CreateScriptDecision creates (or idempotently returns by Ref) a pending
// interactive decision card raised by an external script or CLI hook.
func (a *App) CreateScriptDecision(ctx context.Context, in model.ScriptDecisionInput) (model.ScriptDecision, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return model.ScriptDecision{}, invalid("Decision title is required")
	}
	if utf8.RuneCountInString(title) > maxScriptTitleRunes {
		return model.ScriptDecision{}, invalid("Decision title is too long")
	}
	body := strings.TrimSpace(in.Body)
	if utf8.RuneCountInString(body) > maxScriptBodyRunes {
		return model.ScriptDecision{}, invalid("Decision body is too long")
	}
	if len(in.Options) > maxScriptOptions {
		return model.ScriptDecision{}, invalid("Too many decision options")
	}
	kind := in.Kind
	if kind != "ask" && kind != "decision" {
		kind = "decision"
	}
	ref := strings.TrimSpace(in.Ref)

	var opts []model.ScriptDecisionOption
	seenOpt := map[string]bool{}
	for _, opt := range in.Options {
		id := strings.TrimSpace(opt.ID)
		label := strings.TrimSpace(opt.Label)
		if id == "" {
			id = label
		}
		if label == "" {
			label = id
		}
		if id == "" || seenOpt[id] {
			continue
		}
		seenOpt[id] = true
		style := opt.Style
		if style != "primary" && style != "danger" {
			style = ""
		}
		opts = append(opts, model.ScriptDecisionOption{
			ID:          id,
			Label:       label,
			Description: strings.TrimSpace(opt.Description),
			Style:       style,
		})
	}

	a.expireOverdueScriptDecisions(ctx)

	ts := now()
	var expiresAt string
	if in.TimeoutSeconds > 0 {
		expiresAt = time.Now().UTC().Add(time.Duration(in.TimeoutSeconds) * time.Second).Format(time.RFC3339Nano)
	}

	var result model.ScriptDecision
	err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		if ref != "" {
			existing, err := store.Get[model.ScriptDecision](ctx, tx, "SELECT data FROM script_decisions WHERE ref=?", ref)
			if err == nil {
				result = existing
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		result = model.ScriptDecision{
			ID:        ID(),
			Ref:       ref,
			Kind:      kind,
			Title:     title,
			Body:      body,
			Source:    strings.TrimSpace(in.Source),
			Options:   opts,
			Status:    "pending",
			CreatedAt: ts,
			ExpiresAt: expiresAt,
		}
		var refArg any
		if ref != "" {
			refArg = ref
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO script_decisions(id,ref,status,created_at,data) VALUES(?,?,?,?,?)`,
			result.ID, refArg, result.Status, result.CreatedAt, store.JSON(result),
		); err != nil {
			return err
		}
		return store.Event(tx, model.Event{Type: "script-decision", ScriptDecision: &result})
	})
	return result, err
}

// GetScriptDecision looks up a script decision by ID or Ref (preferring exact ID).
func (a *App) GetScriptDecision(ctx context.Context, idOrRef string) (model.ScriptDecision, error) {
	idOrRef = strings.TrimSpace(idOrRef)
	if idOrRef == "" {
		return model.ScriptDecision{}, invalid("Decision ID or ref is required")
	}
	a.expireOverdueScriptDecisions(ctx)
	return store.Get[model.ScriptDecision](ctx, a.Store.ReadDB(),
		"SELECT data FROM script_decisions WHERE id=? OR ref=? ORDER BY CASE WHEN id=? THEN 0 ELSE 1 END LIMIT 1",
		idOrRef, idOrRef, idOrRef)
}

// ListScriptDecisions lists pending (or filtered) script decisions newest-first.
func (a *App) ListScriptDecisions(ctx context.Context, statusFilter string) ([]model.ScriptDecision, error) {
	a.expireOverdueScriptDecisions(ctx)
	statusFilter = strings.TrimSpace(statusFilter)
	var rows []model.ScriptDecision
	var err error
	if statusFilter == "" || statusFilter == "pending" {
		rows, err = store.List[model.ScriptDecision](ctx, a.Store.ReadDB(),
			"SELECT data FROM script_decisions WHERE status='pending' ORDER BY created_at DESC LIMIT 50")
	} else if statusFilter == "all" {
		rows, err = store.List[model.ScriptDecision](ctx, a.Store.ReadDB(),
			"SELECT data FROM script_decisions ORDER BY created_at DESC LIMIT 100")
	} else {
		rows, err = store.List[model.ScriptDecision](ctx, a.Store.ReadDB(),
			"SELECT data FROM script_decisions WHERE status=? ORDER BY created_at DESC LIMIT 50", statusFilter)
	}
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []model.ScriptDecision{}
	}
	return rows, nil
}

// AnswerScriptDecision records the user's choice or allow/deny response on a
// pending script decision and wakes any waiting `lever ask` caller.
func (a *App) AnswerScriptDecision(ctx context.Context, idOrRef string, ans model.ScriptDecisionAnswer) (model.ScriptDecision, error) {
	idOrRef = strings.TrimSpace(idOrRef)
	a.expireOverdueScriptDecisions(ctx)
	var updated model.ScriptDecision
	err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		cur, err := store.Get[model.ScriptDecision](ctx, tx,
			"SELECT data FROM script_decisions WHERE id=? OR ref=? ORDER BY CASE WHEN id=? THEN 0 ELSE 1 END LIMIT 1",
			idOrRef, idOrRef, idOrRef)
		if err != nil {
			return err
		}
		if cur.Status != "pending" {
			return conflict("Decision is no longer pending")
		}
		selected := strings.TrimSpace(ans.Selected)
		allow := ans.Allow
		if len(cur.Options) > 0 && allow {
			if selected == "" {
				return invalid("An option must be selected")
			}
			valid := false
			for _, opt := range cur.Options {
				if opt.ID == selected || opt.Label == selected {
					selected = opt.ID
					valid = true
					break
				}
			}
			if !valid {
				return invalid("Unknown option selected")
			}
		}
		cur.Status = "answered"
		cur.Allow = &allow
		cur.Selected = selected
		cur.Note = strings.TrimSpace(ans.Note)
		cur.AnsweredAt = now()
		if _, err := tx.ExecContext(ctx,
			"UPDATE script_decisions SET status=?, data=? WHERE id=?",
			cur.Status, store.JSON(cur), cur.ID,
		); err != nil {
			return err
		}
		updated = cur
		return store.Event(tx, model.Event{Type: "script-decision", ScriptDecision: &updated})
	})
	if err == nil {
		a.notifyScriptWaiters(updated)
	}
	return updated, err
}

// WithdrawScriptDecision cancels a pending decision (e.g., on Ctrl-C or manual withdraw).
func (a *App) WithdrawScriptDecision(ctx context.Context, idOrRef string) (model.ScriptDecision, error) {
	return a.resolveScriptTerminal(ctx, idOrRef, "withdrawn")
}

func (a *App) resolveScriptTerminal(ctx context.Context, idOrRef, status string) (model.ScriptDecision, error) {
	idOrRef = strings.TrimSpace(idOrRef)
	var updated model.ScriptDecision
	err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		cur, err := store.Get[model.ScriptDecision](ctx, tx,
			"SELECT data FROM script_decisions WHERE id=? OR ref=? ORDER BY CASE WHEN id=? THEN 0 ELSE 1 END LIMIT 1",
			idOrRef, idOrRef, idOrRef)
		if err != nil {
			return err
		}
		if cur.Status != "pending" {
			updated = cur
			return nil
		}
		cur.Status = status
		cur.AnsweredAt = now()
		if _, err := tx.ExecContext(ctx,
			"UPDATE script_decisions SET status=?, data=? WHERE id=?",
			cur.Status, store.JSON(cur), cur.ID,
		); err != nil {
			return err
		}
		updated = cur
		return store.Event(tx, model.Event{Type: "script-decision", ScriptDecision: &updated})
	})
	if err == nil {
		a.notifyScriptWaiters(updated)
	}
	return updated, err
}

// AskScript raises an interactive card and blocks until answered, withdrawn,
// timed out, app shutdown, or ctx is cancelled (which withdraws the card).
func (a *App) AskScript(ctx context.Context, in model.ScriptDecisionInput) (model.ScriptDecision, error) {
	in.Kind = "ask"
	decision, err := a.CreateScriptDecision(ctx, in)
	if err != nil {
		return model.ScriptDecision{}, err
	}
	if decision.Status != "pending" {
		return decision, nil
	}

	ch := make(chan model.ScriptDecision, 1)
	a.mu.Lock()
	a.scriptWaiters[decision.ID] = append(a.scriptWaiters[decision.ID], ch)
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		list := a.scriptWaiters[decision.ID]
		for i, item := range list {
			if item == ch {
				a.scriptWaiters[decision.ID] = append(list[:i], list[i+1:]...)
				break
			}
		}
		if len(a.scriptWaiters[decision.ID]) == 0 {
			delete(a.scriptWaiters, decision.ID)
		}
		a.mu.Unlock()
	}()

	if latest, err := a.GetScriptDecision(ctx, decision.ID); err == nil && latest.Status != "pending" {
		return latest, nil
	}

	var timeoutCh <-chan time.Time
	if in.TimeoutSeconds > 0 {
		t := time.NewTimer(time.Duration(in.TimeoutSeconds) * time.Second)
		defer t.Stop()
		timeoutCh = t.C
	}

	select {
	case resolved := <-ch:
		return resolved, nil
	case <-timeoutCh:
		if a.ctx.Err() != nil {
			return decision, a.ctx.Err()
		}
		bgCtx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
		defer cancel()
		expired, err := a.resolveScriptTerminal(bgCtx, decision.ID, "expired")
		if err != nil {
			return decision, err
		}
		return expired, nil
	case <-a.ctx.Done():
		return decision, a.ctx.Err()
	case <-ctx.Done():
		if a.ctx.Err() != nil {
			return decision, a.ctx.Err()
		}
		bgCtx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
		defer cancel()
		withdrawn, _ := a.WithdrawScriptDecision(bgCtx, decision.ID)
		return withdrawn, ctx.Err()
	}
}

func (a *App) notifyScriptWaiters(d model.ScriptDecision) {
	a.mu.Lock()
	waiters := a.scriptWaiters[d.ID]
	delete(a.scriptWaiters, d.ID)
	a.mu.Unlock()
	for _, ch := range waiters {
		select {
		case ch <- d:
		default:
		}
	}
}

// SendScriptNotification broadcasts a one-way script notification across
// Desktop, Web, and Hub Web sessions via the Lever event stream.
func (a *App) SendScriptNotification(ctx context.Context, title, body, severity string) (model.ScriptNotification, error) {
	return a.sendSessionNotification(ctx, "", "", "", title, body, severity)
}

func (a *App) sendSessionNotification(ctx context.Context, chatID, sessionID, runID, title, body, severity string) (model.ScriptNotification, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return model.ScriptNotification{}, invalid("Notification title is required")
	}
	if severity != "error" {
		severity = "info"
	}
	notice := model.ScriptNotification{
		ID:        ID(),
		Title:     title,
		Body:      strings.TrimSpace(body),
		Severity:  severity,
		CreatedAt: now(),
	}
	err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		return store.Event(tx, model.Event{
			Type:               "script-notification",
			ChatID:             chatID,
			SessionID:          sessionID,
			RunID:              runID,
			ScriptNotification: &notice,
		})
	})
	return notice, err
}
