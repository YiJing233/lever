package hub

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	cgo "github.com/centrifugal/centrifuge-go"
	"lever/internal/model"
	"lever/internal/realtime"
	p "lever/internal/remoteproto"
	"lever/internal/syncrpc"
	"lever/internal/tunnelmux"
)

func TestDevicesOnlineRequiresTunnelForPeerNodes(t *testing.T) {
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
	api := httptest.NewServer(h.Handler(nil))
	defer api.Close()

	addDevice := func(role p.Role, node *p.NodeDescriptor) p.ClientState {
		pub, priv, _ := ed25519.GenerateKey(rand.Reader)
		m := p.Membership{Hub: h.identity, SpaceID: space, UserID: user, Role: role, DeviceID: p.NewID(), Token: p.Token()}
		nodeJSON := ""
		if node != nil {
			n := *node
			n.NodeID = m.DeviceID
			raw, _ := json.Marshal(n)
			nodeJSON = string(raw)
		}
		if _, err := h.db.Exec(
			"INSERT INTO devices(space_id,id,user_id,name,platform,role,pub,token,generation,node) VALUES(?,?,?,'fixture','darwin',?,?,?,?,?)",
			space, m.DeviceID, user, role, []byte(pub), p.Digest([]byte(m.Token)), 1, nodeJSON,
		); err != nil {
			t.Fatal(err)
		}
		return p.ClientState{Membership: m, Key: priv, Origin: api.URL}
	}

	phone := addDevice(p.Controller, nil)
	host := addDevice(p.Executor, &p.NodeDescriptor{
		ProtocolVersion:       1,
		MinCompatibleProtocol: 1,
		Features:              []string{p.FeaturePeer},
	})
	k := deviceKey{space: space, device: host.Membership.DeviceID}

	// Without an active unified tunnel session, online must be false (no split-brain).
	h.mu.Lock()
	h.links[k] = &link{}
	h.mu.Unlock()
	t.Cleanup(func() {
		h.mu.Lock()
		delete(h.links, k)
		h.mu.Unlock()
	})

	fetchHostOnline := func() bool {
		t.Helper()
		var list []p.Device
		if err := phone.Do(t.Context(), "GET", phone.SpacePath()+"/devices", nil, &list); err != nil {
			t.Fatal(err)
		}
		for _, d := range list {
			if d.ID == host.Membership.DeviceID {
				return d.Online
			}
		}
		t.Fatalf("host device %s missing from /devices", host.Membership.DeviceID)
		return false
	}

	if fetchHostOnline() {
		t.Fatal("expected host without active unified tunnel session to report online=false")
	}

	// Attach a unified SMUX tunnel session and verify watchNodes wakes immediately and online flips to true.
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	clientSess, err := tunnelmux.NewSMUXClient(c1)
	if err != nil {
		t.Fatal(err)
	}
	defer clientSess.Close()
	serverSess, err := tunnelmux.NewSMUXServer(c2)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSess.Close()

	nodeWatch := h.watchNodes()
	h.mu.Lock()
	h.links[k].session = clientSess
	h.mu.Unlock()
	h.notifyNodes()

	select {
	case <-nodeWatch:
	case <-time.After(time.Second):
		t.Fatal("expected watchNodes() channel to wake immediately on tunnel attach")
	}

	if !fetchHostOnline() {
		t.Fatal("expected host with active unified tunnel session to report online=true")
	}
	if !h.online(k) || !h.tunnelOnline(k) {
		t.Fatal("expected h.online and h.tunnelOnline to agree on unified session")
	}
}

