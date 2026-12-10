package hub

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"lever/internal/model"
	"lever/internal/pushclient"
	p "lever/internal/remoteproto"
)

func validLiveActivityMode(mode string) bool {
	return mode == "always" || mode == "attention" || mode == "off"
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func clipRunes(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if maxLen <= 0 || s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen-1]) + "…"
}

func defaultPushSettings(available bool, firebase *p.FirebaseClient) p.PushSettings {
	return p.PushSettings{
		Available:                available,
		Enabled:                  false,
		SilenceWhenDesktopActive: true,
		NotifyRequests:           true,
		NotifyResults:            true,
		NotifyFailures:           true,
		LiveActivityMode:         "always",
		LiveActivitySilence:      false,
		Firebase:                 firebase,
	}
}

func (h *Hub) readPushSettings(ctx context.Context, space, device string, state *p.PushSettings) (bool, error) {
	var silence, req, res, fail, laSilence bool
	var laMode string
	foundPush := false
	err := h.db.QueryRowContext(ctx, `SELECT silence_when_desktop_active,notify_requests,notify_results,notify_failures,live_activity_mode,live_activity_silence
		FROM push_devices WHERE space_id=? AND device_id=?`, space, device).Scan(&silence, &req, &res, &fail, &laMode, &laSilence)
	if err == nil {
		foundPush = true
		if !validLiveActivityMode(laMode) {
			laMode = "always"
		}
		state.Enabled = true
		state.SilenceWhenDesktopActive = silence
		state.NotifyRequests = req
		state.NotifyResults = res
		state.NotifyFailures = fail
		state.LiveActivityMode = laMode
		state.LiveActivitySilence = laSilence
	} else if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	var devMode string
	var devSilence bool
	err = h.db.QueryRowContext(ctx, `SELECT mode,silence FROM live_activity_devices WHERE space_id=? AND device_id=?`, space, device).Scan(&devMode, &devSilence)
	if err == nil {
		if validLiveActivityMode(devMode) {
			state.LiveActivityMode = devMode
		}
		state.LiveActivitySilence = devSilence
	} else if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	return foundPush, nil
}

func reqLocale(r *http.Request) string {
	if r == nil {
		return ""
	}
	return pushclient.NormalizeLocale(r.Header.Get("Accept-Language"))
}

func trLocale(locale, zh, en string) string {
	if pushclient.IsChineseLocale(locale) {
		return zh
	}
	return en
}

