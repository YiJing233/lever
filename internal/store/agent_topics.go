package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"lever/internal/model"
)

func agentTopicsFilterSQL(includeMain bool) string {
	kindCond := "s.kind='topic'"
	if includeMain {
		kindCond = "s.kind IN ('topic','main')"
	}
	return ` WHERE r.agent_id=?1 AND r.position BETWEEN ?2 AND ?3 AND r.status NOT IN ('steering','steered','cancelled')
AND ` + kindCond + `
AND json_extract(s.data,'$.sourceRunId') IS NULL
AND COALESCE(json_extract(s.data,'$.comparison.chatId'),'')!=r.chat_id
AND r.position=(
  SELECT MIN(position) FROM runs WHERE session_id=s.id AND status NOT IN ('steering','steered','cancelled')
)`
}

func isEntryCardKind(kind string, includeMain bool) bool {
	return kind == "topic" || (includeMain && kind == "main")
}

func populateTopicReplies(ctx context.Context, tx *sql.Tx, entries []model.TimelineEntry, topicIDs []string, includeMain ...bool) error {
	withMain := len(includeMain) > 0 && includeMain[0]
	if len(topicIDs) == 0 {
		return nil
	}
	replyCounts := make(map[string]int, len(topicIDs))
	cRows, err := tx.QueryContext(ctx, `SELECT session_id, COUNT(*)-1 FROM runs
WHERE session_id IN (SELECT value FROM json_each(?))
  AND position IS NOT NULL AND status NOT IN ('queued','steering','steered','cancelled')
GROUP BY session_id`, JSON(topicIDs))
	if err != nil {
		return err
	}
	for cRows.Next() {
		var sid string
		var cnt int
		if err := cRows.Scan(&sid, &cnt); err != nil {
			cRows.Close()
			return err
		}
		replyCounts[sid] = max(0, cnt)
	}
	if err := errors.Join(cRows.Err(), cRows.Close()); err != nil {
		return err
	}
	for i := range entries {
		if isEntryCardKind(entries[i].Kind, withMain) {
			entries[i].ReplyCount = replyCounts[entries[i].SessionID]
		}
	}
	return nil
}

func (s *Store) loadTopicPreviews(ctx context.Context, tx *sql.Tx, entries []model.TimelineEntry, opts PageOptions) (map[string][]model.Run, error) {
	previewIDs := make([]string, 0)
	for _, item := range entries {
		if isEntryCardKind(item.Kind, opts.IncludeMain) && item.ReplyCount > 0 && item.SessionID != "" {
			previewIDs = append(previewIDs, item.SessionID)
		}
	}
	if len(previewIDs) == 0 {
		return nil, nil
	}
	pRows, err := tx.QueryContext(ctx, `SELECT session_id, run_json FROM (
  SELECT r.session_id, `+RunWithWaitingOn+` AS run_json, r.position,
         ROW_NUMBER() OVER (PARTITION BY r.session_id ORDER BY r.position DESC) AS rn
  FROM runs r
  LEFT JOIN channel_deliveries d ON d.run_id=r.id AND d.part='answer'
  WHERE r.session_id IN (SELECT value FROM json_each(?))
    AND r.position<?
    AND r.status NOT IN ('queued','steering','steered','cancelled')
) WHERE rn <= 5 ORDER BY session_id, position DESC`, JSON(previewIDs), int64(1)<<62)
	if err != nil {
		return nil, err
	}
	previews := make(map[string][]model.Run, len(previewIDs))
	for pRows.Next() {
		var sid, raw string
		if err := pRows.Scan(&sid, &raw); err != nil {
			pRows.Close()
			return nil, err
		}
		run, err := unmarshalRun(raw, opts.LazySteps)
		if err != nil {
			pRows.Close()
			return nil, err
		}
		previews[sid] = append(previews[sid], run)
	}
	if err := errors.Join(pRows.Err(), pRows.Close()); err != nil {
		return nil, err
	}
	for sid, preview := range previews {
		if !opts.LazyToolOutputs {
			if err := HydrateRunsToolOutputs(ctx, tx, preview); err != nil {
				return nil, err
			}
		}
		s.LiveText.overlayRuns(preview)
		previews[sid] = preview
	}
	return previews, nil
}

