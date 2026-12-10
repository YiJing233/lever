package remote

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sideshow/apns2"
	"lever/internal/app"
	"lever/internal/model"
	"lever/internal/pushclient"
	p "lever/internal/remoteproto"
	"lever/internal/store"
)

func TestDirectLANPushAndLiveActivity(t *testing.T) {
	a, err := app.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })

	var deliveries []struct {
		pushType string
		body     []byte
	}
	apns := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		deliveries = append(deliveries, struct {
			pushType string
			body     []byte
		}{pushType: r.Header.Get("apns-push-type"), body: b})
	}))
	defer apns.Close()

	h := &Host{App: a, ctx: t.Context(), pushWake: make(chan struct{}, 1)}
	h.SetPushProviders(&pushclient.Providers{
		Topic: "app.lever.mobile",
		Apple: &apns2.Client{Host: apns.URL, HTTPClient: apns.Client()},
	})

	id := a.Store.DeviceID
	scope := model.SharedScope{HubID: id, SpaceID: id}
	ctrlID := "ios-phone-1"
	cred := p.Membership{
		Hub:       p.Identity{ID: id},
		SpaceID:   id,
		SpaceKind: "personal",
		UserID:    "local",
		DeviceID:  id,
		Role:      p.Workstation,
	}
	agent := model.Agent{ID: "agent-1", Name: "Coder"}
	chat := model.Chat{ID: "chat-1", AgentID: "agent-1", Title: "Fix Live Activity"}
	sess := model.Session{ID: "sess-1", ChatID: "chat-1", AgentID: "agent-1", Kind: "main"}
	err = a.Store.Write(t.Context(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO remote_memberships(hub,space,origin,credential,expose_all,lan,policy,epoch) VALUES(?,?,?, ?,1,1,1,'e1')`,
			id, id, "", store.JSON(cred)); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO remote_access(hub,space,level,read_only,confirm) VALUES(?,?,?,0,0)`, id, id, p.AccessChat); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO remote_trusted_controllers(hub,space,controller,pub,name) VALUES(?,?,?,?,'iPhone')`,
			id, id, ctrlID, []byte("01234567890123456789012345678901")); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO agents(id,data) VALUES(?,?)`, agent.ID, store.JSON(agent)); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO chats(id,agent_id,data) VALUES(?,?,?)`, chat.ID, chat.AgentID, store.JSON(chat)); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO sessions(id,chat_id,kind,data) VALUES(?,?,?,?)`, sess.ID, sess.ChatID, sess.Kind, store.JSON(sess)); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	actor := peerActor{scope: scope, user: "local", device: ctrlID}
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var rbody io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rbody = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, path, rbody)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.servePeer(rec, req, actor)
		return rec
	}

	// 1. Check GET /peer/v1/push reports available=true.
	rec := call("GET", "/peer/v1/push", nil)
	if rec.Code != 200 {
		t.Fatalf("GET push: %d %s", rec.Code, rec.Body.String())
	}
	var settings p.PushSettings
	if err := json.Unmarshal(rec.Body.Bytes(), &settings); err != nil || !settings.Available || settings.Enabled {
		t.Fatalf("unexpected settings: %+v, err=%v", settings, err)
	}

	// 2. Register Push-to-Start WITHOUT enabling regular Alert Push (decoupled).
	rec = call("PUT", "/peer/v1/push/live-activity-start", p.LiveActivityStartRegistration{Token: strings.Repeat("de", 32)})
	if rec.Code != 200 {
		t.Fatalf("PUT live-activity-start: %d %s", rec.Code, rec.Body.String())
	}

	// Insert an active running run -> should trigger direct Push-to-Start with space="direct:<deviceId>".
	nowISO := time.Now().UTC().Format(time.RFC3339Nano)
	run := model.Run{ID: "run-1", SessionID: sess.ID, ChatID: chat.ID, AgentID: agent.ID, Status: "running", CreatedAt: nowISO, StartedAt: nowISO}
	if err := a.Store.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO runs(id,session_id,chat_id,agent_id,command_id,input_hash,status,data) VALUES(?,?,?,?,?,?,?,?)`,
			run.ID, run.SessionID, run.ChatID, run.AgentID, "cmd-1", "h1", run.Status, store.JSON(run))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.reconcileDirectLiveActivities(t.Context()); err != nil {
		t.Fatal(err)
	}
	sent, err := h.deliverDirectLiveActivity(t.Context())
	if err != nil || !sent || len(deliveries) != 1 {
		t.Fatalf("expected direct Push-to-Start delivery, sent=%v err=%v len=%d", sent, err, len(deliveries))
	}
	var startDoc struct {
		Aps struct {
			Event      string         `json:"event"`
			StaleDate  int64          `json:"stale-date"`
			Attributes map[string]any `json:"attributes"`
		} `json:"aps"`
	}
	if err := json.Unmarshal(deliveries[0].body, &startDoc); err != nil {
		t.Fatal(err)
	}
	if startDoc.Aps.Event != "start" || startDoc.Aps.StaleDate <= 0 || startDoc.Aps.Attributes["space"] != "direct:"+id {
		t.Fatalf("unexpected direct start payload: %+v", startDoc.Aps)
	}

	// 3. Register activity push token with matching baseline -> no redundant push.
	deliveries = nil
	rec = call("PUT", "/peer/v1/push/live-activity", p.LiveActivityRegistration{
		ActivityID: "act-1",
		Token:      strings.Repeat("bc", 32),
		State:      &p.LiveActivityBaseline{Phase: "running", RunningCount: 1},
	})
	if rec.Code != 200 {
		t.Fatalf("PUT live-activity: %d %s", rec.Code, rec.Body.String())
	}
	if sent, err := h.deliverDirectLiveActivity(t.Context()); err != nil || sent {
		t.Fatalf("expected no redundant push after matching baseline: sent=%v err=%v", sent, err)
	}

	// 4. Enable encrypted Alert Push and send a test notification.
	sealKey := make([]byte, 32)
	_, _ = rand.Read(sealKey)
	rec = call("PUT", "/peer/v1/push", p.PushRegistration{Token: strings.Repeat("aa", 32), Key: sealKey})
	if rec.Code != 200 {
		t.Fatalf("PUT push: %d %s", rec.Code, rec.Body.String())
	}
	rec = call("POST", "/peer/v1/push/test", nil)
	if rec.Code != 200 || len(deliveries) != 1 || deliveries[0].pushType != "alert" {
		t.Fatalf("POST push/test failed: code=%d deliveries=%d", rec.Code, len(deliveries))
	}
	var alertDoc struct {
		Lever string `json:"lever"`
	}
	if err := json.Unmarshal(deliveries[0].body, &alertDoc); err != nil {
		t.Fatal(err)
	}
	opened, err := p.OpenPush(alertDoc.Lever, sealKey)
	if err != nil || opened.Kind != "test" || opened.DeviceID != id {
		t.Fatalf("failed to decrypt direct test push: %+v err=%v", opened, err)
	}

	// 5. Complete run-1 -> both encrypted result Alert Push AND two-phase Live Activity update fire!
	deliveries = nil
	seenReqs := map[string]bool{}
	seenRuns := map[string]int64{}
	run.Status = "completed"
	run.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err := a.Store.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE runs SET status=?,data=? WHERE id=?`, run.Status, store.JSON(run), run.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.scanDirectPushEvents(t.Context(), seenReqs, seenRuns); err != nil {
		t.Fatal(err)
	}
	if err := h.reconcileDirectLiveActivities(t.Context()); err != nil {
		t.Fatal(err)
	}
	if sent, err := h.deliverDirectPushNext(t.Context()); err != nil || !sent {
		t.Fatalf("expected direct alert push on run completion: sent=%v err=%v", sent, err)
	}
	if sent, err := h.deliverDirectLiveActivity(t.Context()); err != nil || !sent {
		t.Fatalf("expected direct live activity finishing update: sent=%v err=%v", sent, err)
	}
	if len(deliveries) != 2 {
		t.Fatalf("expected 2 deliveries (alert + liveactivity), got %d", len(deliveries))
	}
	var resultAlert struct {
		Lever string `json:"lever"`
	}
	_ = json.Unmarshal(deliveries[0].body, &resultAlert)
	openedResult, err := p.OpenPush(resultAlert.Lever, sealKey)
	if err != nil || openedResult.Kind != "result" || openedResult.AgentName != "Coder" || openedResult.SessionTitle != "Fix Live Activity" {
		t.Fatalf("unexpected direct result push: %+v err=%v", openedResult, err)
	}
	var finishDoc struct {
		Aps struct {
			Event string         `json:"event"`
			Alert map[string]any `json:"alert"`
			State struct {
				Phase          string `json:"phase"`
				CompletedCount int    `json:"completedCount"`
			} `json:"content-state"`
		} `json:"aps"`
	}
	_ = json.Unmarshal(deliveries[1].body, &finishDoc)
	if finishDoc.Aps.Event != "update" || finishDoc.Aps.State.Phase != "completed" || finishDoc.Aps.State.CompletedCount != 1 || finishDoc.Aps.Alert != nil {
		t.Fatalf("unexpected direct finishing update (regular push active -> no duplicate alert): %+v", finishDoc.Aps)
	}

	// Fast-forward dismiss_at -> Phase 2 silent end!
	deliveries = nil
	if err := a.Store.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE remote_live_activities SET dismiss_at=unixepoch()-1`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if sent, err := h.deliverDirectLiveActivity(t.Context()); err != nil || !sent || len(deliveries) != 1 {
		t.Fatalf("expected silent end after hold expiry: sent=%v err=%v len=%d", sent, err, len(deliveries))
	}
	var endDoc struct {
		Aps struct {
			Event string `json:"event"`
		} `json:"aps"`
	}
	_ = json.Unmarshal(deliveries[0].body, &endDoc)
	if endDoc.Aps.Event != "end" {
		t.Fatalf("expected end event, got %+v", endDoc.Aps)
	}
}

func TestDirectLANDualAPNsEnvFallbackAndLearning(t *testing.T) {
	a, err := app.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })

	devTok := strings.Repeat("5a", 32)
	var prodHits, devHits int
	prodAPNs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prodHits++
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"reason":"BadDeviceToken"}`))
	}))
	defer prodAPNs.Close()
	devAPNs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		devHits++
		w.WriteHeader(http.StatusOK)
	}))
	defer devAPNs.Close()

	h := &Host{App: a, ctx: t.Context(), pushWake: make(chan struct{}, 1)}
	h.SetPushProviders(&pushclient.Providers{
		Topic:    "app.lever.mobile",
		Apple:    &apns2.Client{Host: prodAPNs.URL, HTTPClient: prodAPNs.Client()},
		AppleDev: &apns2.Client{Host: devAPNs.URL, HTTPClient: devAPNs.Client()},
	})

	id := a.Store.DeviceID
	ctrlID := "ios-dev-phone"
	cred := p.Membership{Hub: p.Identity{ID: id}, SpaceID: id, SpaceKind: "personal", UserID: "local", DeviceID: id, Role: p.Workstation}
	if err := a.Store.Write(t.Context(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO remote_memberships(hub,space,origin,credential,expose_all,lan,policy,epoch) VALUES(?,?,?,?,1,1,1,'e1')`,
			id, id, "", store.JSON(cred)); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO remote_access(hub,space,level,read_only,confirm) VALUES(?,?,?,0,0)`, id, id, p.AccessChat); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO remote_trusted_controllers(hub,space,controller,pub,name) VALUES(?,?,?,?,'iPhone')`,
			id, id, ctrlID, []byte("01234567890123456789012345678901"))
		return err
	}); err != nil {
		t.Fatal(err)
	}

	actor := peerActor{scope: model.SharedScope{HubID: id, SpaceID: id}, user: "local", device: ctrlID}
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var rbody io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rbody = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, path, rbody)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.servePeer(rec, req, actor)
		return rec
	}

	sealKey := make([]byte, 32)
	_, _ = rand.Read(sealKey)
	if rec := call("PUT", "/peer/v1/push", p.PushRegistration{Token: devTok, Key: sealKey}); rec.Code != 200 {
		t.Fatalf("PUT push: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call("POST", "/peer/v1/push/test", nil); rec.Code != 200 {
		t.Fatalf("first test push failed: %d %s", rec.Code, rec.Body.String())
	}
	if prodHits != 1 || devHits != 1 {
		t.Fatalf("expected prod fallback to dev, got prod=%d dev=%d", prodHits, devHits)
	}
	prodHits, devHits = 0, 0
	if rec := call("POST", "/peer/v1/push/test", nil); rec.Code != 200 {
		t.Fatalf("second test push failed: %d %s", rec.Code, rec.Body.String())
	}
	if prodHits != 0 || devHits != 1 {
		t.Fatalf("expected learned direct dev hit, got prod=%d dev=%d", prodHits, devHits)
	}
}