func (h *Hub) pushDevice(w http.ResponseWriter, r *http.Request, a principal) error {
	if a.device == "" || a.role != p.Controller {
		return denied
	}
	loc := reqLocale(r)
	var platform string
	if err := h.db.QueryRowContext(r.Context(), "SELECT platform FROM devices WHERE space_id=? AND id=? AND token=? AND revoked=0", a.space, a.device, a.token).Scan(&platform); err != nil {
		return err
	}
	var firebase *p.FirebaseClient
	if h.push.Available(platform) && platform == "android" {
		firebase = h.push.Firebase
	}
	state := defaultPushSettings(h.push.Available(platform), firebase)
	switch r.Method {
	case http.MethodPut:
		if !state.Available {
			return problem{503, trLocale(loc, "Hub 尚未配置此平台的系统推送", "Push notifications for this platform are not configured on Hub")}
		}
		var in p.PushRegistration
		if err := read(r, &in); err != nil {
			return err
		}
		if len(in.Key) != 32 || len(in.Token) < 16 || len(in.Token) > 4096 || strings.ContainsAny(in.Token, " \t\n\r") {
			return invalid("invalid device push token")
		}
		if in.LiveActivityMode != nil && !validLiveActivityMode(*in.LiveActivityMode) {
			return invalid("invalid liveActivityMode")
		}
		apnsEnv, ok := pushclient.NormalizeAPNsEnvironment(in.Environment)
		if !ok {
			return invalid("invalid APNs environment")
		}
		if platform == "ios" {
			if _, err := hex.DecodeString(in.Token); err != nil {
				return invalid("invalid APNs token")
			}
			in.Environment = apnsEnv
		} else {
			in.Environment = ""
		}
		in.Locale = pushclient.NormalizeLocale(in.Locale)
		if in.Locale == "" {
			in.Locale = loc
		}
		if err := h.registerPush(r.Context(), a, platform, in); err != nil {
			return err
		}
		if _, err := h.readPushSettings(r.Context(), a.space, a.device, &state); err != nil {
			return err
		}
	case http.MethodPatch:
		var in p.PushPreferences
		if err := read(r, &in); err != nil {
			return err
		}
		if in.LiveActivityMode != nil && !validLiveActivityMode(*in.LiveActivityMode) {
			return invalid("invalid liveActivityMode")
		}
		sets := make([]string, 0, 7)
		args := make([]any, 0, 9)
		if in.SilenceWhenDesktopActive != nil {
			sets = append(sets, "silence_when_desktop_active=?")
			args = append(args, boolToInt(*in.SilenceWhenDesktopActive))
		}
		if in.NotifyRequests != nil {
			sets = append(sets, "notify_requests=?")
			args = append(args, boolToInt(*in.NotifyRequests))
		}
		if in.NotifyResults != nil {
			sets = append(sets, "notify_results=?")
			args = append(args, boolToInt(*in.NotifyResults))
		}
		if in.NotifyFailures != nil {
			sets = append(sets, "notify_failures=?")
			args = append(args, boolToInt(*in.NotifyFailures))
		}
		if in.LiveActivityMode != nil {
			sets = append(sets, "live_activity_mode=?")
			args = append(args, *in.LiveActivityMode)
		}
		if in.LiveActivitySilence != nil {
			sets = append(sets, "live_activity_silence=?")
			args = append(args, boolToInt(*in.LiveActivitySilence))
		}
		var normLocale string
		if in.Locale != nil {
			normLocale = pushclient.NormalizeLocale(*in.Locale)
			if normLocale != "" {
				sets = append(sets, "locale=?")
				args = append(args, normLocale)
			}
		}
		if len(sets) > 0 {
			args = append(args, a.space, a.device)
			if _, err := h.db.ExecContext(r.Context(), "UPDATE push_devices SET "+strings.Join(sets, ",")+" WHERE space_id=? AND device_id=?", args...); err != nil {
				return err
			}
		}
		if platform == "ios" && (in.LiveActivityMode != nil || in.LiveActivitySilence != nil || normLocale != "") {
			if err := write(h.db, func(tx *sql.Tx) error {
				mode := "always"
				sil := 0
				curLoc := ""
				_ = tx.QueryRowContext(r.Context(), `SELECT mode,silence,locale FROM live_activity_devices WHERE space_id=? AND device_id=?`, a.space, a.device).Scan(&mode, &sil, &curLoc)
				if in.LiveActivityMode != nil {
					mode = *in.LiveActivityMode
				}
				if in.LiveActivitySilence != nil {
					sil = boolToInt(*in.LiveActivitySilence)
				}
				if normLocale != "" {
					curLoc = normLocale
				}
				if _, err := tx.ExecContext(r.Context(), `INSERT INTO live_activity_devices(space_id,device_id,platform,mode,silence,locale)
					VALUES(?,?,'ios',?,?,?)
					ON CONFLICT(space_id,device_id) DO UPDATE SET mode=excluded.mode,silence=excluded.silence,
					locale=CASE WHEN excluded.locale<>'' THEN excluded.locale ELSE live_activity_devices.locale END`,
					a.space, a.device, mode, sil, curLoc); err != nil {
					return err
				}
				if mode == "off" {
					_, err := tx.ExecContext(r.Context(), "DELETE FROM live_activities WHERE space=? AND recipient=?", a.space, a.device)
					return err
				}
				return syncUserLiveActivities(tx, a.space, a.user)
			}); err != nil {
				return err
			}
		}
		found, err := h.readPushSettings(r.Context(), a.space, a.device, &state)
		if err != nil {
			return err
		}
		if !found {
			if in.SilenceWhenDesktopActive != nil {
				state.SilenceWhenDesktopActive = *in.SilenceWhenDesktopActive
			}
			if in.NotifyRequests != nil {
				state.NotifyRequests = *in.NotifyRequests
			}
			if in.NotifyResults != nil {
				state.NotifyResults = *in.NotifyResults
			}
			if in.NotifyFailures != nil {
				state.NotifyFailures = *in.NotifyFailures
			}
			if in.LiveActivityMode != nil {
				state.LiveActivityMode = *in.LiveActivityMode
			}
			if in.LiveActivitySilence != nil {
				state.LiveActivitySilence = *in.LiveActivitySilence
			}
		}
	case http.MethodDelete:
		if _, err := h.db.ExecContext(r.Context(), "DELETE FROM push_devices WHERE space_id=? AND device_id=?", a.space, a.device); err != nil {
			return err
		}
		if _, err := h.readPushSettings(r.Context(), a.space, a.device, &state); err != nil {
			return err
		}
	default:
		if _, err := h.readPushSettings(r.Context(), a.space, a.device, &state); err != nil {
			return err
		}
	}
	return send(w, state)
}

