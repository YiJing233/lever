// Package hub owns spaces, device memberships, node tunnels, hot cache, mailbox, and push.
package hub

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gofrs/flock"
	"github.com/google/uuid"
	"golang.org/x/crypto/argon2"
	"lever/internal/model"
	"lever/internal/pushclient"
	"lever/internal/realtime"
	p "lever/internal/remoteproto"
	_ "modernc.org/sqlite"
)

type Hub struct {
	db               *sql.DB
	readDB           *sql.DB
	dir              string
	lock             *flock.Flock
	identity         p.Identity
	key              ed25519.PrivateKey
	startedAt        int64
	mu               sync.Mutex
	links            map[deviceKey]*link
	nodeCursors      map[deviceKey]model.SyncCursor
	approvalCache    map[approvalKey]time.Time
	disconnectTimers map[deviceKey]*time.Timer
	wakes            map[string]chan struct{}
	authWake         chan struct{}
	nodesWake        chan struct{}
	limits           map[string]attempts
	noncesMu         sync.Mutex
	nonces           map[string]int64
	trustedProxies   []netip.Prefix
	tlsPin           string
	quicPort         int
	hashSlots        chan struct{}
	push                 *pushclient.Providers
	realtime             *realtime.Broker
	clearPendingSeq      atomic.Int64
	allowLoopbackWebPush bool
}
type deviceKey struct{ space, device string }
type attempts struct {
	count int
	until time.Time
}

func database(dir string) (*sql.DB, error) {
	return openDatabase(dir, false)
}

func openDatabase(dir string, readOnly bool) (*sql.DB, error) {
	path, err := filepath.Abs(filepath.Join(dir, "hub.db"))
	if err != nil {
		return nil, err
	}
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	rawQuery := "_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=temp_store(MEMORY)"
	maxOpen := 1
	if readOnly {
		rawQuery = "mode=ro&_pragma=busy_timeout(5000)&_pragma=query_only(1)&_pragma=temp_store(MEMORY)"
		maxOpen = 4
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: rawQuery}
	db, err := sql.Open("sqlite", u.String())
	if err == nil {
		db.SetMaxOpenConns(maxOpen)
	}
	return db, err
}

