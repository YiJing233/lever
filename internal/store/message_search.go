package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"lever/internal/model"
)

const messageSearchIndexedFlag = "message_search_indexed"

// MessageSearchFilter scopes indexed message lookups across conversations.
type MessageSearchFilter struct {
	Query              string
	AgentID            string
	ChatID             string
	IncludeComparisons bool
	ExcludeRunID       string
	Kind               string // "", "main", "topic", "comparison"
}

// IndexedMessage is a single user or assistant text message extracted from a Run.
type IndexedMessage struct {
	RunID        string
	ChatID       string
	SessionID    string
	SessionKind  string
	ItemID       string
	Role         string
	Status       string
	CreatedAt    string
	ComparisonID string
	Text         string
}

type runMessageRow struct {
	ordinal   int
	itemID    string
	role      string
	createdAt string
	text      string
}

type runSearchPayload struct {
	ID           string `json:"id"`
	SessionID    string `json:"sessionId"`
	ChatID       string `json:"chatId"`
	AgentID      string `json:"agentId"`
	ComparisonID string `json:"comparisonId"`
	Input        string `json:"input"`
	Status       string `json:"status"`
	Superseded   bool   `json:"superseded"`
	CreatedAt    string `json:"createdAt"`
	Items        []struct {
		ID      string `json:"id"`
		Kind    string `json:"kind"`
		Status  string `json:"status"`
		Text    string `json:"text"`
		Message *struct {
			Input     string `json:"input"`
			CreatedAt string `json:"createdAt"`
		} `json:"message"`
	} `json:"items"`
}

func searchableRunStatus(status string) bool {
	switch status {
	case "queued", "steering", "steered", "cancelled":
		return false
	default:
		return true
	}
}

func searchableRun(run model.Run) bool {
	return !run.Superseded && searchableRunStatus(run.Status)
}

func extractRunMessages(run model.Run) []runMessageRow {
	var rows []runMessageRow
	add := func(itemID, role, createdAt, text string) {
		if strings.TrimSpace(text) != "" {
			rows = append(rows, runMessageRow{
				ordinal:   len(rows),
				itemID:    itemID,
				role:      role,
				createdAt: createdAt,
				text:      text,
			})
		}
	}
	add("", "user", run.CreatedAt, run.Input)
	for _, item := range run.Items {
		switch {
		case item.Kind == "user" && item.Message != nil && item.Status == "completed":
			add(item.ID, "user", item.Message.CreatedAt, item.Message.Input)
		case item.Kind == "text" && item.Status == "completed":
			add(item.ID, "assistant", run.CreatedAt, item.Text)
		}
	}
	return rows
}

func extractPayloadMessages(run runSearchPayload) []runMessageRow {
	var rows []runMessageRow
	add := func(itemID, role, createdAt, text string) {
		if strings.TrimSpace(text) != "" {
			rows = append(rows, runMessageRow{
				ordinal:   len(rows),
				itemID:    itemID,
				role:      role,
				createdAt: createdAt,
				text:      text,
			})
		}
	}
	add("", "user", run.CreatedAt, run.Input)
	for _, item := range run.Items {
		switch {
		case item.Kind == "user" && item.Message != nil && item.Status == "completed":
			add(item.ID, "user", item.Message.CreatedAt, item.Message.Input)
		case item.Kind == "text" && item.Status == "completed":
			add(item.ID, "assistant", run.CreatedAt, item.Text)
		}
	}
	return rows
}

const messageSearchTriggersSQL = `
CREATE TRIGGER IF NOT EXISTS run_messages_ai AFTER INSERT ON run_messages BEGIN
  INSERT INTO run_messages_fts(rowid, text) VALUES (new.id, new.text);
END;
CREATE TRIGGER IF NOT EXISTS run_messages_ad AFTER DELETE ON run_messages BEGIN
  INSERT INTO run_messages_fts(run_messages_fts, rowid, text) VALUES ('delete', old.id, old.text);
END;
CREATE TRIGGER IF NOT EXISTS run_messages_au AFTER UPDATE OF text ON run_messages BEGIN
  INSERT INTO run_messages_fts(run_messages_fts, rowid, text) VALUES ('delete', old.id, old.text);
  INSERT INTO run_messages_fts(rowid, text) VALUES (new.id, new.text);
END;
CREATE TRIGGER IF NOT EXISTS runs_bd_messages BEFORE DELETE ON runs BEGIN
  DELETE FROM run_messages WHERE run_id = old.id;
END;`