func (h *Hub) testPush(w http.ResponseWriter, r *http.Request, a principal) error {
	if a.device == "" || a.role != p.Controller {
		return denied
	}
	reqLoc := reqLocale(r)
	var platform, token, apnsEnv, devLocale string
	var sealKey []byte
	err := h.db.QueryRowContext(r.Context(), `SELECT p.platform,p.token,p.seal_key,p.apns_env,p.locale
		FROM push_devices p JOIN devices d ON (d.space_id,d.id)=(p.space_id,p.device_id)
		WHERE p.space_id=? AND p.device_id=? AND d.token=? AND d.revoked=0`,
		a.space, a.device, a.token).Scan(&platform, &token, &sealKey, &apnsEnv, &devLocale)
	if errors.Is(err, sql.ErrNoRows) {
		return problem{400, trLocale(reqLoc, "请先开启锁屏与后台通知", "Enable push notifications first")}
	}
	if err != nil {
		return err
	}
	loc := devLocale
	if loc == "" {
		loc = reqLoc
	}
	if !h.push.Available(platform) {
		return problem{503, trLocale(loc, "Hub 尚未配置此平台的系统推送", "Push notifications for this platform are not configured on Hub")}
	}
	testSummary := trLocale(loc, "APNs 推送链路工作正常", "APNs push delivery is working")
	if platform == "android" {
		testSummary = trLocale(loc, "FCM 推送链路工作正常", "FCM push delivery is working")
	}
	notice := p.PushNotice{
		HubID:    h.identity.ID,
		SpaceID:  a.space,
		DeviceID: a.device,
		RunID:    p.NewID(),
		Kind:     "test",
		Summary:  testSummary,
	}
	envelope, err := p.SealPush(notice, sealKey)
	if err != nil {
		return err
	}
	timeout, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	resolvedEnv, err := h.push.SendNoticeWithLocale(timeout, platform, token, apnsEnv, loc, envelope)
	if err != nil {
		if errors.Is(err, pushclient.ErrInvalidPushToken) {
			_, _ = h.db.ExecContext(r.Context(), "DELETE FROM push_devices WHERE space_id=? AND device_id=? AND token=?", a.space, a.device, token)
			return problem{410, trLocale(loc, "推送令牌已失效，请重新开启锁屏通知", "Push token expired. Please re-enable push notifications")}
		}
		return problem{502, err.Error()}
	}
	if platform == "ios" && resolvedEnv != "" && resolvedEnv != apnsEnv {
		_, _ = h.db.ExecContext(r.Context(), "UPDATE push_devices SET apns_env=? WHERE space_id=? AND device_id=? AND token=?", resolvedEnv, a.space, a.device, token)
		_, _ = h.db.ExecContext(r.Context(), "UPDATE live_activity_devices SET apns_env=? WHERE space_id=? AND device_id=? AND apns_env=''", resolvedEnv, a.space, a.device)
	}
	return send(w, true)
}