func resolveAgentTopicRevealPosition(ctx context.Context, tx *sql.Tx, agentID, targetID string, includeMain bool) (int64, error) {
	kindCond := "kind='topic'"
	sessionKindCond := "s.kind='topic'"
	if includeMain {
		kindCond = "kind IN ('topic','main')"
		sessionKindCond = "s.kind IN ('topic','main')"
	}
	var position int64
	err := tx.QueryRowContext(ctx, `SELECT COALESCE((
  SELECT MIN(r2.position) FROM runs r2
  WHERE r2.session_id=s.id AND r2.status NOT IN ('steering','steered','cancelled')
),0)
FROM (
  SELECT id AS session_id FROM sessions WHERE id=?2 AND `+kindCond+`
  UNION ALL
  SELECT session_id FROM runs WHERE id=?2 AND agent_id=?1 AND position IS NOT NULL AND status NOT IN ('steering','steered','cancelled')
) target
JOIN sessions s ON s.id=target.session_id
JOIN chats c ON c.id=s.chat_id
WHERE c.agent_id=?1
  AND `+sessionKindCond+`
  AND json_extract(s.data,'$.sourceRunId') IS NULL
  AND COALESCE(json_extract(s.data,'$.comparison.chatId'),'')!=s.chat_id
LIMIT 1`, agentID, targetID).Scan(&position)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return position, err
}

func (s *Store) AgentTopicsPage(ctx context.Context, agentID string, before int64, limit int) (model.AgentTopicsView, error) {
	return s.AgentTopicsPageWithOptions(ctx, agentID, before, limit, PageOptions{})
}

