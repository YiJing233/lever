package hub

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	p "lever/internal/remoteproto"
)

// The mailbox holds Works changes for an offline Owner. The Hub checks only
// the route, the sender's ownership and the Owner's last advertised grant;
// the Owner repeats every access check when it applies a change.
const (
	mailboxTTL        = 7 * 24 * 60 * 60
	maxMailboxPending = 500
	maxMailboxAssets  = 200 << 20
	maxAssetBody      = p.MaxMailboxAsset*4/3 + 64<<10
)

func (h *Hub) mailboxRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /api/spaces/{space}/outbox/{node}", h.handler("controller", h.submitMailbox))
	m.HandleFunc("GET /api/spaces/{space}/outbox/{node}", h.handler("controller", h.sentMailbox))
	m.HandleFunc("DELETE /api/spaces/{space}/outbox/{node}/{id}", h.handler("controller", h.forgetMailbox))
	m.HandleFunc("PUT /api/spaces/{space}/outbox/{node}/assets/{hash}", h.handler("controller", h.putMailboxAsset))
	m.HandleFunc("GET /api/spaces/{space}/mailbox", h.handler("executor", h.pendingMailbox))
	m.HandleFunc("GET /api/spaces/{space}/mailbox/assets/{hash}", h.handler("executor", h.mailboxAsset))
	m.HandleFunc("POST /api/spaces/{space}/mailbox/{id}", h.handler("executor", h.mailboxResult))
}

// mailboxOwner resolves a personal executor of the sender and its grant.
func (h *Hub) mailboxOwner(r *http.Request, a principal) (deviceKey, p.NodeDescriptor, error) {
	k := deviceKey{r.PathValue("space"), r.PathValue("node")}
	var raw string
	var n p.NodeDescriptor
	err := h.db.QueryRowContext(r.Context(), `SELECT d.node FROM devices d JOIN spaces s ON s.id=d.space_id
		WHERE d.space_id=? AND d.id=? AND d.user_id=? AND s.kind='personal' AND d.revoked=0 AND d.role IN ('workstation','executor')`,
		k.space, k.device, a.user).Scan(&raw)
	if err != nil {
		return k, n, err
	}
	if json.Unmarshal([]byte(raw), &n) != nil || !n.Supports(p.FeatureMailbox) {
		return k, n, problem{426, "target device needs a Lever upgrade"}
	}
	return k, n, nil
}

func (h *Hub) assetPath(k deviceKey, hash string) string {
	return filepath.Join(h.dir, "mailbox", k.space, k.device, hash)
}

func validHash(hash string) bool {
	b, err := hex.DecodeString(hash)
	return err == nil && len(b) == sha256.Size && hex.EncodeToString(b) == hash
}