func TestHubCentrifugeFanOutAndDeviceTokenAuth(t *testing.T) {
	h, api, phone, key, _ := setupHubParityFixture(t)

	// Verify DeviceToken signing and single-use replay rejection.
	tok, err := realtime.SignDeviceToken(phone.Membership.Token, phone.Membership.SpaceID, phone.Key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.authenticateRealtimeToken(t.Context(), tok); err != nil {
		t.Fatalf("first DeviceToken auth failed: %v", err)
	}
	if _, err := h.authenticateRealtimeToken(t.Context(), tok); err == nil {
		t.Fatal("expected replayed DeviceToken nonce to be rejected")
	}

	// Mount a mock Host over the unified SMUX tunnel emitting one persisted run event
	// and one ephemeral run-progress event on /peer/v1/events.
	streamReady := make(chan struct{})
	tunnel, closeTunnel := mountTunnelOwner(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/peer/v1/events" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		<-streamReady
		_, _ = io.WriteString(w, "id: 7\ndata: {\"type\":\"run\",\"sequence\":7,\"epoch\":\"ep-1\",\"chatId\":\"chat-fan\",\"runId\":\"r-fan\"}\n\n")
		_, _ = io.WriteString(w, "event: run-progress\ndata: {\"type\":\"run-progress\",\"chatId\":\"chat-fan\",\"runId\":\"r-fan\",\"progress\":{\"id\":\"p1\",\"kind\":\"text\",\"rev\":3,\"text\":\"hello centrifuge\"}}\n\n")
		if fl != nil {
			fl.Flush()
		}
		<-r.Context().Done()
	}))
	defer closeTunnel()

	wsURL := "ws" + strings.TrimPrefix(api.URL, "http") + phone.SpacePath() + "/realtime"
	client := cgo.NewJsonClient(wsURL, cgo.Config{
		GetToken: func(_ cgo.ConnectionTokenEvent) (string, error) {
			return realtime.SignDeviceToken(phone.Membership.Token, phone.Membership.SpaceID, phone.Key)
		},
	})
	defer client.Close()
	if err := client.Connect(); err != nil {
		t.Fatal(err)
	}

	chatSub, err := client.NewSubscription(realtime.NodeChatChannel(key.device, "chat-fan"))
	if err != nil {
		t.Fatal(err)
	}
	liveSub, err := client.NewSubscription(realtime.NodeLiveChannel(key.device, "chat-fan"))
	if err != nil {
		t.Fatal(err)
	}
	chatCh := make(chan model.Event, 4)
	liveCh := make(chan model.Event, 4)
	chatSubReady := make(chan struct{}, 1)
	liveSubReady := make(chan struct{}, 1)
	chatSub.OnSubscribed(func(_ cgo.SubscribedEvent) { chatSubReady <- struct{}{} })
	liveSub.OnSubscribed(func(_ cgo.SubscribedEvent) { liveSubReady <- struct{}{} })
	chatSub.OnPublication(func(e cgo.PublicationEvent) {
		var ev model.Event
		if json.Unmarshal(e.Data, &ev) == nil {
			chatCh <- ev
		}
	})
	liveSub.OnPublication(func(e cgo.PublicationEvent) {
		var ev model.Event
		if json.Unmarshal(e.Data, &ev) == nil {
			liveCh <- ev
		}
	})
	_ = chatSub.Subscribe()
	_ = liveSub.Subscribe()

	for i := 0; i < 2; i++ {
		select {
		case <-chatSubReady:
		case <-liveSubReady:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for Centrifuge subscriptions")
		}
	}

	bridgeCtx, bridgeCancel := context.WithCancel(t.Context())
	defer bridgeCancel()
	var ownerUser string
	_ = h.db.QueryRow("SELECT user_id FROM devices WHERE space_id=? AND id=?", key.space, key.device).Scan(&ownerUser)
	go h.bridgeNodeRealtime(bridgeCtx, key, ownerUser, tunnel)
	close(streamReady)

	select {
	case ev := <-chatCh:
		if ev.Type != "run" || ev.RunID != "r-fan" || ev.NodeID != key.device {
			t.Fatalf("unexpected fanned-out chat event: %+v", ev)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for Hub Centrifuge chat event")
	}
	select {
	case ev := <-liveCh:
		if ev.Type != "run-progress" || ev.Progress == nil || ev.Progress.Rev != 3 || ev.Progress.Text != "hello centrifuge" {
			t.Fatalf("unexpected fanned-out live event: %+v", ev)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for Hub Centrifuge live progress event")
	}

	// Simulate tunnel drop and reconnect: Hub must resume from saved (after=7, epoch=ep-1)
	// rather than jumping to after=latest.
	bridgeCancel()
	closeTunnel()

	gotQueryCh := make(chan string, 1)
	tunnel2, closeTunnel2 := mountTunnelOwner(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/peer/v1/events" {
			http.NotFound(w, r)
			return
		}
		select {
		case gotQueryCh <- r.URL.RawQuery:
		default:
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "id: 8\ndata: {\"type\":\"run\",\"sequence\":8,\"epoch\":\"ep-1\",\"chatId\":\"chat-fan\",\"runId\":\"r-fan-2\"}\n\n")
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		<-r.Context().Done()
	}))
	defer closeTunnel2()

	bridgeCtx2, bridgeCancel2 := context.WithCancel(t.Context())
	defer bridgeCancel2()
	go h.bridgeNodeRealtime(bridgeCtx2, key, ownerUser, tunnel2)

	select {
	case q := <-gotQueryCh:
		if !strings.Contains(q, "after=7") || !strings.Contains(q, "epoch=ep-1") {
			t.Fatalf("expected Hub bridge to resume with after=7&epoch=ep-1, got %q", q)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for Hub bridge reconnect request")
	}
	select {
	case ev := <-chatCh:
		if ev.Sequence != 8 || ev.RunID != "r-fan-2" {
			t.Fatalf("unexpected resumed chat event: %+v", ev)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for resumed seq=8 chat event")
	}
}

type signedHubHTTPClient struct {
	st   p.ClientState
	base *http.Client
}

func (c signedHubHTTPClient) Do(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
		req.Body.Close()
		req.Body = io.NopCloser(strings.NewReader(string(body)))
	}
	p.Sign(req, c.st.Membership.Token, c.st.Key, body)
	return c.base.Do(req)
}

