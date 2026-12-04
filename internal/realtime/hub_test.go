package realtime

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	cgo "github.com/centrifugal/centrifuge-go"
	"lever/internal/model"
	"lever/internal/store"
)

func TestBrokerPubSubRecoveryOverflowAndEphemeralLive(t *testing.T) {
	broker, err := New(Config{
		HistorySize: 4,
		HistoryTTL:  time.Minute,
		Authorize: func(_ context.Context, userID, channel string) bool {
			return userID == "user-1" && !strings.HasPrefix(channel, "forbidden:")
		},
		CheckOrigin: func(*http.Request) bool { return true },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer broker.Close(context.Background())

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		broker.ServeClient(w, r, r.Header.Get("X-Test-User"))
	}))
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")

	client := cgo.NewJsonClient(wsURL, cgo.Config{
		Header:            http.Header{"X-Test-User": {"user-1"}},
		MinReconnectDelay: 20 * time.Millisecond,
		MaxReconnectDelay: 100 * time.Millisecond,
	})
	defer client.Close()

	// 1. Unauthorized channel must be rejected.
	if err := client.Connect(); err != nil {
		t.Fatal(err)
	}
	forbidSub, err := client.NewSubscription("forbidden:secret")
	if err != nil {
		t.Fatal(err)
	}
	subErrCh := make(chan error, 1)
	forbidSub.OnError(func(e cgo.SubscriptionErrorEvent) {
		select {
		case subErrCh <- e.Error:
		default:
		}
	})
	forbidSub.OnUnsubscribed(func(e cgo.UnsubscribedEvent) {
		if e.Code != 0 {
			select {
			case subErrCh <- context.Canceled:
			default:
			}
		}
	})
	_ = forbidSub.Subscribe()
	select {
	case <-subErrCh:
	case <-time.After(3 * time.Second):
		t.Fatal("expected unauthorized subscription to fail")
	}

	// 2. Persisted chat channel delivers live events AND recovers missed events after disconnect.
	chatChannel := LocalChatChannel("chat-1")
	sub, err := client.NewSubscription(chatChannel)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var received []model.Event
	subEvents := make(chan cgo.SubscribedEvent, 8)
	pubNotify := make(chan model.Event, 16)
	sub.OnSubscribed(func(e cgo.SubscribedEvent) {
		subEvents <- e
	})
	sub.OnPublication(func(e cgo.PublicationEvent) {
		var ev model.Event
		if json.Unmarshal(e.Data, &ev) == nil {
			mu.Lock()
			received = append(received, ev)
			mu.Unlock()
			pubNotify <- ev
		}
	})
	if err := sub.Subscribe(); err != nil {
		t.Fatal(err)
	}
	select {
	case first := <-subEvents:
		if !first.Recoverable || !first.Positioned {
			t.Fatalf("expected recoverable+positioned chat channel, got %+v", first)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for initial subscribe")
	}

	if _, err := broker.Publish(chatChannel, model.Event{Type: "run", Sequence: 1, ChatID: "chat-1", RunID: "r1"}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-pubNotify:
		if ev.Sequence != 1 || ev.RunID != "r1" {
			t.Fatalf("unexpected first event: %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for first publication")
	}

	// Disconnect, publish 2 events (within HistorySize=4), reconnect -> automatic recovery!
	if err := client.Disconnect(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if _, err := broker.Publish(chatChannel, model.Event{Type: "run", Sequence: 2, ChatID: "chat-1", RunID: "r2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := broker.Publish(chatChannel, model.Event{Type: "run", Sequence: 3, ChatID: "chat-1", RunID: "r3"}); err != nil {
		t.Fatal(err)
	}
	if err := client.Connect(); err != nil {
		t.Fatal(err)
	}
	select {
	case rec := <-subEvents:
		if !rec.WasRecovering || !rec.Recovered {
			t.Fatalf("expected automatic recovery within history ring, got %+v", rec)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for recovered subscribe")
	}
	for _, wantSeq := range []int64{2, 3} {
		select {
		case ev := <-pubNotify:
			if ev.Sequence != wantSeq {
				t.Fatalf("recovered out-of-order seq=%d want=%d", ev.Sequence, wantSeq)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for recovered seq=%d", wantSeq)
		}
	}

	// 3. Overflow HistorySize=4 while disconnected -> reconnect reports WasRecovering=true, Recovered=false!
	if err := client.Disconnect(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	for seq := int64(4); seq <= 12; seq++ {
		if _, err := broker.Publish(chatChannel, model.Event{Type: "run", Sequence: seq, ChatID: "chat-1"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := client.Connect(); err != nil {
		t.Fatal(err)
	}
	select {
	case gap := <-subEvents:
		if !gap.WasRecovering || gap.Recovered {
			t.Fatalf("expected unrecovered gap after history overflow, got %+v", gap)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for post-overflow subscribe")
	}

	// 4. Ephemeral :live: channel has Recoverable=false and delivers latest-wins frames cleanly.
	liveChannel := LocalLiveChannel("chat-1")
	liveSub, err := client.NewSubscription(liveChannel)
	if err != nil {
		t.Fatal(err)
	}
	liveSubCh := make(chan cgo.SubscribedEvent, 2)
	livePubCh := make(chan model.Event, 4)
	liveSub.OnSubscribed(func(e cgo.SubscribedEvent) { liveSubCh <- e })
	liveSub.OnPublication(func(e cgo.PublicationEvent) {
		var ev model.Event
		if json.Unmarshal(e.Data, &ev) == nil {
			livePubCh <- ev
		}
	})
	if err := liveSub.Subscribe(); err != nil {
		t.Fatal(err)
	}
	select {
	case ls := <-liveSubCh:
		if ls.Recoverable {
			t.Fatalf("expected ephemeral :live: channel to disable recovery, got %+v", ls)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for live subscribe")
	}
	if _, err := broker.Publish(liveChannel, model.Event{
		Type:     "run-progress",
		ChatID:   "chat-1",
		RunID:    "r-live",
		Progress: &model.TextProgress{ID: "txt", Kind: "text", Rev: 9, Text: "streaming hello"},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-livePubCh:
		if ev.Progress == nil || ev.Progress.Rev != 9 || ev.Progress.Text != "streaming hello" {
			t.Fatalf("unexpected live event: %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for live event")
	}
}

func TestLANTokenSignParseVerify(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := SignLANToken("grant-payload.sig", priv)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := ParseLANToken(encoded)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if !tok.Verify(pub, now) {
		t.Fatal("expected valid LANToken to verify")
	}
	if tok.Verify(otherPub, now) {
		t.Fatal("expected wrong public key to fail verification")
	}
	if tok.Verify(pub, now.Add(2*time.Minute)) {
		t.Fatal("expected skewed timestamp to fail verification")
	}
	tok.Grant = "tampered"
	if tok.Verify(pub, now) {
		t.Fatal("expected tampered grant to fail verification")
	}
}

func TestHydrateEventsSkipsDeletedRunAndKeepsSibling(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()

	if err := st.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO agents(id,data) VALUES('a1',?)", store.JSON(model.Agent{ID: "a1", Name: "A1"})); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO chats(id,agent_id,data) VALUES('c1','a1',?)", store.JSON(model.Chat{ID: "c1", AgentID: "a1", Title: "C1"})); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO sessions(id,chat_id,kind,data) VALUES('s1','c1','main',?)", store.JSON(model.Session{ID: "s1", ChatID: "c1", AgentID: "a1", Kind: "main"})); err != nil {
			return err
		}
		r := model.Run{ID: "run-live", AgentID: "a1", ChatID: "c1", SessionID: "s1", Status: "completed"}
		return store.InsertRun(tx, &r, "cmd-1", "hash-1")
	}); err != nil {
		t.Fatal(err)
	}

	in := []model.Event{
		{Type: "run", Sequence: 1, ChatID: "c1", RunID: "run-deleted"},
		{Type: "run", Sequence: 2, ChatID: "c1", RunID: "run-live"},
	}
	got, err := st.HydrateEvents(ctx, in, true)
	if err != nil {
		t.Fatalf("HydrateEvents should skip deleted run instead of failing batch: %v", err)
	}
	if len(got) != 1 || got[0].RunID != "run-live" || got[0].Run == nil {
		t.Fatalf("unexpected hydrated events: %+v", got)
	}
}