// pruneMailbox drops expired changes and assets no queued change refers to.
func (h *Hub) pruneMailbox(k deviceKey) error {
	now := time.Now().Unix()
	if _, err := h.db.Exec("DELETE FROM mailbox WHERE space_id=? AND node_id=? AND expires<?", k.space, k.device, now); err != nil {
		return err
	}
	rows, err := h.db.Query(`SELECT a.hash FROM mailbox_assets a WHERE a.space_id=?1 AND a.node_id=?2 AND (a.expires<?3 OR (a.used AND NOT EXISTS(
		SELECT 1 FROM mailbox m, json_each(m.data,'$.assets') j WHERE m.space_id=?1 AND m.node_id=?2 AND m.status='queued' AND j.value=a.hash)))`, k.space, k.device, now)
	if err != nil {
		return err
	}
	var stale []string
	for rows.Next() {
		var hash string
		if err = rows.Scan(&hash); err != nil {
			rows.Close()
			return err
		}
		stale = append(stale, hash)
	}
	rows.Close()
	for _, hash := range stale {
		if err = os.Remove(h.assetPath(k, hash)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if _, err = h.db.Exec("DELETE FROM mailbox_assets WHERE space_id=? AND node_id=? AND hash=?", k.space, k.device, hash); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (h *Hub) putMailboxAsset(w http.ResponseWriter, r *http.Request, a principal) error {
	k, _, err := h.mailboxOwner(r, a)
	if err != nil {
		return err
	}
	hash := r.PathValue("hash")
	var in p.MailboxAsset
	if err = read(r, &in); err != nil {
		return err
	}
	sum := sha256.Sum256(in.Data)
	if !validHash(hash) || hex.EncodeToString(sum[:]) != hash || len(in.Data) == 0 || len(in.Data) > p.MaxMailboxAsset {
		return invalid("upload one nonempty attachment up to 20 MiB matching its hash")
	}
	if err = h.pruneMailbox(k); err != nil {
		return err
	}
	var total int64
	if err = h.db.QueryRow("SELECT coalesce(sum(size),0) FROM mailbox_assets WHERE space_id=? AND node_id=? AND hash<>?", k.space, k.device, hash).Scan(&total); err != nil {
		return err
	}
	if total+int64(len(in.Data)) > maxMailboxAssets {
		return problem{507, "attachments waiting for this device exceed 200 MiB"}
	}
	path := h.assetPath(k, hash)
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if err = os.WriteFile(path+".tmp", in.Data, 0600); err != nil {
		return err
	}
	if err = os.Rename(path+".tmp", path); err != nil {
		return err
	}
	_, err = h.db.Exec(`INSERT INTO mailbox_assets(space_id,node_id,hash,name,size,expires) VALUES(?,?,?,?,?,?)
		ON CONFLICT DO UPDATE SET expires=excluded.expires`, k.space, k.device, hash, filepath.Base(in.Name), len(in.Data), time.Now().Unix()+mailboxTTL)
	if err != nil {
		return err
	}
	return send(w, true)
}

func (h *Hub) submitMailbox(w http.ResponseWriter, r *http.Request, a principal) error {
	k, n, err := h.mailboxOwner(r, a)
	if err != nil {
		return err
	}
	var in p.MailboxRequest
	if err = read(r, &in); err != nil {
		return err
	}
	if !validID(in.ID) || !p.MailboxAllows(in.Method, in.Path) {
		return invalid("this change cannot wait for an offline device")
	}
	if !n.AccessLevel.Allows(p.AccessWorkspace) || p.MailboxWritesNotes(in.Path) && n.ReadOnlyFS {
		return denied
	}
	if err = h.pruneMailbox(k); err != nil {
		return err
	}
	data := encoded(in)
	err = write(h.db, func(tx *sql.Tx) error {
		var previous string
		switch err := tx.QueryRow("SELECT data FROM mailbox WHERE space_id=? AND node_id=? AND id=?", k.space, k.device, in.ID).Scan(&previous); {
		case err == nil && previous == data:
			return nil
		case err == nil:
			return conflict("change ID already used")
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		var pending int
		if err := tx.QueryRow("SELECT count(*) FROM mailbox WHERE space_id=? AND node_id=? AND status='queued'", k.space, k.device).Scan(&pending); err != nil {
			return err
		}
		if pending >= maxMailboxPending {
			return problem{507, "too many changes are waiting for this device"}
		}
		for _, hash := range in.Assets {
			var exists bool
			if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM mailbox_assets WHERE space_id=? AND node_id=? AND hash=?)", k.space, k.device, hash).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return invalid("upload the attachments first")
			}
		}
		if _, err := tx.Exec("UPDATE mailbox_assets SET used=1 WHERE space_id=? AND node_id=? AND hash IN (SELECT value FROM json_each(?))", k.space, k.device, encoded(in.Assets)); err != nil {
			return err
		}
		now := time.Now().Unix()
		_, err := tx.Exec("INSERT INTO mailbox(space_id,node_id,id,user_id,origin,data,created,expires) VALUES(?,?,?,?,?,?,?,?)",
			k.space, k.device, in.ID, a.user, a.device, data, now, now+mailboxTTL)
		return err
	})
	if err != nil {
		return err
	}
	h.mu.Lock()
	l := h.links[k]
	h.mu.Unlock()
	if l != nil {
		_ = l.send(p.Frame{Type: "mailbox", SpaceID: k.space, DeviceID: k.device})
	}
	item, err := get[p.MailboxItem](h.db, "SELECT "+mailboxColumns+" FROM mailbox WHERE space_id=? AND node_id=? AND id=?", k.space, k.device, in.ID)
	if err != nil {
		return err
	}
	return send(w, item)
}

const mailboxColumns = `json_patch(data,json_object('seq',seq,'userId',user_id,'originDeviceId',origin,'status',status,'createdAt',created,
	'result',CASE WHEN result='' THEN NULL ELSE json(result) END))`

func (h *Hub) sendMailbox(w http.ResponseWriter, query string, args ...any) error {
	items, err := list[p.MailboxItem](h.db, query, args...)
	if err != nil {
		return err
	}
	return send(w, items)
}

func (h *Hub) sentMailbox(w http.ResponseWriter, r *http.Request, a principal) error {
	k, _, err := h.mailboxOwner(r, a)
	if err != nil {
		return err
	}
	if err = h.pruneMailbox(k); err != nil {
		return err
	}
	return h.sendMailbox(w, "SELECT "+mailboxColumns+" FROM mailbox WHERE space_id=? AND node_id=? AND origin=? ORDER BY seq", k.space, k.device, a.device)
}

func (h *Hub) forgetMailbox(w http.ResponseWriter, r *http.Request, a principal) error {
	k, _, err := h.mailboxOwner(r, a)
	if err != nil {
		return err
	}
	_, err = h.db.Exec("DELETE FROM mailbox WHERE space_id=? AND node_id=? AND id=? AND origin=? AND status<>'queued'", k.space, k.device, r.PathValue("id"), a.device)
	if err != nil {
		return err
	}
	return send(w, true)
}

func (h *Hub) pendingMailbox(w http.ResponseWriter, _ *http.Request, a principal) error {
	return h.sendMailbox(w, "SELECT "+mailboxColumns+" FROM mailbox WHERE space_id=? AND node_id=? AND status='queued' ORDER BY seq LIMIT 100", a.space, a.device)
}

func (h *Hub) mailboxAsset(w http.ResponseWriter, r *http.Request, a principal) error {
	k, hash := deviceKey{a.space, a.device}, r.PathValue("hash")
	var name string
	if err := h.db.QueryRow("SELECT name FROM mailbox_assets WHERE space_id=? AND node_id=? AND hash=?", k.space, k.device, hash).Scan(&name); err != nil {
		return err
	}
	data, err := os.ReadFile(h.assetPath(k, hash))
	if err != nil {
		return err
	}
	return send(w, p.MailboxAsset{Name: name, Data: data})
}

func (h *Hub) mailboxResult(w http.ResponseWriter, r *http.Request, a principal) error {
	var in struct {
		Status string          `json:"status"`
		Result p.MailboxResult `json:"result"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	switch in.Status {
	case "applied", "conflict", "rejected":
	default:
		return invalid("invalid mailbox result")
	}
	res, err := h.db.Exec("UPDATE mailbox SET status=?,result=? WHERE space_id=? AND node_id=? AND id=? AND status='queued'", in.Status, encoded(in.Result), a.space, a.device, r.PathValue("id"))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		h.notify(a.space)
	}
	if err = h.pruneMailbox(deviceKey{a.space, a.device}); err != nil {
		return err
	}
	return send(w, true)
}
