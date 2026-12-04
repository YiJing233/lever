package hub

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	p "lever/internal/remoteproto"
	"lever/internal/tunnelmux"
)

type link struct {
	checkpoint chan struct{}
	ended      chan struct{}
	session    tunnelmux.Session
	ctrl       *tunnelmux.ControlConn
	generation int64
	probes     sync.Map
}

func (l *link) send(f p.Frame) error {
	if l == nil || l.ctrl == nil {
		return errors.New("device offline")
	}
	return l.ctrl.WriteFrame(f)
}

func (l *link) close() {
	if l == nil {
		return
	}
	if l.ctrl != nil {
		_ = l.ctrl.Close()
	}
	if l.session != nil {
		_ = l.session.Close()
	}
}

func (h *Hub) online(k deviceKey) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	l := h.links[k]
	return l != nil && l.session != nil
}

func (h *Hub) tunnelOnline(k deviceKey) bool {
	return h.online(k)
}

func (h *Hub) disconnect(k deviceKey) {
	h.mu.Lock()
	l := h.links[k]
	delete(h.links, k)
	h.mu.Unlock()
	if l != nil {
		l.close()
		h.notifyNodes()
	}
}

// serveLink runs the unified single-tunnel control loop for a connected Host
// (shared identically by SMUX-over-WebSocket and QUIC UDP tunnels).
func (h *Hub) serveLink(parent context.Context, a principal, session tunnelmux.Session, ctrl *tunnelmux.ControlConn) {
	k := deviceKey{a.space, a.device}
	l := &link{
		checkpoint: make(chan struct{}, 1),
		ended:      make(chan struct{}),
		session:    session,
		ctrl:       ctrl,
	}
	defer close(l.ended)
	defer l.close()

	hello := p.Frame{
		Features: []string{p.FeatureTunnel, p.FeatureHotCache, p.FeatureMailbox, p.FeatureLiveRuns, p.FeatureClearSync},
		Type:     "hello",
		Protocol: p.Version,
		SpaceID:  a.space,
		DeviceID: a.device,
	}
	err := h.db.QueryRow(
		"UPDATE devices SET generation=generation+1,seen=? WHERE space_id=? AND id=? AND token=? AND revoked=0 RETURNING generation",
		time.Now().Unix(), a.space, a.device, a.token,
	).Scan(&l.generation)
	if err != nil {
		return
	}

	h.mu.Lock()
	old := h.links[k]
	if old != nil && old.generation > l.generation {
		h.mu.Unlock()
		return
	}
	h.links[k] = l
	if t := h.disconnectTimers[k]; t != nil {
		t.Stop()
		delete(h.disconnectTimers, k)
	}
	h.mu.Unlock()
	if old != nil {
		old.close()
	}
	h.notifyNodes()
	h.notify(a.space)

	defer func() {
		removed := false
		h.mu.Lock()
		if h.links[k] == l {
			delete(h.links, k)
			removed = true
		}
		h.mu.Unlock()
		if removed && a.role.Executes() {
			h.clearApprovalCache(k.space, k.device, "")
			h.scheduleHostLiveRunsExpiry(k, a.user)
		}
		h.notifyNodes()
		h.notify(a.space)
	}()

	if err = h.db.QueryRow("SELECT policy FROM spaces WHERE id=?", a.space).Scan(&hello.Policy); err != nil {
		return
	}
	if l.send(hello) != nil {
		return
	}

	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	var wg sync.WaitGroup
	if a.role.Executes() {
		h.syncReadCursorsToHost(ctx, a, l)
		h.syncClearedCursorsToHost(ctx, a, l)
		wg.Add(2)
		go func() {
			defer wg.Done()
			h.warmNode(ctx, k, a.user, l, session)
		}()
		go func() {
			defer wg.Done()
			h.bridgeNodeRealtime(ctx, k, a.user, session)
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		h.pulse(ctx, k, l, a.role)
	}()
	// Cancel control read when tunnel session drops.
	go func() {
		select {
		case <-session.CloseChan():
			cancel()
			_ = ctrl.Close()
		case <-ctx.Done():
			_ = ctrl.Close()
		}
	}()
	defer func() {
		cancel()
		l.close()
		wg.Wait()
	}()

	for {
		var f p.Frame
		if err := ctrl.ReadFrame(&f); err != nil {
			return
		}
		if f.SpaceID != k.space || f.DeviceID != k.device {
			return
		}
		if !a.role.Executes() {
			if f.Type == "pong" {
				_, _ = h.db.ExecContext(ctx, "UPDATE devices SET seen=? WHERE space_id=? AND id=? AND generation=?", time.Now().Unix(), k.space, k.device, l.generation)
				continue
			}
			return
		}
		switch f.Type {
		case "pong":
			_, _ = h.db.ExecContext(ctx, "UPDATE devices SET seen=? WHERE space_id=? AND id=? AND generation=?", time.Now().Unix(), k.space, k.device, l.generation)
		case "node", "policy":
			policyChanged := f.Type == "policy"
			if f.Node != nil {
				if f.Node.NodeID != a.device || !f.Node.Supports(p.FeaturePeer) {
					return
				}
				var prevRaw string
				_ = h.rdb().QueryRowContext(ctx, "SELECT node FROM devices WHERE space_id=? AND id=? AND generation=?", k.space, k.device, l.generation).Scan(&prevRaw)
				if !policyChanged && prevRaw != "" {
					var prev p.NodeDescriptor
					if json.Unmarshal([]byte(prevRaw), &prev) == nil &&
						(prev.AccessLevel != f.Node.AccessLevel || prev.RequireApproval != f.Node.RequireApproval || prev.CacheEpoch != f.Node.CacheEpoch) {
						policyChanged = true
					}
				}
				f.Node.LANAddrs = p.SanitizePeerAddrs(f.Node.LANAddrs)
				result, err := h.db.ExecContext(ctx, "UPDATE devices SET node=?,seen=? WHERE space_id=? AND id=? AND generation=? AND pub=? AND revoked=0", encoded(f.Node), time.Now().Unix(), k.space, k.device, l.generation, f.Node.PublicKey)
				if err != nil {
					return
				}
				if n, _ := result.RowsAffected(); n != 1 {
					return
				}
				if _, err = h.db.ExecContext(ctx, "DELETE FROM node_hot_pages WHERE space_id=? AND device_id=? AND epoch<>?", k.space, k.device, f.Node.CacheEpoch); err != nil {
					return
				}
				select {
				case l.checkpoint <- struct{}{}:
				default:
				}
			} else if f.Type == "node" {
				return
			}
			if policyChanged {
				h.invalidateNodeRealtime(k.space, k.device, a.user, f.ControllerID)
			}
			h.notifyNodes()
			h.notify(a.space)
		case "command_state":
			if f.Receipt == nil || f.Receipt.ID != f.RPCID || len(f.Digest) != 64 {
				return
			}
			if f.Receipt.Status == "not_found" {
				continue
			}
			if f.Receipt.Status != "accepted" && f.Receipt.Status != "cancelled" && f.Receipt.Status != "declined" && f.Receipt.Status != "failed" {
				return
			}
			if err = h.recordReceipt(a, *f.Receipt, f.Digest); err == nil {
				h.notify(a.space)
			}
		case "idle":
			if ch, ok := l.probes.Load(f.RPCID); ok {
				select {
				case ch.(chan bool) <- f.Idle:
				default:
				}
			}
		case "live_runs":
			if len(f.LiveRuns) > 128 {
				return
			}
			if err := write(h.db, func(tx *sql.Tx) error {
				return replaceHostLiveRuns(tx, k.space, k.device, a.user, f.LiveRuns)
			}); err != nil {
				return
			}
		case "desktop_presence":
			var until int64
			if f.DesktopActive {
				until = time.Now().Add(50 * time.Second).Unix()
			}
			var prevUntil int64
			_ = h.db.QueryRowContext(ctx, "SELECT desktop_active_until FROM devices WHERE space_id=? AND id=? AND generation=?", k.space, k.device, l.generation).Scan(&prevUntil)
			if _, err := h.db.ExecContext(ctx, "UPDATE devices SET desktop_active_until=?,seen=? WHERE space_id=? AND id=? AND generation=?", until, time.Now().Unix(), k.space, k.device, l.generation); err == nil {
				nowUnix := time.Now().Unix()
				if (prevUntil > nowUnix) != f.DesktopActive {
					h.notify(k.space)
				}
			}
		case "cleared_state":
			if err := h.applyHostClearedState(ctx, a, f); err != nil {
				return
			}
		default:
			return
		}
	}
}

func (h *Hub) reconcile(ctx context.Context, k deviceKey, l *link) error {
	rows, err := h.db.QueryContext(ctx, `SELECT id,digest,json_extract(data,'$.receipt.status'),coalesce(json_extract(data,'$.intent.originDeviceId'),''),
		coalesce(json_type(data,'$.intent.delegation'),'')='object'
		FROM receipts WHERE space_id=? AND device_id=? AND (json_extract(data,'$.receipt.status') IN ('pending','reviewing') OR (json_extract(data,'$.receipt.status')='cancelled' AND json_extract(data,'$.receipt.detail') IS NULL))`, k.space, k.device)
	if err != nil {
		return err
	}
	defer rows.Close()
	var probes []p.Frame
	for rows.Next() {
		f := p.Frame{SpaceID: k.space, DeviceID: k.device, Type: "query_command"}
		var status, controller string
		var isDelegation bool
		if err = rows.Scan(&f.RPCID, &f.Digest, &status, &controller, &isDelegation); err != nil {
			return err
		}
		if status == "cancelled" {
			f.Type = "cancel_dispatch"
		}
		probes = append(probes, f)
		if status != "cancelled" {
			probes = append(probes, p.Frame{Type: "offer_command", SpaceID: k.space, DeviceID: k.device, RPCID: f.RPCID, ControllerID: controller, Delegation: isDelegation})
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for _, f := range probes {
		if err = l.send(f); err != nil {
			return err
		}
	}
	return nil
}

func (h *Hub) pulse(ctx context.Context, k deviceKey, l *link, role p.Role) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	if role.Executes() {
		if h.reconcile(ctx, k, l) != nil {
			return
		}
	}
	for {
		changed := h.watch(k.space)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if role.Executes() {
				if h.reconcile(ctx, k, l) != nil {
					return
				}
			}
			_, _ = h.db.ExecContext(ctx, "UPDATE devices SET seen=? WHERE space_id=? AND id=? AND generation=?", time.Now().Unix(), k.space, k.device, l.generation)
			if err := l.send(p.Frame{Type: "ping", SpaceID: k.space, DeviceID: k.device}); err != nil {
				l.close()
				return
			}
		case <-changed:
			var revision int64
			if err := h.db.QueryRowContext(ctx, "SELECT policy FROM spaces WHERE id=?", k.space).Scan(&revision); err != nil {
				return
			}
			if l.send(p.Frame{Type: "refresh", SpaceID: k.space, DeviceID: k.device, Policy: revision}) != nil {
				return
			}
		}
	}
}

func loadDeviceReadCursors(q query, space, user, device string) (map[string]int64, error) {
	rows, err := q.Query("SELECT session_id,sequence FROM read_cursors WHERE space_id=? AND user_id=? AND device_id=?", space, user, device)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id string
		var seq int64
		if err := rows.Scan(&id, &seq); err != nil {
			return nil, err
		}
		out[id] = seq
	}
	return out, rows.Err()
}

