package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"lever/internal/model"
)

const (
	maxHandoffChainHops = 16
	defaultInheritedMax = 40
	maxInheritedLimit   = 100
)

type handoffHop struct {
	session      model.Session
	upToSequence int64
}

func resolveHandoffHops(ctx context.Context, q Queryer, chatID, startSessionID string, first *model.SessionHandoff) ([]handoffHop, error) {
	var hops []handoffHop
	seen := map[string]bool{startSessionID: true}
	for from := first; from != nil && len(hops) < maxHandoffChainHops; {
		if from.SessionID == "" || seen[from.SessionID] {
			break
		}
		seen[from.SessionID] = true
		source, err := Get[model.Session](ctx, q, "SELECT data FROM sessions WHERE id=? AND chat_id=?", from.SessionID, chatID)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return nil, err
		}
		hops = append(hops, handoffHop{session: source, upToSequence: from.UpToSequence})
		from = source.HandoffFrom
	}
	slices.Reverse(hops)
	return hops, nil
}

// CountInheritedTurns counts all settled ancestor runs carried by a fork up to
// upToSequence in sourceSession (walking any chained HandoffFrom ancestors).
func CountInheritedTurns(ctx context.Context, q Queryer, sourceSession model.Session, upToSequence int64) (int, error) {
	hops, err := resolveHandoffHops(ctx, q, sourceSession.ChatID, "", &model.SessionHandoff{
		SessionID:    sourceSession.ID,
		Kind:         sourceSession.Kind,
		UpToSequence: upToSequence,
	})
	if err != nil {
		return 0, err
	}
	total := 0
	for _, hop := range hops {
		if hop.session.SourceRunID != "" {
			total++
		}
		if hop.upToSequence > 0 {
			var n int
			err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs
WHERE session_id=? AND position IS NOT NULL AND position<=?
  AND status NOT IN ('queued','steering','steered','cancelled','starting','running','waiting_user','cancelling')`,
				hop.session.ID, hop.upToSequence).Scan(&n)
			if err != nil {
				return 0, err
			}
			total += n
		}
	}
	return total, nil
}

// InheritedRuns returns the read-only chronological runs carried over through
// Session.HandoffFrom without duplicating run rows in storage.
func (s *Store) InheritedRuns(ctx context.Context, sessionID string, limit int) (model.InheritedRuns, error) {
	if limit <= 0 {
		limit = defaultInheritedMax
	}
	if limit > maxInheritedLimit {
		limit = maxInheritedLimit
	}
	tx, err := s.ReadDB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return model.InheritedRuns{}, err
	}
	defer tx.Rollback()

	session, err := Get[model.Session](ctx, tx, "SELECT data FROM sessions WHERE id=?", sessionID)
	if err != nil {
		return model.InheritedRuns{}, err
	}
	if session.HandoffFrom == nil {
		return model.InheritedRuns{Runs: []model.Run{}}, tx.Commit()
	}

	hops, err := resolveHandoffHops(ctx, tx, session.ChatID, session.ID, session.HandoffFrom)
	if err != nil {
		return model.InheritedRuns{}, err
	}

	all := []model.Run{}
	for _, hop := range hops {
		if hop.session.SourceRunID != "" {
			src, srcErr := Get[model.Run](ctx, tx, "SELECT data FROM runs WHERE id=? AND chat_id=?", hop.session.SourceRunID, hop.session.ChatID)
			if srcErr == nil {
				src.DeferCompletedSteps()
				all = append(all, src)
			} else if !errors.Is(srcErr, sql.ErrNoRows) {
				return model.InheritedRuns{}, srcErr
			}
		}
		if hop.upToSequence <= 0 {
			continue
		}
		rows, err := tx.QueryContext(ctx, `SELECT data FROM runs
WHERE session_id=? AND position IS NOT NULL AND position<=?
  AND status NOT IN ('queued','steering','steered','cancelled','starting','running','waiting_user','cancelling')
ORDER BY position`, hop.session.ID, hop.upToSequence)
		if err != nil {
			return model.InheritedRuns{}, err
		}
		for rows.Next() {
			var raw string
			if err := rows.Scan(&raw); err != nil {
				rows.Close()
				return model.InheritedRuns{}, err
			}
			var run model.Run
			if err := json.Unmarshal([]byte(raw), &run); err != nil {
				rows.Close()
				return model.InheritedRuns{}, err
			}
			run.DeferCompletedSteps()
			all = append(all, run)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return model.InheritedRuns{}, err
		}
		rows.Close()
	}

	total := len(all)
	truncated := false
	if len(all) > limit {
		all = all[len(all)-limit:]
		truncated = true
	}
	return model.InheritedRuns{
		Runs:      all,
		Total:     total,
		Truncated: truncated,
	}, tx.Commit()
}
