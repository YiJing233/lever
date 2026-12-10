package store

import (
	"database/sql"
	"fmt"
)

// WorksEventTypes lists the events that change Works or Automations.
const WorksEventTypes = `'issues','task-note','note-handover','task-bookmark-note','work-items','external-tasks','task-workflow','task-triage','task-views','task-deadlines','task-reminder-settings','task-dispatch-settings','task-sources','task-notes-directory','automations','automation-runs','automation-memory'`

// Only structural changes and status transitions advance the hot window.
// Token deltas update runs.data and never schedule a Hub write.
func initPeerCheckpoints(tx *sql.Tx) error {
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS peer_clock(singleton INTEGER PRIMARY KEY, revision INTEGER NOT NULL, visibility INTEGER NOT NULL);
		INSERT OR IGNORE INTO peer_clock(singleton,revision,visibility) VALUES(1,1,1);
		CREATE TABLE IF NOT EXISTS peer_chat_revisions(chat_id TEXT PRIMARY KEY REFERENCES chats ON DELETE CASCADE,revision INTEGER NOT NULL);
		CREATE TABLE IF NOT EXISTS peer_session_revisions(session_id TEXT PRIMARY KEY REFERENCES sessions ON DELETE CASCADE,revision INTEGER NOT NULL);
		DROP TRIGGER IF EXISTS peer_index_run; DROP TRIGGER IF EXISTS peer_index_run_state;
		DROP TRIGGER IF EXISTS peer_index_request; DROP TRIGGER IF EXISTS peer_index_answer;
		DROP TRIGGER IF EXISTS peer_index_request_timeout; DROP TRIGGER IF EXISTS peer_index_activity`); err != nil {
		return err
	}
	// Works changes are file and table writes announced as events. Their
	// revision lets the Hub refresh its offline copy of the board.
	var hasWorks bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('peer_clock') WHERE name='works')").Scan(&hasWorks); err != nil {
		return err
	}
	if !hasWorks {
		if _, err := tx.Exec("ALTER TABLE peer_clock ADD COLUMN works INTEGER NOT NULL DEFAULT 1"); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DROP TRIGGER IF EXISTS peer_index_works;
		CREATE TRIGGER peer_index_works AFTER INSERT ON events
		WHEN json_extract(NEW.data,'$.type') IN (` + WorksEventTypes + `)
		BEGIN UPDATE peer_clock SET works=works+1 WHERE singleton=1; END`); err != nil {
		return err
	}
	for _, v := range []struct {
		name, table, event, when, chat string
		privacy                        bool
	}{
		{"new_agent", "agents", "INSERT", "", "", false}, {"agent", "agents", "UPDATE", "", "", true}, {"drop_agent", "agents", "DELETE", "", "", true},
		{"new_chat", "chats", "INSERT", "", "NEW.id", false}, {"drop_chat", "chats", "DELETE", "", "", true},
		{"chat", "chats", "UPDATE OF data", " WHEN json_extract(NEW.data,'$.title') IS NOT json_extract(OLD.data,'$.title')", "NEW.id", false},
		{"visibility", "chats", "UPDATE OF data", " WHEN json_extract(NEW.data,'$.localOnly') IS NOT json_extract(OLD.data,'$.localOnly') OR json_extract(NEW.data,'$.sharedScope') IS NOT json_extract(OLD.data,'$.sharedScope')", "NEW.id", true},
		{"expose", "hub_exposed_agents", "INSERT", "", "", true}, {"hide", "hub_exposed_agents", "DELETE", "", "", true},
		{"strategy", "remote_memberships", "UPDATE OF expose_all", " WHEN NEW.expose_all<>OLD.expose_all", "", true},
		{"access", "remote_access", "UPDATE", "", "", true},
		{"run", "runs", "INSERT", "", "NEW.chat_id", false}, {"run_state", "runs", "UPDATE OF status", " WHEN NEW.status<>OLD.status", "NEW.chat_id", false},
		{"request", "requests", "INSERT", "", "NEW.chat_id", false}, {"answer", "requests", "UPDATE OF status", " WHEN NEW.status<>OLD.status", "NEW.chat_id", false},
		{"request_timeout", "requests", "UPDATE OF data", " WHEN json_extract(NEW.data,'$.expiresAt') IS NOT json_extract(OLD.data,'$.expiresAt')", "NEW.chat_id", false},
		{"activity", "sessions", "UPDATE OF activity", " WHEN json_remove(OLD.activity,'$.preview','$.messageAt') IS NOT json_remove(NEW.activity,'$.preview','$.messageAt')", "", false},
		{"session_title", "sessions", "UPDATE OF data", " WHEN NEW.data->>'$.title' IS NOT OLD.data->>'$.title'", "NEW.chat_id", false},
	} {
		body := "UPDATE peer_clock SET revision=revision+1"
		if v.privacy {
			body += ",visibility=visibility+1"
		}
		body += " WHERE singleton=1;"
		if v.chat != "" {
			body += fmt.Sprintf("INSERT INTO peer_chat_revisions SELECT %s,revision FROM peer_clock WHERE singleton=1 ON CONFLICT(chat_id) DO UPDATE SET revision=excluded.revision;", v.chat)
		}
		var session string
		switch v.table {
		case "runs":
			session = "NEW.session_id"
		case "requests":
			session = "(SELECT session_id FROM runs WHERE id=NEW.run_id)"
		}
		if session != "" {
			body += fmt.Sprintf("INSERT INTO peer_session_revisions SELECT %s,revision FROM peer_clock WHERE singleton=1 ON CONFLICT(session_id) DO UPDATE SET revision=excluded.revision;", session)
		}
		query := fmt.Sprintf("CREATE TRIGGER IF NOT EXISTS peer_index_%s AFTER %s ON %s%s BEGIN %s END", v.name, v.event, v.table, v.when, body)
		if _, err := tx.Exec(query); err != nil {
			return err
		}
	}
	return nil
}
