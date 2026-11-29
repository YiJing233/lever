package hub

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/sideshow/apns2"
	"lever/internal/model"
	p "lever/internal/remoteproto"
)

// The only application fields allowed across APNs or the delivery relay.
// Lock screens derive all display strings locally; no IDs, titles, or prompts cross APNs.
type activityState struct {
	Phase          string `json:"phase"`
	RunningCount   int    `json:"runningCount"`
	WaitingCount   int    `json:"waitingCount"`
	CompletedCount int    `json:"completedCount"`
	FailedCount    int    `json:"failedCount"`
	StartedAt      int64  `json:"startedAt,omitempty"`
}

func (s activityState) valid() bool {
	return (s.Phase == "running" || s.Phase == "waitingUser" || s.Phase == "completed" || s.Phase == "failed") &&
		s.RunningCount >= 0 && s.WaitingCount >= 0 && s.CompletedCount >= 0 && s.FailedCount >= 0 && s.StartedAt >= 0
}
func (s activityState) ended() bool { return s.Phase == "completed" || s.Phase == "failed" }

func (h *Hub) liveActivity(w http.ResponseWriter, r *http.Request, a principal) error {
	if a.device == "" || a.role != p.Controller {
		return denied
	}
	var in struct{ ActivityID, DeviceID, SessionID, RunID, Token string }
	if err := read(r, &in); err != nil {
		return err
	}
	if r.Method == http.MethodDelete {
		if len(in.ActivityID) > 128 {
			return invalid("invalid activity")
		}
		var err error
		if in.ActivityID != "" {
			_, err = h.db.ExecContext(r.Context(), "DELETE FROM live_activities WHERE space=? AND recipient=? AND activity=?", a.space, a.device, in.ActivityID)
		} else {
			_, err = h.db.ExecContext(r.Context(), "DELETE FROM live_activities WHERE space=? AND recipient=?", a.space, a.device)
		}
		if err != nil {
			return err
		}
		return send(w, true)
	}
	if in.ActivityID == "" || len(in.ActivityID) > 128 {
		return invalid("invalid activity")
	}
	token, err := hex.DecodeString(in.Token)
	if err != nil || len(token) < 16 || len(token) > 256 || len(in.DeviceID) > 128 || len(in.RunID) > 128 || len(in.SessionID) > 128 {
		return invalid("invalid live activity registration")
	}
	if !h.push.available("ios") {
		return problem{503, "Hub 尚未配置 APNs"}
	}
	err = write(h.db, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(r.Context(), `INSERT INTO live_activities(space,recipient,activity,host,session,run,token,expires)
        SELECT ?,?,?,?,?,?,?,? FROM push_devices p JOIN devices controller ON (controller.space_id,controller.id)=(p.space_id,p.device_id)
        WHERE p.space_id=? AND p.device_id=? AND p.platform='ios' AND controller.token=? AND controller.revoked=0
        ON CONFLICT(space,recipient) DO UPDATE SET activity=excluded.activity,host=excluded.host,session=excluded.session,
        run=excluded.run,token=excluded.token,expires=excluded.expires,
        phase=CASE WHEN activity=excluded.activity THEN phase ELSE '' END,
        running_count=CASE WHEN activity=excluded.activity THEN running_count ELSE 0 END,
        waiting_count=CASE WHEN activity=excluded.activity THEN waiting_count ELSE 0 END,
        completed_count=CASE WHEN activity=excluded.activity THEN completed_count ELSE 0 END,
        failed_count=CASE WHEN activity=excluded.activity THEN failed_count ELSE 0 END,
        revision=revision+1,due=CASE WHEN activity=excluded.activity THEN due ELSE 0 END`,
			a.space, a.device, in.ActivityID, in.DeviceID, in.SessionID, in.RunID, in.Token, time.Now().Add(8*time.Hour).Unix(),
			a.space, a.device, a.token)
		if err != nil {
			return err
		}
		if count, err := result.RowsAffected(); err != nil || count != 1 {
			return denied
		}
		return syncUserLiveActivities(tx, a.space, a.user)
	})
	if err != nil {
		return err
	}
	h.wakeUserHosts(a.space, a.user)
	return send(w, true)
}