func TestHubOfflineConnectRPCHotCacheParity(t *testing.T) {
	h, api, phone, key, _ := setupHubParityFixture(t)

	// Mark node as having hot cache epoch and seed offline hot pages without an active tunnel.
	desc := p.NodeDescriptor{
		NodeID:                key.device,
		Name:                  "Offline Mac",
		ProtocolVersion:       p.Version,
		MinCompatibleProtocol: p.Version,
		Features:              []string{p.FeaturePeer, p.FeatureHotCache},
		CacheEpoch:            "ep-offline-1",
		AccessLevel:           p.AccessWorkspace,
	}
	rawDesc, _ := json.Marshal(desc)
	if _, err := h.db.Exec("UPDATE devices SET node=? WHERE space_id=? AND id=?", string(rawDesc), key.space, key.device); err != nil {
		t.Fatal(err)
	}
	ov := p.NodeOverview{
		Node:       desc,
		Cursor:     42,
		SyncCursor: &model.SyncCursor{Epoch: "ep-offline-1", Sequence: 42},
		Chats:      []model.Chat{{ID: "chat-off", Title: "Offline Cached Chat"}},
	}
	rawOv, _ := json.Marshal(ov)
	chatView := model.ChatView{
		Chat:       model.Chat{ID: "chat-off", Title: "Offline Cached Chat"},
		Cursor:     42,
		SyncCursor: &model.SyncCursor{Epoch: "ep-offline-1", Sequence: 42},
		Entries: []model.TimelineEntry{
			{Kind: "run", RunID: "r1", Sequence: 10},
			{Kind: "run", RunID: "r2", Sequence: 11},
		},
		Runs: []model.Run{
			{ID: "r1", ChatID: "chat-off", Sequence: 10, Status: "completed"},
			{ID: "r2", ChatID: "chat-off", Sequence: 11, Status: "completed"},
		},
	}
	rawChat, _ := json.Marshal(chatView)
	if _, err := h.db.Exec("INSERT INTO node_hot_pages(space_id,device_id,path,epoch,revision,data) VALUES(?,?,?,?,?,?)",
		key.space, key.device, "overview", "ep-offline-1", 1, rawOv); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec("INSERT INTO node_hot_pages(space_id,device_id,path,epoch,revision,data) VALUES(?,?,?,?,?,?)",
		key.space, key.device, "chats/chat-off", "ep-offline-1", 1, rawChat); err != nil {
		t.Fatal(err)
	}

	rpcBase := api.URL + "/api/spaces/" + key.space + "/nodes/" + key.device + "/rpc"
	client := syncrpc.NewClient(signedHubHTTPClient{st: phone, base: api.Client()}, rpcBase)

	gotOv, err := client.GetOverview(t.Context(), &syncrpc.GetOverviewRequest{})
	if err != nil {
		t.Fatalf("offline ConnectRPC GetOverview failed: %v", err)
	}
	if !gotOv.FromCache || gotOv.SyncCursor.Epoch != "ep-offline-1" || gotOv.SyncCursor.Sequence != 42 || len(gotOv.Overview.Chats) != 1 {
		t.Fatalf("unexpected cached overview response: %+v", gotOv)
	}

	gotChat, err := client.GetChatPage(t.Context(), &syncrpc.GetChatPageRequest{ChatID: "chat-off", Limit: 10})
	if err != nil {
		t.Fatalf("offline ConnectRPC GetChatPage failed: %v", err)
	}
	if !gotChat.FromCache || gotChat.WindowMinSequence != 10 || len(gotChat.WindowRunIDs) != 2 {
		t.Fatalf("unexpected cached chat page response: %+v", gotChat)
	}

	if _, err := client.SendMessage(t.Context(), &syncrpc.SendMessageRequest{Input: model.SendInput{CommandID: "cmd-offline"}}); err == nil {
		t.Fatal("expected offline ConnectRPC SendMessage to fail with unavailable")
	}
}