// AgentTopicsPageWithOptions returns a paginated slice of Topic sessions across
// all Chats belonging to agentID, ordered ascending by root run creation position
// (globally monotonic SQLite AUTOINCREMENT sequence; preserved across in-place edits).
func (s *Store) AgentTopicsPageWithOptions(ctx context.Context, agentID string, before int64, limit int, opts PageOptions) (model.AgentTopicsView, error) {
	v := model.AgentTopicsView{
		AgentID:  agentID,
		Chats:    []model.Chat{},
		Sessions: []model.Session{},
		Entries:  []model.TimelineEntry{},
		Runs:     []model.Run{},
		Requests: []model.Request{},
	}
	tx, err := s.ReadDB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return v, err
	}
	defer tx.Rollback()

	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM agents WHERE id=?)", agentID).Scan(&exists); err != nil {
		return v, err
	}
	if !exists {
		return v, sql.ErrNoRows
	}

	var target int64
	if opts.ThroughID != "" {
		target, err = resolveAgentTopicRevealPosition(ctx, tx, agentID, opts.ThroughID, opts.IncludeMain)
		if err != nil {
			return v, err
		}
	}

	filterSQL := agentTopicsFilterSQL(opts.IncludeMain)
	positionsSQL := `SELECT r.position FROM runs r JOIN sessions s ON r.session_id=s.id` + filterSQL
	window, err := readHistoryWindow(ctx, tx, positionsSQL, agentID, before, opts.After, target, limit)
	if err != nil {
		return v, err
	}
	v.HasMore, v.NextAfter = window.nextBefore != 0, window.nextAfter

	if window.first > 0 {
		rows, err := tx.QueryContext(ctx, `SELECT r.position, `+RunWithWaitingOn+`, s.data
FROM runs r JOIN sessions s ON r.session_id=s.id
LEFT JOIN channel_deliveries d ON d.run_id=r.id AND d.part='answer'`+filterSQL+`
ORDER BY r.position DESC, r.sequence DESC`, agentID, window.first, window.last)
		if err != nil {
			return v, err
		}
		defer rows.Close()
		type rawEntry struct {
			position    int64
			runData     string
			sessionData string
		}
		raw := make([]rawEntry, 0)
		for rows.Next() {
			var item rawEntry
			if err := rows.Scan(&item.position, &item.runData, &item.sessionData); err != nil {
				return v, err
			}
			raw = append(raw, item)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return v, err
		}

		topicIDs := make([]string, 0, len(raw))
		chatIDSet := make(map[string]struct{})
		chatIDs := make([]string, 0)
		for i := len(raw) - 1; i >= 0; i-- {
			item := raw[i]
			run, err := unmarshalRun(item.runData, opts.LazySteps)
			if err != nil {
				return v, err
			}
			var session model.Session
			if err := json.Unmarshal([]byte(item.sessionData), &session); err != nil {
				return v, err
			}
			v.Sessions = append(v.Sessions, session)
			v.Runs = append(v.Runs, run)
			v.Entries = append(v.Entries, model.TimelineEntry{
				SessionID: session.ID,
				RunID:     run.ID,
				Kind:      session.Kind,
				Sequence:  item.position,
			})
			topicIDs = append(topicIDs, session.ID)
			if _, seen := chatIDSet[session.ChatID]; !seen && session.ChatID != "" {
				chatIDSet[session.ChatID] = struct{}{}
				chatIDs = append(chatIDs, session.ChatID)
			}
		}

		if len(chatIDs) > 0 {
			v.Chats, err = List[model.Chat](ctx, tx, "SELECT "+ChatDisplayData+" FROM chats WHERE id IN (SELECT value FROM json_each(?))", JSON(chatIDs))
			if err != nil {
				return v, err
			}
		}
		if err := populateTopicReplies(ctx, tx, v.Entries, topicIDs, opts.IncludeMain); err != nil {
			return v, err
		}
		if !opts.LazyToolOutputs {
			if err := HydrateRunsToolOutputs(ctx, tx, v.Runs); err != nil {
				return v, err
			}
		}
		if opts.IncludeTopicPreviews && len(topicIDs) > 0 {
			previews, err := s.loadTopicPreviews(ctx, tx, v.Entries, opts)
			if err != nil {
				return v, err
			}
			v.TopicPreviews = previews
		}
		s.LiveText.overlayRuns(v.Runs)

		mergedDelegations := model.ChatDelegations{
			Outgoing: map[string][]model.DelegatedRun{},
			Sources:  map[string]model.DelegationTarget{},
		}
		for _, cid := range chatIDs {
			d, err := chatDelegationsTx(ctx, tx, cid)
			if err != nil {
				return v, err
			}
			for parentID, children := range d.Outgoing {
				mergedDelegations.Outgoing[parentID] = append(mergedDelegations.Outgoing[parentID], children...)
			}
			for sid, src := range d.Sources {
				mergedDelegations.Sources[sid] = src
			}
		}
		if len(mergedDelegations.Sources) == 0 {
			mergedDelegations.Sources = nil
		}
		if len(mergedDelegations.Outgoing) > 0 || len(mergedDelegations.Sources) > 0 {
			v.Delegations = &mergedDelegations
		}
	}

	runIDs := make([]string, 0, len(v.Runs))
	for _, run := range v.Runs {
		runIDs = append(runIDs, run.ID)
	}
	v.Requests, err = List[model.Request](ctx, tx, `SELECT data FROM (
  SELECT q.rowid AS rid, q.data FROM requests q
  JOIN runs r ON r.id=q.run_id
  WHERE q.status='pending' AND r.agent_id=?1
  UNION
  SELECT q.rowid AS rid, q.data FROM requests q
  WHERE q.run_id IN (SELECT value FROM json_each(?2))
) ORDER BY rid`, agentID, JSON(runIDs))
	if err != nil {
		return v, err
	}

	cursor, err := s.CurrentCursorTx(ctx, tx)
	if err != nil {
		return v, err
	}
	v.Cursor = cursor.Sequence
	v.SyncCursor = &cursor
	return v, tx.Commit()
}