func (h *Hub) liveActivityStart(w http.ResponseWriter, r *http.Request, a principal) error {
	if a.device == "" || a.role != p.Controller {
		return denied
	}
	if r.Method == http.MethodDelete {
		_, err := h.db.ExecContext(r.Context(), "UPDATE push_devices SET live_start_token='',last_start_sent=0 WHERE space_id=? AND device_id=?", a.space, a.device)
		if err != nil {
			return err
		}
		return send(w, true)
	}
	var in struct{ Token string }
	if err := read(r, &in); err != nil {
		return err
	}
	token, err := hex.DecodeString(in.Token)
	if err != nil || len(token) < 16 || len(token) > 256 {
		return invalid("invalid live activity start token")
	}
	if !h.push.available("ios") {
		return problem{503, "Hub 尚未配置 APNs"}
	}
	res, err := h.db.ExecContext(r.Context(), `UPDATE push_devices SET live_start_token=?,last_start_sent=0
		WHERE space_id=? AND device_id=? AND platform='ios'
		AND EXISTS(SELECT 1 FROM devices d WHERE d.space_id=push_devices.space_id AND d.id=push_devices.device_id AND d.token=? AND d.revoked=0)`,
		in.Token, a.space, a.device, a.token)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return denied
	}
	return send(w, true)
}