func (h *Hub) registerPush(ctx context.Context, a principal, platform string, in p.PushRegistration) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A reinstall may preserve the OS token while pairing creates a new device.
	var space, device, owner string
	err = tx.QueryRowContext(ctx, `SELECT p.space_id,p.device_id,d.user_id FROM push_devices p JOIN devices d ON (p.space_id,p.device_id)=(d.space_id,d.id) WHERE p.platform=? AND p.token=?`, platform, in.Token).Scan(&space, &device, &owner)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	case space != a.space || owner != a.user:
		return conflict(trLocale(in.Locale, "此推送设备已绑定其他账号或空间", "This push device is already bound to another account or space"))
	case device != a.device:
		if _, err = tx.ExecContext(ctx, "DELETE FROM push_devices WHERE space_id=? AND device_id=?", space, device); err != nil {
			return err
		}
	}
	silenceVal, reqVal, resVal, failVal, laSilenceVal := 1, 1, 1, 1, 0
	laMode := "always"
	var exSilence, exReq, exRes, exFail, exLaSilence int
	var exLaMode string
	if tx.QueryRowContext(ctx, `SELECT silence_when_desktop_active,notify_requests,notify_results,notify_failures,live_activity_mode,live_activity_silence
		FROM push_devices WHERE space_id=? AND device_id=?`, a.space, a.device).Scan(&exSilence, &exReq, &exRes, &exFail, &exLaMode, &exLaSilence) == nil {
		silenceVal, reqVal, resVal, failVal, laSilenceVal = exSilence, exReq, exRes, exFail, exLaSilence
		if validLiveActivityMode(exLaMode) {
			laMode = exLaMode
		}
	}
	if in.SilenceWhenDesktopActive != nil {
		silenceVal = boolToInt(*in.SilenceWhenDesktopActive)
	}
	if in.NotifyRequests != nil {
		reqVal = boolToInt(*in.NotifyRequests)
	}
	if in.NotifyResults != nil {
		resVal = boolToInt(*in.NotifyResults)
	}
	if in.NotifyFailures != nil {
		failVal = boolToInt(*in.NotifyFailures)
	}
	if in.LiveActivityMode != nil {
		laMode = *in.LiveActivityMode
	}
	if in.LiveActivitySilence != nil {
		laSilenceVal = boolToInt(*in.LiveActivitySilence)
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO push_devices(space_id,device_id,platform,token,seal_key,apns_env,locale,silence_when_desktop_active,notify_requests,notify_results,notify_failures,live_activity_mode,live_activity_silence)
		SELECT space_id,id,platform,?,?,?,?,?,?,?,?,?,? FROM devices WHERE space_id=? AND id=? AND token=? AND revoked=0
		ON CONFLICT(space_id,device_id) DO UPDATE SET token=excluded.token,seal_key=excluded.seal_key,
		apns_env=CASE WHEN excluded.apns_env<>'' THEN excluded.apns_env WHEN push_devices.token=excluded.token THEN push_devices.apns_env ELSE '' END,
		locale=CASE WHEN excluded.locale<>'' THEN excluded.locale ELSE push_devices.locale END,
		silence_when_desktop_active=excluded.silence_when_desktop_active,notify_requests=excluded.notify_requests,
		notify_results=excluded.notify_results,notify_failures=excluded.notify_failures,
		live_activity_mode=excluded.live_activity_mode,live_activity_silence=excluded.live_activity_silence`,
		in.Token, in.Key, in.Environment, in.Locale, silenceVal, reqVal, resVal, failVal, laMode, laSilenceVal, a.space, a.device, a.token)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return denied
	}
	if platform == "ios" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO live_activity_devices(space_id,device_id,platform,mode,silence,apns_env,locale)
			VALUES(?,?,'ios',?,?,?,?)
			ON CONFLICT(space_id,device_id) DO UPDATE SET
			mode=CASE WHEN ?=1 THEN excluded.mode ELSE live_activity_devices.mode END,
			silence=CASE WHEN ?=1 THEN excluded.silence ELSE live_activity_devices.silence END,
			apns_env=CASE WHEN excluded.apns_env<>'' THEN excluded.apns_env ELSE live_activity_devices.apns_env END,
			locale=CASE WHEN excluded.locale<>'' THEN excluded.locale ELSE live_activity_devices.locale END`,
			a.space, a.device, laMode, laSilenceVal, in.Environment, in.Locale, boolToInt(in.LiveActivityMode != nil), boolToInt(in.LiveActivitySilence != nil)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func noticeKind(r p.Record) string {
	if r.Private || r.Superseded || r.ChatID == "" {
		return ""
	}
	if r.Kind == "request" && r.Status == "pending" {
		return "request"
	}
	if r.Kind == "run" {
		switch r.Status {
		case "failed", "interrupted":
			return "failure"
		case "completed":
			return "result"
		}
	}
	return ""
}

func (h *Hub) queuePush(tx *sql.Tx, a principal, r p.Record) error {
	return h.queuePagePush(tx, a, r, "")
}

func (h *Hub) queuePagePush(tx *sql.Tx, a principal, r p.Record, path string) error {
	kind := noticeKind(r)
	if kind == "" {
		return nil
	}
	filterCol := "p.notify_results"
	switch kind {
	case "request":
		filterCol = "p.notify_requests"
	case "failure":
		filterCol = "p.notify_failures"
	}
	now := time.Now()
	_, err := tx.Exec(`INSERT INTO push_outbox(space_id,recipient,host,kind,object,status,due,expires,source_page)
		SELECT p.space_id,p.device_id,?,?,?,?,?,?,? FROM push_devices p JOIN devices d ON d.space_id=p.space_id AND d.id=p.device_id
		WHERE p.space_id=? AND d.user_id=? AND d.revoked=0 AND d.role='controller' AND `+filterCol+`=1
		ON CONFLICT(space_id,recipient,host,kind,object) DO UPDATE SET status=excluded.status,due=excluded.due,expires=excluded.expires,source_page=excluded.source_page,attempts=0`,
		a.device, r.Kind, r.ID, r.Status, now.Unix(), now.Add(24*time.Hour).Unix(), path, a.space, a.user)
	if err == nil {
		// Suppress browser Web Push while the host desktop is actively in use,
		// and deduplicate per (user, host, kind, object, status) so hot-cache
		// page revisions never re-fire old notifications.
		var desktopActiveUntil int64
		_ = tx.QueryRow("SELECT desktop_active_until FROM devices WHERE space_id=? AND id=?", a.space, a.device).Scan(&desktopActiveUntil)
		if desktopActiveUntil <= now.Unix() {
			_, _ = tx.Exec("DELETE FROM webpush_sent WHERE sent_at < ?", now.Add(-7*24*time.Hour).Unix())
			res, sentErr := tx.Exec(`INSERT OR IGNORE INTO webpush_sent(user_id,host,kind,object,status,sent_at) VALUES(?,?,?,?,?,?)`,
				a.user, a.device, r.Kind, r.ID, r.Status, now.Unix())
			if sentErr == nil {
				if inserted, _ := res.RowsAffected(); inserted > 0 {
					customTitle := strings.TrimSpace(r.Title)
					reqType := r.Type
					tag := fmt.Sprintf("lever:%s:%s", kind, r.ID)
					h.DispatchWebPushUserLocalized(a.user, kind, func(locale string) WebPushPayload {
						title := "Lever"
						body := trLocale(locale, "任务有新状态", "Task status updated")
						switch kind {
						case "request":
							title = trLocale(locale, "Lever 待处理", "Lever Action Required")
							if reqType == "question" {
								body = trLocale(locale, "有 Agent 提问等待你回答", "An Agent has a question waiting for your answer")
							} else {
								body = trLocale(locale, "有 Agent 审批请求等待你确认", "An Agent approval request is waiting for your review")
							}
						case "failure":
							title = trLocale(locale, "Lever 执行异常", "Lever Run Failed")
							body = trLocale(locale, "有任务执行失败或中断，点击查看", "A run failed or was interrupted. Tap to view")
						case "result":
							title = trLocale(locale, "Lever 任务完成", "Lever Run Completed")
							body = trLocale(locale, "有任务已完成，点击查看结果", "A run finished. Tap to view results")
						}
						if customTitle != "" {
							body = clipRunes(customTitle, 80)
						}
						return WebPushPayload{
							Kind:  kind,
							Title: title,
							Body:  body,
							Tag:   tag,
							URL:   "/",
						}
					})
				}
			}
		}
	}
	return err
}

func (h *Hub) enrichPushNotice(ctx context.Context, notice *p.PushNotice, sourcePage string, r p.Record, hostName, locale string) {
	notice.DeviceName = clipRunes(hostName, 24)
	switch notice.Kind {
	case "request":
		if r.Type == "question" {
			notice.RequestKind = "question"
			notice.Summary = trLocale(locale, "等待你回答，点击处理", "Waiting for your answer. Tap to respond")
		} else {
			notice.RequestKind = "approval"
			if strings.TrimSpace(r.Title) != "" {
				notice.Summary = clipRunes(r.Title, 80)
			} else {
				notice.Summary = trLocale(locale, "等待你审批，点击处理", "Waiting for your approval. Tap to review")
			}
			if r.AllowOnce != nil && r.AllowOnce.OptionID != "" {
				notice.AllowOptionID = r.AllowOnce.OptionID
			}
			for _, opt := range r.Options {
				if opt.Allow && notice.AllowOptionID == "" {
					notice.AllowOptionID = opt.ID
				}
				if !opt.Allow && notice.DenyOptionID == "" {
					notice.DenyOptionID = opt.ID
				}
			}
		}
	case "failure":
		if r.Status == "interrupted" {
			notice.Summary = trLocale(locale, "执行已中断，点击查看", "Run interrupted. Tap to view")
		} else {
			notice.Summary = trLocale(locale, "执行失败，点击查看", "Run failed. Tap to view")
		}
	case "result":
		notice.Summary = trLocale(locale, "任务已完成，点击查看结果", "Task completed. Tap to view result")
	}

	var agentID, agentName, sessionTitle string
	if sourcePage != "" {
		var overviewRaw []byte
		err := h.rdb().QueryRowContext(ctx, `SELECT hp.data FROM node_hot_pages hp JOIN devices host ON (host.space_id,host.id)=(hp.space_id,hp.device_id)
			WHERE hp.space_id=? AND hp.device_id=? AND hp.path='overview' AND hp.epoch=json_extract(nullif(host.node,''),'$.cacheEpoch') AND host.revoked=0`,
			notice.SpaceID, notice.DeviceID).Scan(&overviewRaw)
		if err == nil && len(overviewRaw) > 0 {
			var ov struct {
				Agents        []model.Agent        `json:"agents"`
				Chats         []model.Chat         `json:"chats"`
				Conversations []model.Conversation `json:"conversations"`
			}
			if json.Unmarshal(overviewRaw, &ov) == nil {
				for _, c := range ov.Conversations {
					if r.SessionID != "" && c.ID == r.SessionID {
						if c.AgentID != "" {
							agentID = c.AgentID
						}
						if c.Title != "" {
							sessionTitle = c.Title
						}
						break
					}
				}
				for _, c := range ov.Chats {
					if c.ID == r.ChatID {
						if agentID == "" {
							agentID = c.AgentID
						}
						if sessionTitle == "" && c.Title != "" {
							sessionTitle = c.Title
						}
						break
					}
				}
				for _, ag := range ov.Agents {
					if ag.ID == agentID {
						agentName = ag.Name
						break
					}
				}
			}
		}
	}
	notice.AgentID = agentID
	notice.AgentName = clipRunes(agentName, 32)
	notice.SessionTitle = clipRunes(sessionTitle, 48)
}

type delivery struct {
	id                                                  int64
	attempts                                            int
	status, platform, token, apnsEnv, locale, recipient string
	notice                                              p.PushNotice
}

func (h *Hub) deliverNext(ctx context.Context) (bool, error) {
	var d delivery
	var sourcePage, kind, object, hostName string
	var raw sql.NullString
	var expires int64
	var active bool
	var silenceWhenDesktopActive, notifyRequests, notifyResults, notifyFailures bool
	var desktopActiveUntil int64
	var sealKey []byte
	nowUnix := time.Now().Unix()
	err := h.db.QueryRowContext(ctx, `SELECT q.id,q.attempts,q.status,q.expires,p.platform,p.token,p.apns_env,p.locale,p.seal_key,
		p.silence_when_desktop_active,p.notify_requests,p.notify_results,p.notify_failures,
		host.desktop_active_until,host.name,q.recipient,q.space_id,q.host,q.source_page,q.kind,q.object,(host.revoked=0 AND dest.revoked=0)
		FROM push_outbox q JOIN push_devices p ON p.space_id=q.space_id AND p.device_id=q.recipient
		JOIN devices host ON host.space_id=q.space_id AND host.id=q.host JOIN devices dest ON dest.space_id=q.space_id AND dest.id=q.recipient
		WHERE q.due<=? ORDER BY q.due,q.id LIMIT 1`, nowUnix).Scan(
		&d.id, &d.attempts, &d.status, &expires, &d.platform, &d.token, &d.apnsEnv, &d.locale, &sealKey,
		&silenceWhenDesktopActive, &notifyRequests, &notifyResults, &notifyFailures,
		&desktopActiveUntil, &hostName, &d.recipient, &d.notice.SpaceID, &d.notice.DeviceID, &sourcePage, &kind, &object, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var r p.Record
	if sourcePage != "" {
		field := "$.runs"
		if kind == "request" {
			field = "$.requests"
		}
		err = h.rdb().QueryRowContext(ctx, `SELECT item.value FROM node_hot_pages hp JOIN devices host ON (host.space_id,host.id)=(hp.space_id,hp.device_id),json_each(hp.data,?) item
			WHERE hp.space_id=? AND hp.device_id=? AND hp.path=? AND hp.epoch=json_extract(nullif(host.node,''),'$.cacheEpoch') AND host.revoked=0 AND json_extract(item.value,'$.id')=?`, field, d.notice.SpaceID, d.notice.DeviceID, sourcePage, object).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			raw = sql.NullString{}
		} else if err != nil {
			return false, err
		}
	}
	if raw.Valid {
		if err = json.Unmarshal([]byte(raw.String), &r); err != nil {
			return false, err
		}
	}
	if sourcePage != "" && raw.Valid {
		r.Kind = kind
	}
	d.notice.Kind = noticeKind(r)
	allowed := (d.notice.Kind == "request" && notifyRequests) ||
		(d.notice.Kind == "result" && notifyResults) ||
		(d.notice.Kind == "failure" && notifyFailures)
	silenced := silenceWhenDesktopActive && desktopActiveUntil > nowUnix
	if active && allowed && !silenced && expires > nowUnix && d.notice.Kind != "" && r.Status == d.status {
		d.notice.HubID = h.identity.ID
		d.notice.ChatID, d.notice.SessionID, d.notice.RunID = r.ChatID, r.SessionID, r.RunID
		if r.Kind == "request" {
			d.notice.RequestID = r.ID
		} else {
			d.notice.RunID = r.ID
		}
		h.enrichPushNotice(ctx, &d.notice, sourcePage, r, hostName, d.locale)
		if d.notice.SessionID != "" && strings.HasPrefix(sourcePage, "chats/") {
			d.notice.SessionID = ""
		}
		envelope, err := p.SealPush(d.notice, sealKey)
		if err != nil {
			return false, err
		}
		timeout, cancel := context.WithTimeout(ctx, 12*time.Second)
		resolvedEnv, err := h.push.SendNoticeWithLocale(timeout, d.platform, d.token, d.apnsEnv, d.locale, envelope)
		cancel()
		if errors.Is(err, pushclient.ErrInvalidPushToken) {
			_, err = h.db.ExecContext(ctx, "DELETE FROM push_devices WHERE space_id=? AND device_id=? AND token=?", d.notice.SpaceID, d.recipient, d.token)
			// A simultaneous token rotation should retry this job using the new token.
			return true, err
		}
		if err != nil {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			slog.Warn("Mobile push deferred", "platform", d.platform, "attempt", d.attempts+1, "error", err)
			delay := min(3600, 5<<min(d.attempts, 10))
			_, err = h.db.ExecContext(ctx, "UPDATE push_outbox SET attempts=attempts+1,due=? WHERE id=? AND status=?", time.Now().Unix()+int64(delay), d.id, d.status)
			return true, err
		}
		if d.platform == "ios" && resolvedEnv != "" && resolvedEnv != d.apnsEnv {
			_, _ = h.db.ExecContext(ctx, "UPDATE push_devices SET apns_env=? WHERE space_id=? AND device_id=? AND token=?", resolvedEnv, d.notice.SpaceID, d.recipient, d.token)
			_, _ = h.db.ExecContext(ctx, "UPDATE live_activity_devices SET apns_env=? WHERE space_id=? AND device_id=? AND apns_env=''", resolvedEnv, d.notice.SpaceID, d.recipient)
		}
	}
	_, err = h.db.ExecContext(ctx, "DELETE FROM push_outbox WHERE id=? AND status=?", d.id, d.status)
	return true, err
}

// RunPush owns delivery for the lifetime of the single Hub process. The
// outbox and the archive change that created it commit together.
func (h *Hub) RunPush(ctx context.Context) {
	if h.push == nil {
		return
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		more, err := h.deliverNext(ctx)
		live, liveErr := h.deliverLiveActivity(ctx)
		if liveErr != nil && ctx.Err() == nil {
			slog.Error("Live activity delivery", "error", liveErr)
		}
		more = more || live
		if err != nil && ctx.Err() == nil {
			slog.Error("Mobile push queue", "error", err)
		}
		if more && err == nil && liveErr == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