func (h *Hub) readCursors(w http.ResponseWriter, r *http.Request, a principal) error {
	rows, err := h.rdb().QueryContext(r.Context(), "SELECT device_id,session_id,sequence FROM read_cursors WHERE space_id=? AND user_id=?", r.PathValue("space"), a.user)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := map[string]map[string]int64{}
	for rows.Next() {
		var dev, sess string
		var seq int64
		if err := rows.Scan(&dev, &sess, &seq); err != nil {
			return err
		}
		m := out[dev]
		if m == nil {
			m = map[string]int64{}
			out[dev] = m
		}
		m[sess] = seq
	}
	if err = rows.Err(); err != nil {
		return err
	}
	return send(w, out)
}

func (h *Hub) markRead(w http.ResponseWriter, r *http.Request, a principal) error {
	var in p.ReadSync
	if err := read(r, &in); err != nil {
		return err
	}
	if in.DeviceID == "" || len(in.Items) > 500 {
		return invalid("invalid read sync")
	}
	space := r.PathValue("space")
	var advanced []p.ReadMark
	var pushToHost bool
	err := write(h.db, func(tx *sql.Tx) error {
		var hostUser, spaceKind string
		err := tx.QueryRow(`SELECT d.user_id,s.kind FROM devices d JOIN spaces s ON s.id=d.space_id WHERE d.space_id=? AND d.id=?`, space, in.DeviceID).Scan(&hostUser, &spaceKind)
		if err != nil {
			return err
		}
		pushToHost = spaceKind == "personal" && hostUser == a.user
		for _, item := range in.Items {
			if item.SessionID == "" || len(item.SessionID) > 160 || item.Sequence <= 0 {
				continue
			}
			var prev int64
			err := tx.QueryRow("SELECT sequence FROM read_cursors WHERE space_id=? AND user_id=? AND device_id=? AND session_id=?", space, a.user, in.DeviceID, item.SessionID).Scan(&prev)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if item.Sequence <= prev {
				continue
			}
			if _, err = tx.Exec(`INSERT INTO read_cursors(space_id,user_id,device_id,session_id,sequence) VALUES(?,?,?,?,?)
ON CONFLICT(space_id,user_id,device_id,session_id) DO UPDATE SET sequence=max(sequence,excluded.sequence)`, space, a.user, in.DeviceID, item.SessionID, item.Sequence); err != nil {
				return err
			}
			advanced = append(advanced, item)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(advanced) > 0 {
		h.notify(space)
		if pushToHost {
			h.mu.Lock()
			l := h.links[deviceKey{space, in.DeviceID}]
			h.mu.Unlock()
			if l != nil {
				_ = l.send(p.Frame{Type: "mark_read", SpaceID: space, DeviceID: in.DeviceID, ReadMarks: advanced})
			}
		}
	}
	return send(w, true)
}

func (h *Hub) syncReadCursorsToHost(ctx context.Context, a principal, l *link) {
	var spaceKind string
	if err := h.rdb().QueryRowContext(ctx, "SELECT kind FROM spaces WHERE id=?", a.space).Scan(&spaceKind); err != nil || spaceKind != "personal" {
		return
	}
	rows, err := h.rdb().QueryContext(ctx, "SELECT session_id,sequence FROM read_cursors WHERE space_id=? AND user_id=? AND device_id=?", a.space, a.user, a.device)
	if err != nil {
		return
	}
	defer rows.Close()
	var batch []p.ReadMark
	flush := func() {
		if len(batch) == 0 {
			return
		}
		_ = l.send(p.Frame{Type: "mark_read", SpaceID: a.space, DeviceID: a.device, ReadMarks: batch})
		batch = nil
	}
	for rows.Next() {
		var m p.ReadMark
		if rows.Scan(&m.SessionID, &m.Sequence) == nil && m.SessionID != "" && m.Sequence > 0 {
			batch = append(batch, m)
			if len(batch) >= 200 {
				flush()
			}
		}
	}
	flush()
}

func (h *Hub) clearedCursors(w http.ResponseWriter, r *http.Request, a principal) error {
	rows, err := h.rdb().QueryContext(r.Context(), "SELECT device_id,session_id,sequence FROM cleared_cursors WHERE space_id=? AND user_id=? AND sequence > 0", r.PathValue("space"), a.user)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := map[string]map[string]int64{}
	for rows.Next() {
		var dev, sess string
		var seq int64
		if err := rows.Scan(&dev, &sess, &seq); err != nil {
			return err
		}
		m := out[dev]
		if m == nil {
			m = map[string]int64{}
			out[dev] = m
		}
		m[sess] = seq
	}
	if err = rows.Err(); err != nil {
		return err
	}
	return send(w, out)
}

func (h *Hub) markCleared(w http.ResponseWriter, r *http.Request, a principal) error {
	var in p.ClearSync
	if err := read(r, &in); err != nil {
		return err
	}
	if in.DeviceID == "" || len(in.Items) > 500 {
		return invalid("invalid cleared sync")
	}
	space := r.PathValue("space")
	var changed []p.ClearMark
	var pushToHost bool
	var pendingVersion int64
	err := write(h.db, func(tx *sql.Tx) error {
		var hostUser, spaceKind string
		err := tx.QueryRow(`SELECT d.user_id,s.kind FROM devices d JOIN spaces s ON s.id=d.space_id WHERE d.space_id=? AND d.id=?`, space, in.DeviceID).Scan(&hostUser, &spaceKind)
		if err != nil {
			return err
		}
		pushToHost = spaceKind == "personal" && hostUser == a.user
		if pushToHost {
			pendingVersion = h.clearPendingSeq.Add(1)
		}
		for _, item := range in.Items {
			if item.SessionID == "" || len(item.SessionID) > 160 {
				continue
			}
			if item.Sequence <= 0 {
				if pushToHost {
					// Persist a pending restore tombstone (sequence=0) so an offline Host
					// still receives the restore upon reconnect; GET /cleared filters sequence>0.
					if _, err := tx.Exec(`INSERT INTO cleared_cursors(space_id,user_id,device_id,session_id,sequence,pending) VALUES(?,?,?,?,0,?)
ON CONFLICT(space_id,user_id,device_id,session_id) DO UPDATE SET sequence=0, pending=excluded.pending`, space, a.user, in.DeviceID, item.SessionID, pendingVersion); err != nil {
						return err
					}
					changed = append(changed, p.ClearMark{SessionID: item.SessionID, Sequence: 0})
					continue
				}
				res, err := tx.Exec("DELETE FROM cleared_cursors WHERE space_id=? AND user_id=? AND device_id=? AND session_id=?", space, a.user, in.DeviceID, item.SessionID)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n > 0 {
					changed = append(changed, p.ClearMark{SessionID: item.SessionID, Sequence: 0})
				}
				continue
			}
			seq := max(item.Sequence, int64(1))
			if _, err = tx.Exec(`INSERT INTO cleared_cursors(space_id,user_id,device_id,session_id,sequence,pending) VALUES(?,?,?,?,?,?)
ON CONFLICT(space_id,user_id,device_id,session_id) DO UPDATE SET sequence=max(sequence,excluded.sequence), pending=excluded.pending`, space, a.user, in.DeviceID, item.SessionID, seq, pendingVersion); err != nil {
				return err
			}
			changed = append(changed, p.ClearMark{SessionID: item.SessionID, Sequence: seq})
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(changed) > 0 {
		h.notify(space)
		if pushToHost {
			h.mu.Lock()
			l := h.links[deviceKey{space, in.DeviceID}]
			h.mu.Unlock()
			if l != nil {
				_ = l.send(p.Frame{Type: "mark_cleared", SpaceID: space, DeviceID: in.DeviceID, Version: pendingVersion, ClearMarks: changed})
			}
		}
	}
	return send(w, true)
}

func (h *Hub) applyHostClearedState(ctx context.Context, a principal, f p.Frame) error {
	maxItems := 500
	if f.Full {
		maxItems = 10000
	}
	if len(f.ClearMarks) > maxItems {
		return errors.New("too many cleared marks")
	}
	var spaceKind string
	if err := h.rdb().QueryRowContext(ctx, "SELECT kind FROM spaces WHERE id=?", a.space).Scan(&spaceKind); err != nil || spaceKind != "personal" {
		return nil
	}
	changed := false
	err := write(h.db, func(tx *sql.Tx) error {
		if f.Full {
			keep := make(map[string]int64, len(f.ClearMarks))
			for _, item := range f.ClearMarks {
				if item.SessionID == "" || len(item.SessionID) > 160 || item.Sequence <= 0 {
					continue
				}
				if item.Sequence > keep[item.SessionID] {
					keep[item.SessionID] = item.Sequence
				}
			}
			type curRow struct {
				seq     int64
				pending int64
			}
			existing := map[string]curRow{}
			rows, err := tx.QueryContext(ctx, "SELECT session_id,sequence,pending FROM cleared_cursors WHERE space_id=? AND user_id=? AND device_id=?", a.space, a.user, a.device)
			if err != nil {
				return err
			}
			for rows.Next() {
				var sess string
				var row curRow
				if err := rows.Scan(&sess, &row.seq, &row.pending); err != nil {
					rows.Close()
					return err
				}
				existing[sess] = row
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			rows.Close()

			for sess, row := range existing {
				if row.pending > f.Base {
					continue
				}
				if _, ok := keep[sess]; !ok {
					if _, err := tx.ExecContext(ctx, "DELETE FROM cleared_cursors WHERE space_id=? AND user_id=? AND device_id=? AND session_id=? AND pending<=?", a.space, a.user, a.device, sess, f.Base); err != nil {
						return err
					}
					if row.seq > 0 {
						changed = true
					}
				}
			}
			for sess, seq := range keep {
				if row, ok := existing[sess]; ok {
					if row.pending > f.Base {
						continue
					}
					if row.seq == seq && row.pending == 0 {
						continue
					}
					if _, err := tx.ExecContext(ctx, "UPDATE cleared_cursors SET sequence=?, pending=0 WHERE space_id=? AND user_id=? AND device_id=? AND session_id=? AND pending<=?", seq, a.space, a.user, a.device, sess, f.Base); err != nil {
						return err
					}
					if row.seq != seq {
						changed = true
					}
					continue
				}
				if _, err := tx.ExecContext(ctx, "INSERT INTO cleared_cursors(space_id,user_id,device_id,session_id,sequence,pending) VALUES(?,?,?,?,?,0)", a.space, a.user, a.device, sess, seq); err != nil {
					return err
				}
				changed = true
			}
			return nil
		}

		for _, item := range f.ClearMarks {
			if item.SessionID == "" || len(item.SessionID) > 160 {
				continue
			}
			var prevSeq, prevPending int64
			hadPrev := true
			err := tx.QueryRowContext(ctx, "SELECT sequence,pending FROM cleared_cursors WHERE space_id=? AND user_id=? AND device_id=? AND session_id=?", a.space, a.user, a.device, item.SessionID).Scan(&prevSeq, &prevPending)
			if errors.Is(err, sql.ErrNoRows) {
				hadPrev = false
			} else if err != nil {
				return err
			}
			if f.Base > 0 && hadPrev && prevPending > f.Base {
				continue
			}
			if item.Sequence <= 0 {
				if hadPrev {
					if _, err := tx.ExecContext(ctx, "DELETE FROM cleared_cursors WHERE space_id=? AND user_id=? AND device_id=? AND session_id=?", a.space, a.user, a.device, item.SessionID); err != nil {
						return err
					}
					if prevSeq > 0 {
						changed = true
					}
				}
				continue
			}
			seq := max(item.Sequence, int64(1))
			if hadPrev && prevSeq == seq && prevPending == 0 {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO cleared_cursors(space_id,user_id,device_id,session_id,sequence,pending) VALUES(?,?,?,?,?,0)
ON CONFLICT(space_id,user_id,device_id,session_id) DO UPDATE SET sequence=excluded.sequence, pending=0`, a.space, a.user, a.device, item.SessionID, seq); err != nil {
				return err
			}
			if !hadPrev || prevSeq != seq {
				changed = true
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if changed {
		h.notify(a.space)
	}
	return nil
}

func (h *Hub) syncClearedCursorsToHost(ctx context.Context, a principal, l *link) {
	var spaceKind string
	if err := h.rdb().QueryRowContext(ctx, "SELECT kind FROM spaces WHERE id=?", a.space).Scan(&spaceKind); err != nil || spaceKind != "personal" {
		return
	}
	var watermark int64
	var pending []p.ClearMark
	tx, err := h.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return
	}
	watermark = h.clearPendingSeq.Load()
	rows, err := tx.QueryContext(ctx, "SELECT session_id,sequence FROM cleared_cursors WHERE space_id=? AND user_id=? AND device_id=? AND pending > 0 AND pending <= ?", a.space, a.user, a.device, watermark)
	if err != nil {
		_ = tx.Rollback()
		return
	}
	for rows.Next() {
		var m p.ClearMark
		if rows.Scan(&m.SessionID, &m.Sequence) == nil && m.SessionID != "" && m.Sequence >= 0 {
			pending = append(pending, m)
		}
	}
	rows.Close()
	_ = tx.Rollback()

	for i := 0; i < len(pending); i += 200 {
		end := min(i+200, len(pending))
		if l.send(p.Frame{Type: "mark_cleared", SpaceID: a.space, DeviceID: a.device, Version: watermark, ClearMarks: pending[i:end]}) != nil {
			return
		}
	}
	_ = l.send(p.Frame{Type: "cleared_sync_done", SpaceID: a.space, DeviceID: a.device, Version: watermark})
}

func (h *Hub) verifyIdle(ctx context.Context, k deviceKey, session, run string, completed bool) error {
	h.mu.Lock()
	l := h.links[k]
	h.mu.Unlock()
	if l == nil {
		return conflict("device went offline")
	}
	id := p.NewID()
	result := make(chan bool, 1)
	l.probes.Store(id, result)
	defer l.probes.Delete(id)
	if err := l.send(p.Frame{Type: "verify_idle", SpaceID: k.space, DeviceID: k.device, RPCID: id, SessionID: session, RunID: run, Completed: completed}); err != nil {
		return conflict("device went offline")
	}
	select {
	case idle := <-result:
		if !idle {
			return conflict("latest Host result changed or queue is busy")
		}
		return nil
	case <-time.After(8 * time.Second):
		return conflict("device verification timed out")
	case <-ctx.Done():
		return ctx.Err()
	}
}