func (h *Hub) wakeUserHosts(space, user string) {
	rows, err := h.db.Query("SELECT id FROM devices WHERE space_id=? AND user_id=? AND role!='controller' AND revoked=0", space, user)
	if err != nil {
		return
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	h.mu.Lock()
	for _, id := range ids {
		if l := h.links[deviceKey{space, id}]; l != nil {
			select {
			case l.checkpoint <- struct{}{}:
			default:
			}
		}
	}
	h.mu.Unlock()
}

func parseRunStartedAt(createdAt string, fallback int64) int64 {
	if createdAt == "" {
		return fallback
	}
	if t, err := time.Parse(time.RFC3339Nano, createdAt); err == nil && t.Unix() > 0 {
		return t.Unix()
	}
	if t, err := time.Parse(time.RFC3339, createdAt); err == nil && t.Unix() > 0 {
		return t.Unix()
	}
	return fallback
}

func runLivePhase(r p.Record) (string, int) {
	if r.Private || r.Superseded || r.Kind != "run" || r.ID == "" {
		return "", 0
	}
	switch r.Status {
	case "starting", "running", "cancelling":
		if r.PendingCount > 0 {
			return "waitingUser", r.PendingCount
		}
		return "running", 0
	case "waiting_user", "paused":
		return "waitingUser", max(1, r.PendingCount)
	case "completed":
		return "completed", 0
	case "failed", "interrupted", "cancelled":
		return "failed", 0
	default:
		return "", 0
	}
}

func recordLiveRun(tx *sql.Tx, space, host string, r p.Record) error {
	phase, pending := runLivePhase(r)
	if phase == "" {
		return nil
	}
	now := time.Now().Unix()
	startedAt := parseRunStartedAt(r.CreatedAt, now)
	if phase == "running" || phase == "waitingUser" {
		_, err := tx.Exec(`INSERT INTO hub_live_runs(space_id,host_id,run_id,session_id,phase,pending,started_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?)
			ON CONFLICT(space_id,host_id,run_id) DO UPDATE SET
			session_id=CASE WHEN excluded.session_id!='' THEN excluded.session_id ELSE session_id END,
			phase=excluded.phase,pending=excluded.pending,
			started_at=CASE WHEN started_at>0 THEN started_at ELSE excluded.started_at END,
			updated_at=excluded.updated_at`,
			space, host, r.ID, r.SessionID, phase, pending, startedAt, now)
		return err
	}
	res, err := tx.Exec(`UPDATE hub_live_runs SET phase=?,pending=0,updated_at=?
		WHERE space_id=? AND host_id=? AND run_id=? AND phase IN ('running','waitingUser')`,
		phase, now, space, host, r.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	// If an active Live Activity explicitly bound to this short-lived run, still
	// record the terminal transition so the lock screen receives the end event.
	var bound bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM live_activities WHERE space=? AND host=? AND run=? AND expires>?)`, space, host, r.ID, now).Scan(&bound); err != nil {
		return err
	}
	if bound {
		_, err = tx.Exec(`INSERT INTO hub_live_runs(space_id,host_id,run_id,session_id,phase,pending,started_at,updated_at)
			VALUES(?,?,?,?,?,0,?,?)
			ON CONFLICT(space_id,host_id,run_id) DO UPDATE SET phase=excluded.phase,pending=0,updated_at=excluded.updated_at`,
			space, host, r.ID, r.SessionID, phase, startedAt, now)
		return err
	}
	return nil
}

func computeUserActivityState(q interface {
	QueryRow(string, ...any) *sql.Row
}, space, user string, now int64) (activityState, error) {
	var state activityState
	var earliest int64
	err := q.QueryRow(`SELECT
		coalesce(sum(CASE WHEN r.phase='running' THEN 1 ELSE 0 END), 0),
		coalesce(sum(CASE WHEN r.phase='waitingUser' THEN 1 ELSE 0 END), 0),
		coalesce(sum(CASE WHEN r.phase='completed' AND r.updated_at>=? THEN 1 ELSE 0 END), 0),
		coalesce(sum(CASE WHEN r.phase='failed' AND r.updated_at>=? THEN 1 ELSE 0 END), 0),
		coalesce(min(CASE WHEN r.phase IN ('running','waitingUser') AND r.started_at>0 THEN r.started_at END), 0)
		FROM hub_live_runs r JOIN devices h ON (h.space_id,h.id)=(r.space_id,r.host_id)
		WHERE r.space_id=? AND h.user_id=? AND h.revoked=0`,
		now-180, now-180, space, user).Scan(&state.RunningCount, &state.WaitingCount, &state.CompletedCount, &state.FailedCount, &earliest)
	if err != nil {
		return state, err
	}
	state.StartedAt = earliest
	switch {
	case state.WaitingCount > 0:
		state.Phase = "waitingUser"
	case state.RunningCount > 0:
		state.Phase = "running"
	case state.FailedCount > 0:
		state.Phase = "failed"
	case state.CompletedCount > 0:
		state.Phase = "completed"
	}
	return state, nil
}

func syncUserLiveActivities(tx *sql.Tx, space, user string) error {
	now := time.Now().Unix()
	if _, err := tx.Exec(`DELETE FROM hub_live_runs WHERE space_id=? AND (
		(phase IN ('completed','failed') AND updated_at<?) OR
		(phase IN ('running','waitingUser') AND updated_at<?))`, space, now-180, now-8*3600); err != nil {
		return err
	}
	state, err := computeUserActivityState(tx, space, user, now)
	if err != nil {
		return err
	}
	if state.RunningCount == 0 && state.WaitingCount == 0 {
		// Allow immediate Push-to-Start on the next active session.
		if _, err := tx.Exec(`UPDATE push_devices SET last_start_sent=0
			WHERE space_id=? AND device_id IN (SELECT id FROM devices WHERE space_id=? AND user_id=? AND role='controller')`,
			space, space, user); err != nil {
			return err
		}
	}
	if state.Phase == "" {
		return nil
	}
	rows, err := tx.Query(`SELECT l.recipient,l.phase,l.running_count,l.waiting_count,l.completed_count,l.failed_count,p.live_activity_mode
		FROM live_activities l
		JOIN push_devices p ON (p.space_id,p.device_id)=(l.space,l.recipient)
		JOIN devices c ON (c.space_id,c.id)=(l.space,l.recipient)
		WHERE l.space=? AND c.user_id=? AND c.revoked=0 AND l.expires>? AND l.phase NOT IN ('completed','failed')`,
		space, user, now)
	if err != nil {
		return err
	}
	type target struct {
		recipient, oldPhase, mode                    string
		oldRun, oldWait, oldCompleted, oldFailed int
	}
	var targets []target
	for rows.Next() {
		var t target
		if err = rows.Scan(&t.recipient, &t.oldPhase, &t.oldRun, &t.oldWait, &t.oldCompleted, &t.oldFailed, &t.mode); err != nil {
			rows.Close()
			return err
		}
		targets = append(targets, t)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, t := range targets {
		if t.mode == "off" {
			continue
		}
		next := state
		if t.mode == "attention" && next.Phase == "running" {
			if t.oldPhase == "waitingUser" {
				// Attention resolved while background tasks continue; dismiss quietly.
				next.Phase = "completed"
				next.WaitingCount = 0
				next.RunningCount = 0
				next.CompletedCount = max(1, next.CompletedCount)
			} else {
				continue
			}
		}
		if t.oldPhase == next.Phase && t.oldRun == next.RunningCount && t.oldWait == next.WaitingCount &&
			t.oldCompleted == next.CompletedCount && t.oldFailed == next.FailedCount {
			continue
		}
		if _, err = tx.Exec(`UPDATE live_activities SET phase=?,running_count=?,waiting_count=?,completed_count=?,failed_count=?,started_at=?,revision=revision+1,due=?,attempts=0
			WHERE space=? AND recipient=?`,
			next.Phase, next.RunningCount, next.WaitingCount, next.CompletedCount, next.FailedCount, next.StartedAt, now, space, t.recipient); err != nil {
			return err
		}
	}
	return nil
}

// queueLiveActivity records a single run change and reconciles all Live
// Activities for the host owner.
func queueLiveActivity(tx *sql.Tx, space, host, _ string, r p.Record) error {
	if err := recordLiveRun(tx, space, host, r); err != nil {
		return err
	}
	var user string
	if err := tx.QueryRow("SELECT user_id FROM devices WHERE space_id=? AND id=? AND revoked=0", space, host).Scan(&user); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	return syncUserLiveActivities(tx, space, user)
}

// Extract progress while the verified Owner page is live, before HotRun masks
// active state for later offline reads.
func liveRunRecords(runs []model.Run, requests []model.Request) []p.Record {
	pending := make(map[string]int)
	for _, q := range requests {
		if q.Status == "pending" {
			pending[q.RunID]++
		}
	}
	out := make([]p.Record, 0, len(runs))
	for _, r := range runs {
		steps := 0
		for _, it := range r.Items {
			if it.Kind != "text" && it.Kind != "user" {
				steps++
			}
		}
		out = append(out, p.Record{
			Kind:         "run",
			ID:           r.ID,
			SessionID:    r.SessionID,
			ChatID:       r.ChatID,
			CreatedAt:    r.CreatedAt,
			Status:       r.Status,
			StepCount:    max(r.StepCount, steps),
			PendingCount: pending[r.ID],
			Superseded:   r.Superseded,
		})
	}
	return out
}

func (h *Hub) deliverLiveActivity(ctx context.Context) (bool, error) {
	now := time.Now().Unix()
	if _, err := h.db.ExecContext(ctx, "DELETE FROM live_activities WHERE expires<=?", now); err != nil {
		return false, err
	}
	if sent, err := h.deliverLiveActivityUpdate(ctx, now); sent || err != nil {
		return sent, err
	}
	return h.deliverLiveActivityStart(ctx, now)
}

func (h *Hub) deliverLiveActivityUpdate(ctx context.Context, now int64) (bool, error) {
	var space, recipient, token string
	var revision, attempts int
	var activeUntil int64
	var visible bool
	var state activityState
	err := h.db.QueryRowContext(ctx, `SELECT l.space,l.recipient,l.token,l.revision,l.attempts,
		l.phase,l.running_count,l.waiting_count,l.completed_count,l.failed_count,l.started_at,
		CASE WHEN p.live_activity_silence!=0 THEN coalesce((
			SELECT max(h.desktop_active_until) FROM devices h
			WHERE h.space_id=l.space AND h.user_id=c.user_id AND h.role!='controller' AND h.revoked=0
		), 0) ELSE 0 END,
		c.revoked=0 AND p.live_activity_mode!='off' AND EXISTS(
			SELECT 1 FROM devices h WHERE h.space_id=l.space AND h.user_id=c.user_id AND h.role!='controller' AND h.revoked=0
		)
		FROM live_activities l
		JOIN push_devices p ON (p.space_id,p.device_id)=(l.space,l.recipient)
		JOIN devices c ON (c.space_id,c.id)=(l.space,l.recipient)
		WHERE l.due>0 AND l.due<=?1 AND l.last_sent<?1 AND l.phase!='' ORDER BY l.due LIMIT 1`, now).Scan(
		&space, &recipient, &token, &revision, &attempts,
		&state.Phase, &state.RunningCount, &state.WaitingCount, &state.CompletedCount, &state.FailedCount, &state.StartedAt,
		&activeUntil, &visible)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	due, sentAt := int64(0), int64(0)
	remove := !visible
	if visible && activeUntil > now {
		due = activeUntil
	} else if visible {
		timeout, cancel := context.WithTimeout(ctx, 12*time.Second)
		err = h.push.sendActivity(timeout, token, state)
		cancel()
		if errors.Is(err, errInvalidPushToken) {
			remove = true
		} else if err != nil {
			due = now + int64(min(300, 5<<min(attempts, 6)))
		} else {
			sentAt = now
			remove = state.ended()
		}
	}
	if remove {
		_, err = h.db.ExecContext(ctx, "DELETE FROM live_activities WHERE space=? AND recipient=? AND token=? AND revision=?", space, recipient, token, revision)
	} else {
		_, err = h.db.ExecContext(ctx, "UPDATE live_activities SET due=?,last_sent=max(last_sent,?),attempts=attempts+1 WHERE space=? AND recipient=? AND token=? AND revision=?", due, sentAt, space, recipient, token, revision)
	}
	return true, err
}

func (h *Hub) deliverLiveActivityStart(ctx context.Context, now int64) (bool, error) {
	if !h.push.available("ios") {
		return false, nil
	}
	var space, recipient, user, startToken, mode string
	var activeUntil int64
	err := h.db.QueryRowContext(ctx, `SELECT p.space_id,p.device_id,c.user_id,p.live_start_token,p.live_activity_mode,
		CASE WHEN p.live_activity_silence!=0 THEN coalesce((
			SELECT max(h.desktop_active_until) FROM devices h
			WHERE h.space_id=p.space_id AND h.user_id=c.user_id AND h.role!='controller' AND h.revoked=0
		), 0) ELSE 0 END
		FROM push_devices p
		JOIN devices c ON (c.space_id,c.id)=(p.space_id,p.device_id)
		WHERE p.platform='ios' AND p.live_start_token!='' AND p.live_activity_mode IN ('always','attention')
		AND p.last_start_sent<=?1-45 AND c.revoked=0
		AND NOT EXISTS(SELECT 1 FROM live_activities l WHERE l.space=p.space_id AND l.recipient=p.device_id AND l.expires>?1)
		AND EXISTS(
			SELECT 1 FROM hub_live_runs r JOIN devices h ON (h.space_id,h.id)=(r.space_id,r.host_id)
			WHERE r.space_id=p.space_id AND h.user_id=c.user_id AND h.revoked=0
			AND ((p.live_activity_mode='always' AND r.phase IN ('running','waitingUser'))
			     OR (p.live_activity_mode='attention' AND r.phase='waitingUser'))
		)
		ORDER BY p.last_start_sent ASC LIMIT 1`, now).Scan(&space, &recipient, &user, &startToken, &mode, &activeUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if activeUntil > now {
		return false, nil
	}
	state, err := computeUserActivityState(h.db, space, user, now)
	if err != nil {
		return false, err
	}
	if state.ended() || state.Phase == "" || (mode == "attention" && state.WaitingCount == 0) {
		return false, nil
	}
	timeout, cancel := context.WithTimeout(ctx, 12*time.Second)
	err = h.push.sendActivityStart(timeout, startToken, state)
	cancel()
	if errors.Is(err, errInvalidPushToken) {
		_, err = h.db.ExecContext(ctx, "UPDATE push_devices SET live_start_token='',last_start_sent=0 WHERE space_id=? AND device_id=? AND live_start_token=?", space, recipient, startToken)
		return true, err
	}
	if err != nil {
		// Back off 15 seconds on transient delivery failure.
		_, _ = h.db.ExecContext(ctx, "UPDATE push_devices SET last_start_sent=? WHERE space_id=? AND device_id=?", now-30, space, recipient)
		return false, err
	}
	_, err = h.db.ExecContext(ctx, "UPDATE push_devices SET last_start_sent=? WHERE space_id=? AND device_id=?", now, space, recipient)
	return true, err
}

func (d *pushProviders) sendActivity(ctx context.Context, token string, state activityState) error {
	if !d.available("ios") || !state.valid() {
		return errors.New("invalid live activity delivery")
	}
	if d.relay != nil {
		return d.relay.forward(ctx, relayDelivery{Platform: "ios", Token: token, Activity: &state})
	}
	now := time.Now()
	aps := map[string]any{"timestamp": now.Unix(), "event": "update", "content-state": state}
	if state.ended() {
		aps["event"] = "end"
		aps["dismissal-date"] = now.Add(2 * time.Minute).Unix()
	}
	return d.sendApple(ctx, &apns2.Notification{
		DeviceToken: token,
		Topic:       d.topic + ".push-type.liveactivity",
		PushType:    apns2.PushTypeLiveActivity,
		Priority:    apns2.PriorityHigh,
		Expiration:  now.Add(5 * time.Minute),
		Payload:     map[string]any{"aps": aps},
	})
}

func (d *pushProviders) sendActivityStart(ctx context.Context, token string, state activityState) error {
	if !d.available("ios") || !state.valid() || state.ended() {
		return errors.New("invalid live activity start delivery")
	}
	if d.relay != nil {
		return d.relay.forward(ctx, relayDelivery{Platform: "ios", Token: token, Activity: &state, ActivityStart: true})
	}
	now := time.Now()
	alertBody := fmt.Sprintf("%d 个任务运行中", max(1, state.RunningCount))
	if state.WaitingCount > 0 {
		alertBody = fmt.Sprintf("%d 项等待你处理", state.WaitingCount)
	}
	aps := map[string]any{
		"timestamp":       now.Unix(),
		"event":           "start",
		"content-state":   state,
		"attributes-type": "LeverActivityAttributes",
		"attributes":      map[string]any{"space": ""},
		"alert":           map[string]string{"title": "Lever", "body": alertBody},
	}
	return d.sendApple(ctx, &apns2.Notification{
		DeviceToken: token,
		Topic:       d.topic + ".push-type.liveactivity",
		PushType:    apns2.PushTypeLiveActivity,
		Priority:    apns2.PriorityHigh,
		Expiration:  now.Add(5 * time.Minute),
		Payload:     map[string]any{"aps": aps},
	})
}