func (s *Store) initMessageSearch() error {
	if _, err := s.DB.Exec(`
CREATE TABLE IF NOT EXISTS run_messages (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
  session_id TEXT NOT NULL,
  chat_id TEXT NOT NULL,
  agent_id TEXT NOT NULL,
  position INTEGER NOT NULL,
  ordinal INTEGER NOT NULL,
  item_id TEXT NOT NULL DEFAULT '',
  role TEXT NOT NULL,
  status TEXT NOT NULL,
  created_at TEXT NOT NULL,
  comparison_id TEXT NOT NULL DEFAULT '',
  text TEXT NOT NULL,
  UNIQUE(run_id, ordinal)
);
CREATE INDEX IF NOT EXISTS run_messages_position ON run_messages(position DESC, ordinal DESC);
CREATE INDEX IF NOT EXISTS run_messages_agent_position ON run_messages(agent_id, position DESC, ordinal DESC);
CREATE INDEX IF NOT EXISTS run_messages_chat_position ON run_messages(chat_id, position DESC, ordinal DESC);
CREATE INDEX IF NOT EXISTS run_messages_session_position ON run_messages(session_id, position DESC, ordinal DESC);
CREATE INDEX IF NOT EXISTS comparison_sessions_chat ON sessions(json_extract(data,'$.comparison.chatId'))
  WHERE json_type(data,'$.comparison')='object';
CREATE VIRTUAL TABLE IF NOT EXISTS run_messages_fts USING fts5(
  text,
  content='run_messages',
  content_rowid='id',
  tokenize='trigram'
);`); err != nil {
		return err
	}
	var done string
	if err := s.DB.QueryRow("SELECT value FROM settings WHERE key=?", messageSearchIndexedFlag).Scan(&done); err == nil && done == "1" {
		_, err := s.DB.Exec(messageSearchTriggersSQL)
		return err
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	ctx := context.Background()
	return s.Write(ctx, func(tx *sql.Tx) error {
		// Drop triggers before bulk backfill so FTS5 is built in a single compact
		// rebuild pass instead of per-row segment merges.
		if _, err := tx.Exec(`
DROP TRIGGER IF EXISTS run_messages_ai;
DROP TRIGGER IF EXISTS run_messages_ad;
DROP TRIGGER IF EXISTS run_messages_au;
DROP TRIGGER IF EXISTS runs_bd_messages;
DELETE FROM run_messages;`); err != nil {
			return err
		}
		stmt, err := tx.Prepare(`INSERT INTO run_messages(
  run_id, session_id, chat_id, agent_id, position, ordinal, item_id, role, status, created_at, comparison_id, text
) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()

		type rawRow struct {
			sequence  int64
			position  int64
			runID     string
			sessionID string
			chatID    string
			agentID   string
			status    string
			data      string
		}
		const batchSize = 200
		var lastSeq int64
		for {
			rows, err := tx.QueryContext(ctx, `SELECT sequence, position, id, session_id, chat_id, agent_id, status, data
FROM runs
WHERE sequence > ? AND position IS NOT NULL AND status NOT IN ('queued','steering','steered','cancelled')
ORDER BY sequence ASC
LIMIT ?`, lastSeq, batchSize)
			if err != nil {
				return err
			}
			var batch []rawRow
			for rows.Next() {
				var r rawRow
				if err := rows.Scan(&r.sequence, &r.position, &r.runID, &r.sessionID, &r.chatID, &r.agentID, &r.status, &r.data); err != nil {
					rows.Close()
					return err
				}
				batch = append(batch, r)
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			if err := rows.Close(); err != nil {
				return err
			}
			if len(batch) == 0 {
				break
			}
			for _, row := range batch {
				lastSeq = row.sequence
				var payload runSearchPayload
				if err := json.Unmarshal([]byte(row.data), &payload); err != nil {
					return err
				}
				if payload.Superseded || !searchableRunStatus(row.status) {
					continue
				}
				for _, msg := range extractPayloadMessages(payload) {
					if _, err := stmt.Exec(
						row.runID, row.sessionID, row.chatID, row.agentID, row.position,
						msg.ordinal, msg.itemID, msg.role, row.status, msg.createdAt, payload.ComparisonID, msg.text,
					); err != nil {
						return err
					}
				}
			}
			if len(batch) < batchSize {
				break
			}
		}
		if _, err := tx.Exec(`INSERT INTO run_messages_fts(run_messages_fts) VALUES('rebuild')`); err != nil {
			return err
		}
		if _, err := tx.Exec(messageSearchTriggersSQL); err != nil {
			return err
		}
		_, err = tx.Exec("INSERT INTO settings(key,value) VALUES(?,'1') ON CONFLICT(key) DO UPDATE SET value='1'", messageSearchIndexedFlag)
		return err
	})
}

func insertRunMessages(tx *sql.Tx, run model.Run, position int64, msgs []runMessageRow) error {
	for _, msg := range msgs {
		if _, err := tx.Exec(`INSERT INTO run_messages(
  run_id, session_id, chat_id, agent_id, position, ordinal, item_id, role, status, created_at, comparison_id, text
) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
			run.ID, run.SessionID, run.ChatID, run.AgentID, position,
			msg.ordinal, msg.itemID, msg.role, run.Status, msg.createdAt, run.ComparisonID, msg.text,
		); err != nil {
			return err
		}
	}
	return nil
}

func syncRunMessages(tx *sql.Tx, previous, run model.Run) error {
	prevEligible := previous.Sequence != 0 && searchableRun(previous)
	nextEligible := searchableRun(run)
	if !prevEligible && !nextEligible {
		return nil
	}
	if !nextEligible {
		_, err := tx.Exec("DELETE FROM run_messages WHERE run_id=?", run.ID)
		return err
	}
	position := run.Sequence
	if position <= 0 {
		var pos sql.NullInt64
		if err := tx.QueryRow("SELECT position FROM runs WHERE id=?", run.ID).Scan(&pos); err != nil {
			return err
		}
		if !pos.Valid {
			_, err := tx.Exec("DELETE FROM run_messages WHERE run_id=?", run.ID)
			return err
		}
		position = pos.Int64
	}
	nextMsgs := extractRunMessages(run)
	if !prevEligible {
		if _, err := tx.Exec("DELETE FROM run_messages WHERE run_id=?", run.ID); err != nil {
			return err
		}
		return insertRunMessages(tx, run, position, nextMsgs)
	}
	prevMsgs := extractRunMessages(previous)
	metaChanged := previous.SessionID != run.SessionID ||
		previous.ChatID != run.ChatID ||
		previous.AgentID != run.AgentID ||
		previous.Sequence != position ||
		previous.Status != run.Status ||
		previous.ComparisonID != run.ComparisonID
	if slices.Equal(prevMsgs, nextMsgs) {
		if !metaChanged {
			return nil
		}
		// Does not modify text, so run_messages_au does not touch FTS5.
		_, err := tx.Exec(
			"UPDATE run_messages SET session_id=?, chat_id=?, agent_id=?, position=?, status=?, comparison_id=? WHERE run_id=?",
			run.SessionID, run.ChatID, run.AgentID, position, run.Status, run.ComparisonID, run.ID,
		)
		return err
	}
	if len(nextMsgs) > len(prevMsgs) && slices.Equal(prevMsgs, nextMsgs[:len(prevMsgs)]) {
		if metaChanged && len(prevMsgs) > 0 {
			if _, err := tx.Exec(
				"UPDATE run_messages SET session_id=?, chat_id=?, agent_id=?, position=?, status=?, comparison_id=? WHERE run_id=?",
				run.SessionID, run.ChatID, run.AgentID, position, run.Status, run.ComparisonID, run.ID,
			); err != nil {
				return err
			}
		}
		return insertRunMessages(tx, run, position, nextMsgs[len(prevMsgs):])
	}
	if _, err := tx.Exec("DELETE FROM run_messages WHERE run_id=?", run.ID); err != nil {
		return err
	}
	return insertRunMessages(tx, run, position, nextMsgs)
}

func deleteSupersededRunMessages(tx *sql.Tx, from model.Run) error {
	_, err := tx.Exec(`DELETE FROM run_messages WHERE run_id IN (
  SELECT id FROM runs WHERE session_id=? AND position>=? AND status IN ('completed','failed','interrupted','paused')
)`, from.SessionID, from.Sequence)
	return err
}

func ftsTrigramPhrase(query string) string {
	return `"` + strings.ReplaceAll(query, `"`, `""`) + `"`
}

func hasNonASCIICasedRune(s string) bool {
	for _, r := range s {
		if r >= utf8.RuneSelf && (unicode.ToLower(r) != r || unicode.ToUpper(r) != r) {
			return true
		}
	}
	return false
}

func appendKindClause(b *strings.Builder, kind string) {
	switch kind {
	case "main":
		b.WriteString(" AND s.kind='main'")
	case "topic":
		b.WriteString(" AND s.kind='topic' AND json_type(s.data,'$.comparison') IS NULL")
	case "comparison":
		b.WriteString(" AND json_type(s.data,'$.comparison')='object'")
	}
}

// WalkSearchableMessages streams candidate messages matching filter in newest-first
// conversation order using the concurrent ReadDB pool and FTS5 trigram index.
func (s *Store) WalkSearchableMessages(ctx context.Context, filter MessageSearchFilter, visit func(IndexedMessage) (bool, error)) error {
	db := s.ReadDB()
	query := filter.Query
	useFTS := utf8.RuneCountInString(query) >= 3 && !strings.ContainsRune(query, 0)

	var sqlText strings.Builder
	var args []any
	if useFTS {
		sqlText.WriteString(`WITH hits AS MATERIALIZED (
  SELECT m.id
  FROM run_messages_fts f
  JOIN run_messages m ON m.id = f.rowid
  JOIN sessions s ON s.id = m.session_id
  WHERE f.text MATCH ?`)
		args = append(args, ftsTrigramPhrase(query))
		appendKindClause(&sqlText, filter.Kind)
		if filter.AgentID != "" {
			sqlText.WriteString(" AND m.agent_id=?")
			args = append(args, filter.AgentID)
		}
		if filter.ChatID != "" {
			if filter.IncludeComparisons {
				sqlText.WriteString(" AND (m.chat_id=? OR (json_type(s.data,'$.comparison')='object' AND json_extract(s.data,'$.comparison.chatId')=?))")
				args = append(args, filter.ChatID, filter.ChatID)
			} else {
				sqlText.WriteString(" AND m.chat_id=?")
				args = append(args, filter.ChatID)
			}
		}
		if filter.ExcludeRunID != "" {
			sqlText.WriteString(" AND m.run_id<>?")
			args = append(args, filter.ExcludeRunID)
		}
		sqlText.WriteString(`
  ORDER BY m.position DESC, m.run_id DESC, m.ordinal DESC
)
SELECT m.run_id, m.chat_id, m.session_id, s.kind, m.item_id, m.role, m.status, m.created_at, m.comparison_id, m.text
FROM hits
CROSS JOIN run_messages m ON m.id = hits.id
CROSS JOIN sessions s ON s.id = m.session_id`)
	} else {
		var compSessions []string
		if filter.ChatID != "" && filter.IncludeComparisons && filter.Kind != "main" {
			cRows, err := db.QueryContext(ctx,
				`SELECT id FROM sessions WHERE json_type(data,'$.comparison')='object' AND json_extract(data,'$.comparison.chatId')=?`,
				filter.ChatID,
			)
			if err != nil {
				return err
			}
			for cRows.Next() {
				var id string
				if err := cRows.Scan(&id); err != nil {
					cRows.Close()
					return err
				}
				compSessions = append(compSessions, id)
			}
			if err := cRows.Err(); err != nil {
				cRows.Close()
				return err
			}
			if err := cRows.Close(); err != nil {
				return err
			}
		}
		sqlText.WriteString(`SELECT m.run_id, m.chat_id, m.session_id, s.kind, m.item_id, m.role, m.status, m.created_at, m.comparison_id, m.text
FROM run_messages m
JOIN sessions s ON s.id = m.session_id
WHERE 1=1`)
		appendKindClause(&sqlText, filter.Kind)
		if filter.AgentID != "" {
			sqlText.WriteString(" AND m.agent_id=?")
			args = append(args, filter.AgentID)
		}
		if filter.ChatID != "" {
			if len(compSessions) == 0 {
				sqlText.WriteString(" AND m.chat_id=?")
				args = append(args, filter.ChatID)
			} else {
				sqlText.WriteString(" AND (m.chat_id=? OR m.session_id IN (")
				args = append(args, filter.ChatID)
				for i, id := range compSessions {
					if i > 0 {
						sqlText.WriteByte(',')
					}
					sqlText.WriteByte('?')
					args = append(args, id)
				}
				sqlText.WriteString("))")
			}
		}
		if filter.ExcludeRunID != "" {
			sqlText.WriteString(" AND m.run_id<>?")
			args = append(args, filter.ExcludeRunID)
		}
		if query != "" && !strings.ContainsRune(query, 0) && !hasNonASCIICasedRune(query) {
			if strings.ToLower(query) == strings.ToUpper(query) {
				sqlText.WriteString(" AND instr(m.text, ?) > 0")
				args = append(args, query)
			} else {
				sqlText.WriteString(" AND instr(lower(m.text), ?) > 0")
				args = append(args, strings.ToLower(query))
			}
		}
		sqlText.WriteString(" ORDER BY m.position DESC, m.ordinal DESC")
	}

	rows, err := db.QueryContext(ctx, sqlText.String(), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var msg IndexedMessage
		if err := rows.Scan(
			&msg.RunID, &msg.ChatID, &msg.SessionID, &msg.SessionKind,
			&msg.ItemID, &msg.Role, &msg.Status, &msg.CreatedAt, &msg.ComparisonID, &msg.Text,
		); err != nil {
			return err
		}
		more, err := visit(msg)
		if !more || err != nil {
			return err
		}
	}
	return rows.Err()
}