func (h *Hub) rdb() *sql.DB {
	if h.readDB != nil {
		return h.readDB
	}
	return h.db
}
func directoryLock(dir string) (*flock.Flock, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	l := flock.New(filepath.Join(dir, "hub.lock"))
	ok, err := l.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("Hub data directory is in use")
	}
	return l, nil
}
func Open(dir string) (*Hub, error) {
	l, err := directoryLock(dir)
	if err != nil {
		return nil, err
	}
	if err = finishRestore(dir); err != nil {
		l.Unlock()
		return nil, err
	}
	db, err := database(dir)
	if err != nil {
		l.Unlock()
		return nil, err
	}
	h := &Hub{db: db, dir: dir, lock: l, startedAt: time.Now().Unix(), links: make(map[deviceKey]*link), nodeCursors: make(map[deviceKey]model.SyncCursor), disconnectTimers: make(map[deviceKey]*time.Timer), wakes: make(map[string]chan struct{}), limits: make(map[string]attempts), nonces: make(map[string]int64), hashSlots: make(chan struct{}, 4)}
	if err = h.init(); err != nil {
		h.Close()
		return nil, err
	}
	if err = h.initRealtime(); err != nil {
		h.Close()
		return nil, err
	}
	if rdb, err := openDatabase(dir, true); err == nil {
		h.readDB = rdb
	}
	return h, nil
}
func (h *Hub) init() error {
	if _, err := h.db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		return err
	}
	var v int
	if err := h.db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v > 1 {
		return fmt.Errorf("Hub schema version %d is newer than this binary", v)
	}
	if err := write(h.db, func(tx *sql.Tx) error {
		if _, err := tx.Exec(schema); err != nil {
			return err
		}
		if err := ensureColumn(tx, "push_outbox", "source_page", "TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "devices", "node", "TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "devices", "desktop_active_until", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "push_devices", "silence_when_desktop_active", "INTEGER NOT NULL DEFAULT 1"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "push_devices", "notify_requests", "INTEGER NOT NULL DEFAULT 1"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "push_devices", "notify_results", "INTEGER NOT NULL DEFAULT 1"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "push_devices", "notify_failures", "INTEGER NOT NULL DEFAULT 1"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "push_devices", "live_activity_mode", "TEXT NOT NULL DEFAULT 'always'"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "push_devices", "live_activity_silence", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "push_devices", "live_start_token", "TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "push_devices", "last_start_sent", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "push_devices", "apns_env", "TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "push_devices", "locale", "TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "live_activity_devices", "apns_env", "TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "live_activity_devices", "locale", "TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "webpush_subscriptions", "locale", "TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "live_activities", "running_count", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "live_activities", "waiting_count", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "live_activities", "completed_count", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "live_activities", "failed_count", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "live_activities", "started_at", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "live_activities", "lifecycle", "TEXT NOT NULL DEFAULT 'active'"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "live_activities", "created_at", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "live_activities", "dismiss_at", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "live_activities", "last_apns_ts", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "live_activities", "alert_pending", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "live_activities", "apns_env", "TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
		if err := ensureColumn(tx, "cleared_cursors", "pending", "INTEGER NOT NULL DEFAULT 1"); err != nil {
			return err
		}
		var maxClearPending int64
		if err := tx.QueryRow("SELECT COALESCE(MAX(pending), 0) FROM cleared_cursors").Scan(&maxClearPending); err != nil {
			return err
		}
		h.clearPendingSeq.Store(maxClearPending)
		var legacyLAFK bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='live_activities' AND instr(sql,'push_devices')>0)").Scan(&legacyLAFK); err != nil {
			return err
		}
		if legacyLAFK {
			if _, err := tx.Exec(`
CREATE TABLE live_activities_new(space TEXT NOT NULL,recipient TEXT NOT NULL,activity TEXT NOT NULL,host TEXT NOT NULL,
 session TEXT NOT NULL,run TEXT NOT NULL,token TEXT NOT NULL UNIQUE,last_sent INTEGER NOT NULL DEFAULT 0,expires INTEGER NOT NULL,phase TEXT NOT NULL DEFAULT '',
 steps INTEGER NOT NULL DEFAULT 0,pending INTEGER NOT NULL DEFAULT 0,source_page TEXT NOT NULL DEFAULT '',due INTEGER NOT NULL DEFAULT 0,
 attempts INTEGER NOT NULL DEFAULT 0,revision INTEGER NOT NULL DEFAULT 0,
 running_count INTEGER NOT NULL DEFAULT 0,waiting_count INTEGER NOT NULL DEFAULT 0,completed_count INTEGER NOT NULL DEFAULT 0,failed_count INTEGER NOT NULL DEFAULT 0,started_at INTEGER NOT NULL DEFAULT 0,
 lifecycle TEXT NOT NULL DEFAULT 'active',created_at INTEGER NOT NULL DEFAULT 0,dismiss_at INTEGER NOT NULL DEFAULT 0,last_apns_ts INTEGER NOT NULL DEFAULT 0,alert_pending INTEGER NOT NULL DEFAULT 0,apns_env TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(space,recipient),
 FOREIGN KEY(space,recipient) REFERENCES devices(space_id,id) ON DELETE CASCADE);
INSERT INTO live_activities_new(space,recipient,activity,host,session,run,token,last_sent,expires,phase,steps,pending,source_page,due,attempts,revision,running_count,waiting_count,completed_count,failed_count,started_at,lifecycle,created_at,dismiss_at,last_apns_ts,alert_pending,apns_env)
SELECT space,recipient,activity,host,session,run,token,last_sent,expires,phase,steps,pending,source_page,due,attempts,revision,running_count,waiting_count,completed_count,failed_count,started_at,lifecycle,created_at,dismiss_at,last_apns_ts,alert_pending,apns_env FROM live_activities;
DROP TABLE live_activities;
ALTER TABLE live_activities_new RENAME TO live_activities;
CREATE INDEX IF NOT EXISTS live_activity_run ON live_activities(space,host,session,run);`); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO live_activity_devices(space_id,device_id,platform,start_token,mode,silence,last_start_sent,start_retry_after)
			SELECT space_id,device_id,platform,live_start_token,live_activity_mode,live_activity_silence,last_start_sent,0
			FROM push_devices WHERE platform='ios'`); err != nil {
			return err
		}
		// Purge legacy V0 archive tables now that peer_v1 + node_hot_pages is the sole sync model.
		if _, err := tx.Exec(`DROP TABLE IF EXISTS archive_updates; DROP TABLE IF EXISTS archive_streams; DROP TABLE IF EXISTS archive;`); err != nil {
			return err
		}
		return nil
	}); err != nil {
		return err
	}
	path := filepath.Join(h.dir, "identity", "hub.json")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		var count int
		if err = h.db.QueryRow("SELECT count(*) FROM users").Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			return errors.New("Hub identity missing; restore the database and identity together")
		}
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		raw, err = json.Marshal(diskIdentity{ID: p.NewID(), Key: key})
		if err != nil {
			return err
		}
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		if err = os.WriteFile(path+".tmp", raw, 0600); err != nil {
			return err
		}
		if err = os.Rename(path+".tmp", path); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	id, err := parseIdentity(raw)
	if err != nil {
		return err
	}
	h.identity = p.Identity{ID: id.ID, PublicKey: id.Key.Public().(ed25519.PublicKey)}
	h.key = id.Key
	if _, err = h.db.Exec("INSERT OR IGNORE INTO hub_identity VALUES(1,?)", id.ID); err != nil {
		return err
	}
	var stored string
	if err = h.db.QueryRow("SELECT id FROM hub_identity WHERE singleton=1").Scan(&stored); err != nil {
		return err
	}
	if stored != id.ID {
		return errors.New("Hub identity does not match its database")
	}
	return nil
}

type diskIdentity struct {
	ID     string
	Key    ed25519.PrivateKey
	TLSKey []byte `json:",omitempty"`
}

func (h *Hub) SetTLSPin(pin string) {
	h.mu.Lock()
	h.tlsPin = strings.TrimSpace(pin)
	h.mu.Unlock()
}

func (h *Hub) TLSPin() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.tlsPin
}

func (h *Hub) SetQUICPort(port int) {
	h.mu.Lock()
	h.quicPort = port
	h.mu.Unlock()
}

func (h *Hub) QUICPort() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.quicPort
}

func parseIdentity(raw []byte) (diskIdentity, error) {
	var id diskIdentity
	if err := json.Unmarshal(raw, &id); err != nil || id.ID == "" || len(id.Key) != ed25519.PrivateKeySize {
		return id, errors.New("invalid Hub identity")
	}
	return id, nil
}
func (h *Hub) Close() error {
	h.mu.Lock()
	for _, l := range h.links {
		l.close()
	}
	for k, t := range h.disconnectTimers {
		t.Stop()
		delete(h.disconnectTimers, k)
	}
	h.mu.Unlock()
	var rtErr error
	if h.realtime != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		rtErr = h.realtime.Close(ctx)
		cancel()
	}
	var readErr error
	if h.readDB != nil {
		readErr = h.readDB.Close()
	}
	return errors.Join(rtErr, readErr, h.db.Close(), h.lock.Unlock())
}
func write(db *sql.DB, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
func credentials(password string) (salt, verifier []byte, err error) {
	if len(password) < 12 || len(password) > 1024 {
		return nil, nil, errors.New("password must be between 12 and 1024 bytes")
	}
	salt = make([]byte, 16)
	rand.Read(salt)
	return salt, argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32), nil
}
func matches(password string, salt, verifier []byte) bool {
	return subtle.ConstantTimeCompare(argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32), verifier) == 1
}
func (h *Hub) Setup(user, password string) error {
	user = strings.TrimSpace(user)
	if user == "" || len(user) > 120 {
		return errors.New("invalid administrator name")
	}
	salt, verifier, err := credentials(password)
	if err != nil {
		return err
	}
	return write(h.db, func(tx *sql.Tx) error {
		var count int
		if err := tx.QueryRow("SELECT count(*) FROM users").Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return errors.New("administrator already initialized")
		}
		uid, sid := p.NewID(), p.NewID()
		if _, err := tx.Exec("INSERT INTO users VALUES(?,?,?,?)", uid, user, salt, verifier); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO spaces(id,name,kind) VALUES(?, 'Personal','personal')", sid); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO memberships VALUES(?,?,'owner')", sid, uid)
		return err
	})
}
func (h *Hub) SetTrustedProxies(raw string) error {
	var prefixes []netip.Prefix
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if strings.Contains(item, "/") {
			pfx, err := netip.ParsePrefix(item)
			if err != nil {
				return fmt.Errorf("invalid trusted proxy CIDR %q: %w", item, err)
			}
			prefixes = append(prefixes, pfx.Masked())
			continue
		}
		addr, err := netip.ParseAddr(item)
		if err != nil {
			return fmt.Errorf("invalid trusted proxy IP %q: %w", item, err)
		}
		prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
	}
	h.trustedProxies = prefixes
	return nil
}

func ResetPassword(dir, user, password string) error {
	user = strings.TrimSpace(user)
	salt, verifier, err := credentials(password)
	if err != nil {
		return err
	}
	db, err := database(dir)
	if err != nil {
		return err
	}
	defer db.Close()
	return write(db, func(tx *sql.Tx) error {
		var uid string
		if err := tx.QueryRow("SELECT id FROM users WHERE name=?", user).Scan(&uid); err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE users SET salt=?, verifier=? WHERE id=?", salt, verifier, uid); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM webpush_subscriptions WHERE user_id=?", uid); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM sessions WHERE user_id=?", uid)
		return err
	})
}
func (h *Hub) watch(space string) <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	ch := h.wakes[space]
	if ch == nil {
		ch = make(chan struct{})
		h.wakes[space] = ch
	}
	return ch
}
func (h *Hub) notify(space string) {
	h.mu.Lock()
	if ch := h.wakes[space]; ch != nil {
		close(ch)
		delete(h.wakes, space)
	}
	h.mu.Unlock()
	h.publishSpaceEvent(realtime.SpaceEvent{Type: "refresh", SpaceID: space})
}
func (h *Hub) watchAuth() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.authWake == nil {
		h.authWake = make(chan struct{})
	}
	return h.authWake
}
func (h *Hub) notifyAuth() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.authWake != nil {
		close(h.authWake)
		h.authWake = nil
	}
}
func (h *Hub) watchNodes() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.nodesWake == nil {
		h.nodesWake = make(chan struct{})
	}
	return h.nodesWake
}
func (h *Hub) notifyNodes() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.nodesWake != nil {
		close(h.nodesWake)
		h.nodesWake = nil
	}
}

type query interface {
	QueryRow(string, ...any) *sql.Row
	Query(string, ...any) (*sql.Rows, error)
}

func get[T any](q query, sql string, args ...any) (T, error) {
	var v T
	var b string
	if err := q.QueryRow(sql, args...).Scan(&b); err != nil {
		return v, err
	}
	err := json.Unmarshal([]byte(b), &v)
	return v, err
}

func list[T any](q query, sql string, args ...any) ([]T, error) {
	rows, err := q.Query(sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []T{}
	for rows.Next() {
		var raw string
		var v T
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &v); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

func encoded(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func validID(id string) bool { _, err := uuid.Parse(id); return len(id) == 36 && err == nil }

func ensureColumn(tx *sql.Tx, table, column, def string) error {
	rows, err := tx.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = tx.Exec("ALTER TABLE " + table + " ADD COLUMN " + column + " " + def)
	return err
}

const schema = `
CREATE TABLE IF NOT EXISTS hub_identity(singleton INTEGER PRIMARY KEY CHECK(singleton=1),id TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS users(id TEXT PRIMARY KEY,name TEXT NOT NULL UNIQUE,salt BLOB NOT NULL,verifier BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS spaces(id TEXT PRIMARY KEY,name TEXT NOT NULL,kind TEXT NOT NULL CHECK(kind IN ('personal','team')),policy INTEGER NOT NULL DEFAULT 1);
CREATE TABLE IF NOT EXISTS memberships(space_id TEXT REFERENCES spaces(id),user_id TEXT REFERENCES users(id),role TEXT NOT NULL,PRIMARY KEY(space_id,user_id));
CREATE TABLE IF NOT EXISTS sessions(id TEXT PRIMARY KEY, token TEXT NOT NULL UNIQUE, user_id TEXT NOT NULL REFERENCES users(id),expires INTEGER NOT NULL,agent TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS tickets(digest TEXT PRIMARY KEY,space_id TEXT NOT NULL,user_id TEXT NOT NULL,role TEXT NOT NULL,expires INTEGER NOT NULL,FOREIGN KEY(space_id,user_id) REFERENCES memberships);
CREATE TABLE IF NOT EXISTS devices(space_id TEXT NOT NULL, id TEXT NOT NULL, user_id TEXT NOT NULL, name TEXT NOT NULL,platform TEXT NOT NULL,role TEXT NOT NULL,pub BLOB NOT NULL,token TEXT UNIQUE,draining INTEGER NOT NULL DEFAULT 0,revoked INTEGER NOT NULL DEFAULT 0,seen INTEGER NOT NULL DEFAULT 0,epoch TEXT NOT NULL DEFAULT '',generation INTEGER NOT NULL DEFAULT 0,version INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(space_id,id),FOREIGN KEY(space_id,user_id) REFERENCES memberships);
CREATE TRIGGER IF NOT EXISTS drain_policy AFTER UPDATE OF draining ON devices WHEN NEW.draining<>OLD.draining BEGIN UPDATE spaces SET policy=policy+1 WHERE id=NEW.space_id; END;
CREATE TRIGGER IF NOT EXISTS device_policy AFTER UPDATE OF revoked,role,token ON devices BEGIN UPDATE spaces SET policy=policy+1 WHERE id=NEW.space_id; END;
CREATE TABLE IF NOT EXISTS nonces(token TEXT NOT NULL,nonce TEXT NOT NULL,expires INTEGER NOT NULL,PRIMARY KEY(token,nonce));
CREATE INDEX IF NOT EXISTS nonce_expiry ON nonces(expires);
CREATE TABLE IF NOT EXISTS node_hot_pages(space_id TEXT NOT NULL,device_id TEXT NOT NULL,path TEXT NOT NULL,epoch TEXT NOT NULL,revision INTEGER NOT NULL,data BLOB NOT NULL,PRIMARY KEY(space_id,device_id,path),FOREIGN KEY(space_id,device_id) REFERENCES devices ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS push_devices(space_id TEXT NOT NULL,device_id TEXT NOT NULL,platform TEXT NOT NULL,token TEXT NOT NULL,seal_key BLOB NOT NULL,PRIMARY KEY(space_id,device_id),UNIQUE(platform,token),FOREIGN KEY(space_id,device_id) REFERENCES devices);
CREATE TABLE IF NOT EXISTS live_activity_devices(space_id TEXT NOT NULL,device_id TEXT NOT NULL,platform TEXT NOT NULL DEFAULT 'ios',start_token TEXT NOT NULL DEFAULT '',mode TEXT NOT NULL DEFAULT 'always',silence INTEGER NOT NULL DEFAULT 0,last_start_sent INTEGER NOT NULL DEFAULT 0,start_retry_after INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(space_id,device_id),FOREIGN KEY(space_id,device_id) REFERENCES devices(space_id,id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS live_activities(space TEXT NOT NULL,recipient TEXT NOT NULL,activity TEXT NOT NULL,host TEXT NOT NULL,
 session TEXT NOT NULL,run TEXT NOT NULL,token TEXT NOT NULL UNIQUE,last_sent INTEGER NOT NULL DEFAULT 0,expires INTEGER NOT NULL,phase TEXT NOT NULL DEFAULT '',
 steps INTEGER NOT NULL DEFAULT 0,pending INTEGER NOT NULL DEFAULT 0,source_page TEXT NOT NULL DEFAULT '',due INTEGER NOT NULL DEFAULT 0,
 attempts INTEGER NOT NULL DEFAULT 0,revision INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(space,recipient),
 FOREIGN KEY(space,recipient) REFERENCES devices(space_id,id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS live_activity_run ON live_activities(space,host,session,run);
CREATE TABLE IF NOT EXISTS hub_live_runs(space_id TEXT NOT NULL,host_id TEXT NOT NULL,run_id TEXT NOT NULL,session_id TEXT NOT NULL,phase TEXT NOT NULL,pending INTEGER NOT NULL DEFAULT 0,started_at INTEGER NOT NULL DEFAULT 0,updated_at INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(space_id,host_id,run_id),FOREIGN KEY(space_id,host_id) REFERENCES devices(space_id,id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS hub_live_runs_space ON hub_live_runs(space_id,phase,updated_at);
CREATE TABLE IF NOT EXISTS push_outbox(id INTEGER PRIMARY KEY,space_id TEXT NOT NULL,recipient TEXT NOT NULL,host TEXT NOT NULL,kind TEXT NOT NULL,object TEXT NOT NULL,status TEXT NOT NULL,due INTEGER NOT NULL,expires INTEGER NOT NULL,attempts INTEGER NOT NULL DEFAULT 0,UNIQUE(space_id,recipient,host,kind,object),FOREIGN KEY(space_id,recipient) REFERENCES push_devices ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS push_due ON push_outbox(due,id);
CREATE TRIGGER IF NOT EXISTS revoke_push AFTER UPDATE OF revoked,token ON devices WHEN NEW.revoked OR NEW.token IS NOT OLD.token BEGIN DELETE FROM push_devices WHERE space_id=NEW.space_id AND device_id=NEW.id; END;
CREATE TRIGGER IF NOT EXISTS revoke_live_activity AFTER UPDATE OF revoked,token ON devices WHEN NEW.revoked OR NEW.token IS NOT OLD.token BEGIN DELETE FROM live_activity_devices WHERE space_id=NEW.space_id AND device_id=NEW.id; DELETE FROM live_activities WHERE space=NEW.space_id AND recipient=NEW.id; END;
DROP TABLE IF EXISTS receipts;
DROP TABLE IF EXISTS dispatches;
DROP TABLE IF EXISTS tasks;
CREATE TABLE IF NOT EXISTS read_cursors(space_id TEXT NOT NULL,user_id TEXT NOT NULL,device_id TEXT NOT NULL,session_id TEXT NOT NULL,sequence INTEGER NOT NULL,PRIMARY KEY(space_id,user_id,device_id,session_id),FOREIGN KEY(space_id,device_id) REFERENCES devices);
CREATE TABLE IF NOT EXISTS cleared_cursors(space_id TEXT NOT NULL,user_id TEXT NOT NULL,device_id TEXT NOT NULL,session_id TEXT NOT NULL,sequence INTEGER NOT NULL,pending INTEGER NOT NULL DEFAULT 1,PRIMARY KEY(space_id,user_id,device_id,session_id),FOREIGN KEY(space_id,device_id) REFERENCES devices);
CREATE TABLE IF NOT EXISTS mailbox(seq INTEGER PRIMARY KEY AUTOINCREMENT,space_id TEXT NOT NULL,node_id TEXT NOT NULL,id TEXT NOT NULL,user_id TEXT NOT NULL,origin TEXT NOT NULL,data TEXT NOT NULL,status TEXT NOT NULL DEFAULT 'queued',result TEXT NOT NULL DEFAULT '',created INTEGER NOT NULL,expires INTEGER NOT NULL,UNIQUE(space_id,node_id,id),FOREIGN KEY(space_id,node_id) REFERENCES devices ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS mailbox_queue ON mailbox(space_id,node_id,status,seq);
CREATE TABLE IF NOT EXISTS mailbox_assets(space_id TEXT NOT NULL,node_id TEXT NOT NULL,hash TEXT NOT NULL,name TEXT NOT NULL,size INTEGER NOT NULL,used INTEGER NOT NULL DEFAULT 0,expires INTEGER NOT NULL,PRIMARY KEY(space_id,node_id,hash),FOREIGN KEY(space_id,node_id) REFERENCES devices ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS webpush_vapid(singleton INTEGER PRIMARY KEY CHECK(singleton=1),private_key BLOB NOT NULL,public_key BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS webpush_subscriptions(user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,session_id TEXT NOT NULL,endpoint TEXT NOT NULL,p256dh TEXT NOT NULL,auth TEXT NOT NULL,notify_requests INTEGER NOT NULL DEFAULT 1,notify_results INTEGER NOT NULL DEFAULT 1,notify_failures INTEGER NOT NULL DEFAULT 1,updated_at INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(user_id,session_id));
CREATE TABLE IF NOT EXISTS webpush_sent(user_id TEXT NOT NULL,host TEXT NOT NULL,kind TEXT NOT NULL,object TEXT NOT NULL,status TEXT NOT NULL,sent_at INTEGER NOT NULL,PRIMARY KEY(user_id,host,kind,object,status));
PRAGMA user_version=1;`