func TestHubClearedCursorBidirectionalSyncAndOfflineOverlay(t *testing.T) {
	h, api, phone, key, _ := setupHubParityFixture(t)

	// Seed offline hot cache overview containing two sessions: s1 (active) and s2 (previously cleared on Host).
	desc := p.NodeDescriptor{
		NodeID:                key.device,
		Name:                  "Offline Mac",
		ProtocolVersion:       p.Version,
		MinCompatibleProtocol: p.Version,
		Features:              []string{p.FeaturePeer, p.FeatureHotCache},
		CacheEpoch:            "ep-clear-1",
		AccessLevel:           p.AccessWorkspace,
	}
	rawDesc, _ := json.Marshal(desc)
	if _, err := h.db.Exec("UPDATE devices SET node=? WHERE space_id=? AND id=?", string(rawDesc), key.space, key.device); err != nil {
		t.Fatal(err)
	}
	ov := p.NodeOverview{
		Node:       desc,
		Cursor:     20,
		SyncCursor: &model.SyncCursor{Epoch: "ep-clear-1", Sequence: 20},
		Conversations: []model.Conversation{
			{ID: "s1", ChatID: "c1", AgentID: "a1", Kind: "topic", UnreadSequence: 10},
			{ID: "s2", ChatID: "c1", AgentID: "a1", Kind: "topic", UnreadSequence: 10, ClearedSequence: 10},
		},
	}
	rawOv, _ := json.Marshal(ov)
	if _, err := h.db.Exec("INSERT INTO node_hot_pages(space_id,device_id,path,epoch,revision,data) VALUES(?,?,?,?,?,?)",
		key.space, key.device, "overview", "ep-clear-1", 1, rawOv); err != nil {
		t.Fatal(err)
	}

	// 1. While Host is offline, Mobile clears s1 and restores s2.
	if err := phone.Do(t.Context(), "POST", phone.SpacePath()+"/cleared", p.ClearSync{
		DeviceID: key.device,
		Items: []p.ClearMark{
			{SessionID: "s1", Sequence: 10},
			{SessionID: "s2", Sequence: 0},
		},
	}, nil); err != nil {
		t.Fatal(err)
	}

	// GET /cleared must expose s1=10 and omit s2 (restore tombstone sequence=0).
	var hubCleared map[string]map[string]int64
	if err := phone.Do(t.Context(), "GET", phone.SpacePath()+"/cleared", nil, &hubCleared); err != nil {
		t.Fatal(err)
	}
	if hubCleared[key.device]["s1"] != 10 {
		t.Fatalf("expected s1=10 in GET /cleared, got %+v", hubCleared)
	}
	if _, hasS2 := hubCleared[key.device]["s2"]; hasS2 {
		t.Fatalf("restore tombstone s2 must not appear in GET /cleared, got %+v", hubCleared)
	}

	// Offline cached GET /overview must overlay s1 cleared=10 and s2 cleared=0.
	var cachedOv p.NodeOverview
	if err := phone.Do(t.Context(), "GET", phone.SpacePath()+"/nodes/"+key.device+"/overview", nil, &cachedOv); err != nil {
		t.Fatal(err)
	}
	byID := map[string]model.Conversation{}
	for _, c := range cachedOv.Conversations {
		byID[c.ID] = c
	}
	if byID["s1"].ClearedSequence != 10 || byID["s2"].ClearedSequence != 0 {
		t.Fatalf("unexpected offline cached overview overlay: s1=%+v s2=%+v", byID["s1"], byID["s2"])
	}

	// 2. Host connects: Hub replays BOTH pending clear (s1=10) and pending restore (s2=0), followed by cleared_sync_done.
	var user string
	if err := h.db.QueryRow("SELECT user_id FROM devices WHERE space_id=? AND id=?", key.space, key.device).Scan(&user); err != nil {
		t.Fatal(err)
	}
	hostPrincipal := principal{space: key.space, device: key.device, user: user, role: p.Workstation}
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	l := &link{ctrl: tunnelmux.NewControlConn(c1)}
	hostCtrl := tunnelmux.NewControlConn(c2)

	doneSync := make(chan struct{})
	go func() {
		defer close(doneSync)
		h.syncClearedCursorsToHost(t.Context(), hostPrincipal, l)
	}()

	var replayed []p.ClearMark
	var watermark int64
	for {
		var f p.Frame
		if err := hostCtrl.ReadFrame(&f); err != nil {
			t.Fatal(err)
		}
		if f.Type == "mark_cleared" {
			replayed = append(replayed, f.ClearMarks...)
			continue
		}
		if f.Type == "cleared_sync_done" {
			watermark = f.Version
			break
		}
		t.Fatalf("unexpected sync frame: %+v", f)
	}
	<-doneSync
	replayedMap := map[string]int64{}
	for _, m := range replayed {
		replayedMap[m.SessionID] = m.Sequence
	}
	if len(replayedMap) != 2 || replayedMap["s1"] != 10 || replayedMap["s2"] != 0 {
		t.Fatalf("expected s1=10 and s2=0 replayed to Host, got %+v", replayedMap)
	}

	// 3. Concurrently while Host prepares its Full snapshot, Mobile clears s3 -> gets pending > watermark.
	if err := phone.Do(t.Context(), "POST", phone.SpacePath()+"/cleared", p.ClearSync{
		DeviceID: key.device,
		Items:    []p.ClearMark{{SessionID: "s3", Sequence: 22}},
	}, nil); err != nil {
		t.Fatal(err)
	}

	// Host sends Full snapshot (s1=10, s4=8 cleared locally on Desktop while offline; s2 restored; s3 not yet processed).
	if err := h.applyHostClearedState(t.Context(), hostPrincipal, p.Frame{
		Type: "cleared_state",
		Full: true,
		Base: watermark,
		ClearMarks: []p.ClearMark{
			{SessionID: "s1", Sequence: 10},
			{SessionID: "s4", Sequence: 8},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Verify: s1=10 (pending=0), s4=8 (pending=0), s2 deleted, s3=22 (still pending > watermark!).
	hubCleared = nil
	if err := phone.Do(t.Context(), "GET", phone.SpacePath()+"/cleared", nil, &hubCleared); err != nil {
		t.Fatal(err)
	}
	if hubCleared[key.device]["s1"] != 10 || hubCleared[key.device]["s4"] != 8 || hubCleared[key.device]["s3"] != 22 {
		t.Fatalf("unexpected hub cleared after Host full sync: %+v", hubCleared)
	}
	if _, hasS2 := hubCleared[key.device]["s2"]; hasS2 {
		t.Fatalf("expected s2 deleted after Host full sync, got %+v", hubCleared)
	}

	// Reconnecting again must NOT replay s1 or s4 (already confirmed pending=0), only s3!
	doneSync2 := make(chan struct{})
	go func() {
		defer close(doneSync2)
		h.syncClearedCursorsToHost(t.Context(), hostPrincipal, l)
	}()
	var replayed2 []p.ClearMark
	for {
		var f p.Frame
		if err := hostCtrl.ReadFrame(&f); err != nil {
			t.Fatal(err)
		}
		if f.Type == "mark_cleared" {
			replayed2 = append(replayed2, f.ClearMarks...)
			continue
		}
		if f.Type == "cleared_sync_done" {
			break
		}
	}
	<-doneSync2
	if len(replayed2) != 1 || replayed2[0].SessionID != "s3" || replayed2[0].Sequence != 22 {
		t.Fatalf("expected only pending s3=22 replayed on second connect, got %+v", replayed2)
	}

	// 4. Desktop restores s1 locally (incremental cleared_state with Sequence=0) -> Hub deletes s1, no zombie re-clear!
	if err := h.applyHostClearedState(t.Context(), hostPrincipal, p.Frame{
		Type:       "cleared_state",
		ClearMarks: []p.ClearMark{{SessionID: "s1", Sequence: 0}},
	}); err != nil {
		t.Fatal(err)
	}
	hubCleared = nil
	if err := phone.Do(t.Context(), "GET", phone.SpacePath()+"/cleared", nil, &hubCleared); err != nil {
		t.Fatal(err)
	}
	if _, still := hubCleared[key.device]["s1"]; still {
		t.Fatalf("expected Desktop restore to remove s1 from Hub cleared_cursors, got %+v", hubCleared)
	}
	_ = api
}
