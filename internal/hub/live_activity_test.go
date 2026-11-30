package hub

import (
	"crypto/ed25519"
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
	"lever/internal/pushclient"
	p "lever/internal/remoteproto"
)

func TestLiveActivityReconciliationAndTwoPhaseLifecycle(t *testing.T) {
	h, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err := h.Setup("owner", "a fixture password"); err != nil {
		t.Fatal(err)
	}
	var space, user string
	if err := h.db.QueryRow("SELECT space_id,user_id FROM memberships").Scan(&space, &user); err != nil {
		t.Fatal(err)
	}

	var posted []byte
	apns := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posted, _ = io.ReadAll(r.Body)
	}))
	defer apns.Close()
	h.push = &pushclient.Providers{
		Topic: "app.lever.mobile",
		Apple: &apns2.Client{Host: apns.URL, HTTPClient: apns.Client()},
	}
	api := httptest.NewServer(h.Handler(nil))
	defer api.Close()

	makeDev := func(role p.Role, platform string) p.ClientState {
		pub, priv, _ := ed25519.GenerateKey(rand.Reader)
		m := p.Membership{Hub: h.identity, SpaceID: space, UserID: user, Role: role, DeviceID: p.NewID(), Token: p.Token()}
		if _, err := h.db.Exec("INSERT INTO devices(space_id,id,user_id,name,platform,role,pub,token,generation) VALUES(?,?,?,'dev',?,?,?,?,1)",
			space, m.DeviceID, user, platform, role, []byte(pub), p.Digest([]byte(m.Token))); err != nil {
			t.Fatal(err)
		}
		return p.ClientState{Membership: m, Key: priv, Origin: api.URL}
	}
	phone := makeDev(p.Controller, "ios")
	host := makeDev(p.Workstation, "darwin")
	hostID := host.Membership.DeviceID

	type apsDoc struct {
		Aps struct {
			Event     string         `json:"event"`
			Timestamp int64          `json:"timestamp"`
			StaleDate int64          `json:"stale-date"`
			Alert     map[string]any `json:"alert"`
			State     activityState  `json:"content-state"`
		} `json:"aps"`
	}
	deliver := func(want bool) *apsDoc {
		t.Helper()
		posted = nil
		more, err := h.deliverLiveActivity(t.Context())
		if err != nil || more != want {
			t.Fatalf("deliverLiveActivity() = (%v, %v), want (%v, nil)", more, err, want)
		}
		if len(posted) == 0 {
			return nil
		}
		var doc apsDoc
		if err := json.Unmarshal(posted, &doc); err != nil {
			t.Fatalf("unmarshal APNs payload: %v: %s", err, string(posted))
		}
		return &doc
	}
	replace := func(items ...p.LiveRunItem) {
		t.Helper()
		if err := write(h.db, func(tx *sql.Tx) error {
			return replaceHostLiveRuns(tx, space, hostID, user, items)
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Register regular Alert Push (with notifyResults=true, silenceWhenDesktopActive=true).
	if err := phone.Do(t.Context(), "PUT", phone.SpacePath()+"/push", p.PushRegistration{
		Token: strings.Repeat("aa", 32),
		Key:   make([]byte, 32),
	}, nil); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Unix()
	replace(p.LiveRunItem{RunID: "run-1", SessionID: "s1", Phase: "running", StartedAt: now})
	if err := phone.Do(t.Context(), "PUT", phone.SpacePath()+"/push/live-activity", p.LiveActivityRegistration{
		ActivityID: "act-1",
		Token:      strings.Repeat("bb", 32),
		State:      &p.LiveActivityBaseline{Phase: "running", RunningCount: 1, StartedAt: now},
	}, nil); err != nil {
		t.Fatal(err)
	}
	// Baseline matched -> no redundant push.
	if doc := deliver(false); doc != nil {
		t.Fatalf("expected no redundant push on matching baseline, got %+v", doc)
	}

	// 1. Short run finishes while run-1 is dropped/superseded in authoritative replace.
	replace(p.LiveRunItem{RunID: "run-short", SessionID: "s1", Phase: "completed", StartedAt: now, FinishedAt: now})
	// Regular push IS active & not silenced -> completion update stays silent (no double-buzz), stays visible for 90s!
	doc := deliver(true)
	if doc == nil || doc.Aps.Event != "update" || doc.Aps.State.Phase != "completed" || doc.Aps.State.CompletedCount != 1 {
		t.Fatalf("expected finishing update for completed run, got %+v", doc)
	}
	if doc.Aps.Alert != nil {
		t.Fatalf("expected no duplicate alert when regular result push is active, got %+v", doc.Aps.Alert)
	}

	// 2. New run starts during the 90s finishing hold -> reuses the same activity smoothly!
	replace(p.LiveRunItem{RunID: "run-2", SessionID: "s2", Phase: "running", StartedAt: now + 1})
	doc = deliver(true)
	if doc == nil || doc.Aps.Event != "update" || doc.Aps.State.Phase != "running" || doc.Aps.State.RunningCount != 1 {
		t.Fatalf("expected seamless reuse back to running, got %+v", doc)
	}

	// 3. Desktop becomes active (so regular Alert Push is silenced) and run-2 finishes ->
	// Live Activity SHOULD carry aps.alert so the user still gets completion feedback!
	if _, err := h.db.Exec("UPDATE devices SET desktop_active_until=? WHERE id=?", now+120, hostID); err != nil {
		t.Fatal(err)
	}
	replace(p.LiveRunItem{RunID: "run-2", SessionID: "s2", Phase: "completed", StartedAt: now + 1, FinishedAt: now + 2})
	doc = deliver(true)
	if doc == nil || doc.Aps.Event != "update" || doc.Aps.State.Phase != "completed" || doc.Aps.Alert == nil {
		t.Fatalf("expected completion alert when regular push is desktop-silenced, got %+v", doc)
	}

	// 4. Host disconnect cleanup: start run-3, then simulate disconnect grace firing -> silent end!
	replace(p.LiveRunItem{RunID: "run-3", SessionID: "s3", Phase: "running", StartedAt: now + 3})
	doc = deliver(true)
	if doc == nil || doc.Aps.State.Phase != "running" {
		t.Fatalf("expected running update, got %+v", doc)
	}
	// Clear recent terminals too so disconnect leaves zero active/recent runs.
	if _, err := h.db.Exec("DELETE FROM hub_live_runs WHERE phase IN ('completed','failed')"); err != nil {
		t.Fatal(err)
	}
	h.clearHostActiveLiveRuns(deviceKey{space, hostID}, user)
	doc = deliver(true)
	if doc == nil || doc.Aps.Event != "end" {
		t.Fatalf("expected silent end after host disconnect cleared active runs, got %+v", doc)
	}

	// 5. Stale activity token registration when no runs exist self-heals with immediate silent end.
	if err := phone.Do(t.Context(), "PUT", phone.SpacePath()+"/push/live-activity", p.LiveActivityRegistration{
		ActivityID: "act-stale",
		Token:      strings.Repeat("cc", 32),
		State:      &p.LiveActivityBaseline{Phase: "running", RunningCount: 1},
	}, nil); err != nil {
		t.Fatal(err)
	}
	doc = deliver(true)
	if doc == nil || doc.Aps.Event != "end" {
		t.Fatalf("expected immediate silent end for stale registration, got %+v", doc)
	}
}
