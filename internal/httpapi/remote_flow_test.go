package httpapi_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"lever/internal/hub"
	"lever/internal/model"
	"lever/internal/remote"
	p "lever/internal/remoteproto"
)

func TestRemoteTaskAndArchive(t *testing.T) {
	h, err := hub.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err = h.Setup("owner", "a test-only password"); err != nil {
		t.Fatal(err)
	}
	var dropAcceptance atomic.Bool
	handler := h.Handler(fstest.MapFS{"hub.html": {Data: []byte("Lever Hub")}})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.Contains(r.URL.Path, "/inbox/") && dropAcceptance.Load() {
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "read error", 500)
				return
			}
			r.Body.Close()
			r.Body = io.NopCloser(bytes.NewReader(raw))
			var rec p.Receipt
			_ = json.Unmarshal(raw, &rec)
			if rec.Status == "accepted" && dropAcceptance.CompareAndSwap(true, false) {
				http.Error(w, "simulated disconnect before receipt commit", 503)
				return
			}
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	request := func(method, path string, input any, status int, out any) {
		t.Helper()
		b, _ := json.Marshal(input)
		r, _ := http.NewRequest(method, server.URL+path, bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != status {
			t.Fatalf("%s %s: %d: %s", method, path, resp.StatusCode, raw)
		}
		if out != nil {
			if err = json.Unmarshal(raw, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	request("POST", "/api/login", map[string]string{"name": "owner", "password": "a test-only password"}, 200, nil)
	var account struct{ Spaces []p.Space }
	request("GET", "/api/me", nil, 200, &account)
	space := account.Spaces[0].ID
	root := "/api/spaces/" + space
	ticket := func(role p.Role) string {
		var v struct{ Code string }
		request("POST", root+"/tickets", map[string]p.Role{"role": role}, 200, &v)
		return v.Code
	}
	f := newFixture(t)
	defer func() { f.s.Remote.Close() }()
	agent := f.agent("codex")
	private := f.chat(agent)
	var scope model.SharedScope
	f.request("POST", "/remote", remote.Management{Action: "pair", Pair: remote.PairConfig{Hub: server.URL, Code: ticket(p.Workstation), Role: p.Workstation, Name: "Workstation A"}}, 200, &scope)
	ctx := t.Context()
	manage := func(in remote.Management) {
		t.Helper()
		if _, err := f.s.Remote.Manage(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	// Configure explicit per-agent exposure and peer_v1 access.
	requireApproval := false
	manage(remote.Management{Action: "access", Scope: scope, AccessLevel: p.AccessChat, RequireApproval: &requireApproval})
	manage(remote.Management{Action: "expose_all", Scope: scope, Enabled: false})
	manage(remote.Management{Action: "expose", Scope: scope, AgentID: agent.ID})
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	pi := p.PairInput{Code: ticket(p.Executor), Role: p.Executor, Identity: p.Identity{ID: p.NewID(), PublicKey: pub}, Name: "Headless C", Platform: "test"}
	c, err := p.Pair(ctx, server.URL, pi, priv)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.Pair(ctx, server.URL, pi, priv); err == nil {
		t.Fatal("pairing ticket reused")
	}
	if err = c.Do(ctx, "GET", root+"/devices", nil, nil); err == nil {
		t.Fatal("executor read directory")
	}
	request("GET", "/api/spaces/"+p.NewID()+"/tasks", nil, 403, nil)
	nodeBase := root + "/nodes/" + f.a.Store.DeviceID
	overviewPath := nodeBase + "/overview"
	wait := func(check func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if check() {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatal("timed out waiting for shared state")
	}
	wait(func() bool {
		resp, err := client.Get(server.URL + overviewPath)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return false
		}
		var ov p.NodeOverview
		return json.NewDecoder(resp.Body).Decode(&ov) == nil && len(ov.Agents) == 1 && ov.Agents[0].ID == agent.ID
	})
	overviewBytes := func() string { var v json.RawMessage; request("GET", overviewPath, nil, 200, &v); return string(v) }
	if raw := overviewBytes(); strings.Contains(raw, "profile-v1") || strings.Contains(raw, f.root) {
		t.Fatal("sensitive host data leaked in peer overview", raw)
	}
	_ = private
	var task p.Task
	request("POST", root+"/tasks", map[string]any{"id": p.NewID(), "title": "Shared task", "body": "fixture text"}, 200, &task)
	dID := p.NewID()
	dispatch := map[string]any{"commandId": dID, "version": task.Version, "agentId": agent.ID, "deviceId": f.a.Store.DeviceID}
	target := root + "/tasks/" + task.ID
	// Independent controllers race the same task version. Only the winner
	// can advance the task, and it can safely resend the exact dispatch.
	type attempt struct {
		id     string
		status int
		err    error
	}
	// Drop the first acceptance receipt to test automatic lost-receipt recovery across Host restart.
	dropAcceptance.Store(true)
	completed := make(chan attempt, 2)
	for _, id := range []string{dID, p.NewID()} {
		go func() {
			input := map[string]any{"commandId": id, "version": task.Version, "agentId": agent.ID, "deviceId": f.a.Store.DeviceID}
			body, _ := json.Marshal(input)
			resp, err := client.Post(server.URL+target+"/dispatch", "application/json", bytes.NewReader(body))
			if err != nil {
				completed <- attempt{id: id, err: err}
				return
			}
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			completed <- attempt{id: id, status: resp.StatusCode}
		}()
	}
	wins := 0
	for range 2 {
		v := <-completed
		if v.err != nil {
			t.Fatal(v.err)
		}
		switch v.status {
		case 200:
			wins++
			dID = v.id
		case 409:
		default:
			t.Fatal(v)
		}
	}
	if wins != 1 {
		t.Fatalf("concurrent dispatches accepted: %d", wins)
	}
	dispatch["commandId"] = dID
	request("POST", target+"/dispatch", dispatch, 200, nil)
	dispatch["text"] = "changed"
	request("POST", target+"/dispatch", dispatch, 409, nil)
	// Wait until the Host tries to deliver its acceptance receipt and hits the simulated 503 drop.
	wait(func() bool { return !dropAcceptance.Load() })
	f.s.Remote.Close()
	f.s.Remote = remote.Start(f.a, f.s.Works)
	type detail struct {
		Task    p.Task
		History []p.Dispatch
	}
	var state detail
	wait(func() bool { request("GET", target, nil, 200, &state); return state.Task.Status == "review" })
	d := state.History[0]
	if len(state.History) != 1 || d.RunID == "" {
		t.Fatal(state)
	}
	var n int
	if err = f.a.Store.DB.QueryRow("SELECT count(*) FROM runs WHERE chat_id=?", d.ChatID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("run count %d: %v", n, err)
	}
	request("POST", target+"/accept", map[string]any{"version": state.Task.Version, "runId": p.NewID()}, 409, nil)
	request("POST", target+"/accept", map[string]any{"version": state.Task.Version, "runId": d.RunID}, 200, nil)
	t.Run("personal phone sends and answers over peer_v1 with idempotent retries", func(t *testing.T) {
		phonePub, phoneKey, _ := ed25519.GenerateKey(rand.Reader)
		phone, err := p.Pair(ctx, server.URL, p.PairInput{Code: ticket(p.Controller), Role: p.Controller, Name: "Phone", Platform: "ios", Identity: p.Identity{ID: p.NewID(), PublicKey: phonePub}}, phoneKey)
		if err != nil {
			t.Fatal(err)
		}
		manage(remote.Management{Action: "trust", Scope: scope, ControllerID: phone.Membership.DeviceID})
		cmdID := p.NewID()
		sendBody := model.SendInput{CommandID: cmdID, AgentID: agent.ID, Operation: "main", Text: "[approval] from phone"}
		var sent p.Receipt
		if err := phone.Do(ctx, "POST", nodeBase+"/messages", sendBody, &sent); err != nil {
			t.Fatal(err)
		}
		// Duplicate send with same commandId must be idempotent and return the exact same RunID.
		var dup p.Receipt
		if err := phone.Do(ctx, "POST", nodeBase+"/messages", sendBody, &dup); err != nil {
			t.Fatal(err)
		}
		if dup.RunID != sent.RunID {
			t.Fatalf("duplicate run: %+v vs %+v", dup, sent)
		}
		// Command lookup endpoint confirms receipt for Durable Outbox recovery.
		var lookedUp p.Receipt
		if err := phone.Do(ctx, "GET", nodeBase+"/commands/"+cmdID, nil, &lookedUp); err != nil || lookedUp.RunID != sent.RunID {
			t.Fatalf("command lookup mismatch: %+v err=%v", lookedUp, err)
		}
		waitRequest := func(run p.Receipt, status string) model.Request {
			t.Helper()
			var found model.Request
			wait(func() bool {
				var cv model.ChatView
				if err := phone.Do(ctx, "GET", nodeBase+"/chats/"+run.ChatID+"?limit=20&steps=lazy", nil, &cv); err != nil {
					return false
				}
				for _, r := range cv.Requests {
					if r.RunID == run.RunID && r.Status == status {
						found = r
						return true
					}
				}
				return false
			})
			return found
		}
		approval := waitRequest(sent, "pending")
		type peerAnswer struct {
			CommandID string `json:"commandId"`
			model.Answer
		}
		ans := peerAnswer{CommandID: p.NewID(), Answer: model.Answer{Allow: true}}
		for _, o := range approval.Options {
			if o.Allow {
				ans.OptionID = o.ID
				break
			}
		}
		if err := phone.Do(ctx, "POST", nodeBase+"/requests/"+approval.ID+"/answer", ans, nil); err != nil {
			t.Fatal(err)
		}
		// Idempotent replay with same commandId succeeds; conflicting new answer fails.
		if err := phone.Do(ctx, "POST", nodeBase+"/requests/"+approval.ID+"/answer", ans, nil); err != nil {
			t.Fatal(err)
		}
		if err := phone.Do(ctx, "POST", nodeBase+"/requests/"+approval.ID+"/answer", peerAnswer{CommandID: p.NewID(), Answer: model.Answer{Allow: false}}, nil); err == nil {
			t.Fatal("stale answer after approval should be rejected")
		}
		if r := waitRequest(sent, "answered"); r.Answer == nil || !r.Answer.Allow {
			t.Fatal("phone answer did not stick", r)
		}
		if err := f.a.Store.DB.QueryRow("SELECT count(*) FROM runs WHERE chat_id=?", sent.ChatID).Scan(&n); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		// Desktop answer wins over late phone answer.
		sendBody2 := model.SendInput{CommandID: p.NewID(), ChatID: sent.ChatID, Operation: "main", Text: "[approval] second"}
		var second p.Receipt
		if err := phone.Do(ctx, "POST", nodeBase+"/messages", sendBody2, &second); err != nil {
			t.Fatal(err)
		}
		card := waitRequest(second, "pending")
		if err := f.a.Answer(ctx, card.ID, model.Answer{Allow: false}); err != nil {
			t.Fatal(err)
		}
		if err := phone.Do(ctx, "POST", nodeBase+"/requests/"+card.ID+"/answer", peerAnswer{CommandID: p.NewID(), Answer: ans.Answer}, nil); err == nil {
			t.Fatal("late phone answer after desktop answer should be rejected")
		}
		if r := waitRequest(second, "answered"); r.Answer == nil || r.Answer.Allow {
			t.Fatal("old phone notification replaced the desktop answer", r)
		}
		manage(remote.Management{Action: "untrust", Scope: scope, ControllerID: phone.Membership.DeviceID})
	})
	t.Run("bidirectional cleared state syncs between Hub and Desktop Host over tunnel", func(t *testing.T) {
		var mainSessionID string
		var unreadSeq int64
		wait(func() bool {
			var ov p.NodeOverview
			request("GET", overviewPath, nil, 200, &ov)
			for _, conv := range ov.Conversations {
				if conv.ChatID == d.ChatID && conv.UnreadSequence > 0 {
					mainSessionID = conv.ID
					unreadSeq = conv.UnreadSequence
					return true
				}
			}
			return false
		})
		// 1. Controller clears via Hub /cleared -> propagates over tunnel to Desktop Host DB.
		request("POST", root+"/cleared", p.ClearSync{
			DeviceID: f.a.Store.DeviceID,
			Items:    []p.ClearMark{{SessionID: mainSessionID, Sequence: unreadSeq}},
		}, 200, nil)
		wait(func() bool {
			var clearedSeq int64
			err := f.a.Store.DB.QueryRow("SELECT coalesce(json_extract(activity,'$.clearedSequence'),0) FROM sessions WHERE id=?", mainSessionID).Scan(&clearedSeq)
			return err == nil && clearedSeq >= unreadSeq
		})

		// 2. Desktop restores locally via /api/sessions/cleared -> propagates back to Hub and removes from GET /cleared.
		f.request("POST", "/sessions/cleared", map[string]any{
			"items": []model.ClearMark{{SessionID: mainSessionID, Sequence: 0}},
		}, 200, nil)
		wait(func() bool {
			var hubCleared map[string]map[string]int64
			request("GET", root+"/cleared", nil, 200, &hubCleared)
			_, still := hubCleared[f.a.Store.DeviceID][mainSessionID]
			return !still
		})

		// 3. Desktop clears locally via /api/sessions/cleared -> propagates back to Hub GET /cleared.
		f.request("POST", "/sessions/cleared", map[string]any{
			"items": []model.ClearMark{{SessionID: mainSessionID, Sequence: unreadSeq}},
		}, 200, nil)
		wait(func() bool {
			var hubCleared map[string]map[string]int64
			request("GET", root+"/cleared", nil, 200, &hubCleared)
			return hubCleared[f.a.Store.DeviceID][mainSessionID] >= unreadSeq
		})
	})
	t.Run("expose_all includes newly created agents automatically", func(t *testing.T) {
		manage(remote.Management{Action: "expose_all", Scope: scope, Enabled: true})
		fresh := f.agent("codex")
		wait(func() bool {
			var ov p.NodeOverview
			request("GET", overviewPath, nil, 200, &ov)
			for _, a := range ov.Agents {
				if a.ID == fresh.ID {
					return true
				}
			}
			return false
		})
		manage(remote.Management{Action: "expose_all", Scope: scope, Enabled: false})
		wait(func() bool {
			var ov p.NodeOverview
			request("GET", overviewPath, nil, 200, &ov)
			hasOrig, hasFresh := false, false
			for _, a := range ov.Agents {
				if a.ID == agent.ID {
					hasOrig = true
				}
				if a.ID == fresh.ID {
					hasFresh = true
				}
			}
			return hasOrig && !hasFresh
		})
	})
	manage(remote.Management{Scope: scope, Action: "hide", AgentID: agent.ID})
	wait(func() bool {
		var ov p.NodeOverview
		request("GET", overviewPath, nil, 200, &ov)
		return len(ov.Agents) == 0
	})
	request("DELETE", root+"/devices/"+c.Membership.DeviceID, nil, 200, nil)
	if err = c.Do(ctx, "GET", "/api/me", nil, nil); err == nil {
		t.Fatal("revoked token accepted")
	}
}
