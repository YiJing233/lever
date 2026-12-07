package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestOpenDropsLegacyRemoteSyncTablesAndTriggers(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "lever.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
CREATE TABLE agents(id TEXT PRIMARY KEY,data TEXT NOT NULL);
CREATE TABLE runs(sequence INTEGER PRIMARY KEY AUTOINCREMENT,id TEXT NOT NULL UNIQUE,session_id TEXT NOT NULL,chat_id TEXT NOT NULL,agent_id TEXT NOT NULL,command_id TEXT NOT NULL UNIQUE,input_hash TEXT NOT NULL,status TEXT NOT NULL,data TEXT NOT NULL);
CREATE TRIGGER share_agents_INSERT AFTER INSERT ON agents BEGIN SELECT 1; END;
CREATE TRIGGER share_runs_UPDATE AFTER UPDATE ON runs BEGIN SELECT 1; END;
CREATE TRIGGER share_runs_session_UPDATE AFTER UPDATE ON runs BEGIN SELECT 1; END;
CREATE TABLE remote_memberships(hub TEXT,space TEXT,origin TEXT,credential TEXT,epoch TEXT,version INTEGER,acked INTEGER,lan INTEGER,policy INTEGER,PRIMARY KEY(hub,space));
CREATE TABLE remote_trusted_controllers(hub TEXT NOT NULL,space TEXT NOT NULL,controller TEXT NOT NULL,pub BLOB NOT NULL,name TEXT NOT NULL,PRIMARY KEY(hub,space,controller));
CREATE TABLE shared_sync_log(hub TEXT,space TEXT,kind TEXT,object_id TEXT,version INTEGER,PRIMARY KEY(hub,space,kind,object_id));
CREATE TABLE remote_replay_bounds(hub TEXT,space TEXT,floor INTEGER,PRIMARY KEY(hub,space));
CREATE TABLE lan_proposals(hub TEXT,space TEXT,id TEXT,command TEXT,receipt TEXT,expires INTEGER,policy INTEGER,published INTEGER,PRIMARY KEY(hub,space,id));
CREATE TABLE remote_private_chats(hub TEXT,space TEXT,controller TEXT,chat TEXT,PRIMARY KEY(hub,space,controller,chat));
CREATE TABLE remote_note_tasks(note_id TEXT,hub TEXT,space TEXT,task_id TEXT,PRIMARY KEY(note_id,hub,space));
CREATE TABLE remote_control_permissions(hub TEXT,space TEXT,controller TEXT,agent_id TEXT,action TEXT,PRIMARY KEY(hub,space,controller,agent_id,action));
INSERT INTO remote_memberships VALUES('h','s','http://x','{}','epoch',12,7,1,3);
INSERT INTO remote_trusted_controllers VALUES('h','s','c1',X'01','Phone');
INSERT INTO shared_sync_log VALUES('h','s','session','old-topic',12);`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	var legacyTables int
	if err := s.DB.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN (
		'shared_sync_log','remote_replay_bounds','lan_proposals','remote_private_chats','remote_note_tasks','remote_control_permissions'
	)`).Scan(&legacyTables); err != nil || legacyTables != 0 {
		t.Fatalf("expected all legacy tables dropped, got %d (%v)", legacyTables, err)
	}
	var legacyTriggers int
	if err := s.DB.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='trigger' AND name LIKE 'share_%'`).Scan(&legacyTriggers); err != nil || legacyTriggers != 0 {
		t.Fatalf("expected all share_* triggers dropped, got %d (%v)", legacyTriggers, err)
	}
	var epoch string
	if err := s.DB.QueryRow(`SELECT epoch FROM remote_memberships WHERE hub='h' AND space='s'`).Scan(&epoch); err != nil || epoch != "epoch" {
		t.Fatalf("expected remote_memberships preserved, got %q (%v)", epoch, err)
	}
	var hasExposeAll, hasAllowDelegation bool
	if err := s.DB.QueryRow(`SELECT
		EXISTS(SELECT 1 FROM pragma_table_info('remote_memberships') WHERE name='expose_all'),
		EXISTS(SELECT 1 FROM pragma_table_info('remote_memberships') WHERE name='allow_delegation')`).Scan(&hasExposeAll, &hasAllowDelegation); err != nil || !hasExposeAll || !hasAllowDelegation {
		t.Fatalf("expected upgraded membership columns, got expose_all=%v allow_delegation=%v (%v)", hasExposeAll, hasAllowDelegation, err)
	}
	var ctrl string
	if err := s.DB.QueryRow(`SELECT name FROM remote_trusted_controllers WHERE controller='c1'`).Scan(&ctrl); err != nil || ctrl != "Phone" {
		t.Fatalf("expected trusted controller preserved, got %q (%v)", ctrl, err)
	}
}
