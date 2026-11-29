package remote

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"lever/internal/app"
	"lever/internal/model"
	p "lever/internal/remoteproto"
	"lever/internal/store"
	"lever/internal/workspace"
)

func setupPeerTestHost(t *testing.T, level p.AccessLevel) (*Host, peerActor, string) {
	t.Helper()
	a, err := app.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })

	rootDir, err := workspace.Canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	scope := model.SharedScope{HubID: "hub-1", SpaceID: "space-1"}
	cred := p.Membership{
		Hub:       p.Identity{ID: scope.HubID},
		SpaceID:   scope.SpaceID,
		SpaceKind: "personal",
		UserID:    "user-1",
		DeviceID:  a.Store.DeviceID,
		Role:      p.Workstation,
	}
	err = a.Store.Write(t.Context(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO remote_memberships(hub,space,origin,credential,expose_all,lan,policy,epoch) VALUES(?,?,?, ?,0,1,1,1)`,
			scope.HubID, scope.SpaceID, "", store.JSON(cred)); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO remote_access(hub,space,level,read_only,confirm) VALUES(?,?,?,0,0)`,
			scope.HubID, scope.SpaceID, level); err != nil {
			return err
		}
		prov := model.Provider{ID: "codex", PluginID: "lever.codex", ContributionID: "codex", Type: "codex", Name: "Codex", Enabled: true}
		if _, err := tx.Exec("INSERT OR REPLACE INTO providers(id,data) VALUES(?,?)", prov.ID, store.JSON(prov)); err != nil {
			return err
		}
		cat := model.Catalog{
			Provider:          "codex",
			Models:            []model.ModelInfo{{ID: "gpt-5.4", Name: "GPT-5.4", Default: true}},
			DefaultPermission: "ask",
			Permissions:       []model.PermissionInfo{{ID: "ask", Name: "Ask"}},
			Capabilities:      model.ProviderCapabilities{Steering: true, MCP: true, Images: true, Files: true},
		}
		if _, err := tx.Exec(`INSERT OR REPLACE INTO provider_catalogs(provider_id,config_dir,cwd,data) VALUES(?,?,?,?)`,
			"codex", "", rootDir, store.JSON(cat)); err != nil {
			return err
		}
		for _, spec := range []struct {
			id      string
			name    string
			exposed bool
		}{
			{"agent-a", "Alpha", true},
			{"agent-b", "Beta", true},
			{"agent-hidden", "Hidden", false},
		} {
			agent := model.Agent{
				ID:   spec.id,
				Name: spec.name,
				Profile: model.Profile{
					Provider:   "codex",
					Model:      "gpt-5.4",
					Permission: model.AgentPermissionAsk,
					Scope: model.Scope{
						PrimaryRootID: "root-1",
						Roots:         []model.Root{{ID: "root-1", Path: rootDir}},
					},
				},
			}
			if _, err := tx.Exec("INSERT INTO agents(id,data) VALUES(?,?)", agent.ID, store.JSON(agent)); err != nil {
				return err
			}
			if spec.exposed {
				if _, err := tx.Exec("INSERT INTO hub_exposed_agents(hub,space,agent_id) VALUES(?,?,?)", scope.HubID, scope.SpaceID, agent.ID); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return &Host{App: a}, peerActor{scope: scope, user: "user-1", device: "ctrl-1"}, rootDir
}

func callPeer(t *testing.T, h *Host, actor peerActor, method, path string, body any, wantStatus int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h.servePeer(w, req, actor)
	if w.Code != wantStatus {
		t.Fatalf("%s %s: status %d (want %d): %s", method, path, w.Code, wantStatus, w.Body.String())
	}
	return w.Body.Bytes()
}

func TestPeerQueueAfterAndComparisons(t *testing.T) {
	h, actor, rootDir := setupPeerTestHost(t, p.AccessWorkspace)
	a := h.App

	// Seed a paused chat with an active upstream run and a queued run waiting on it,
	// plus a pending question request with a timeout.
	err := a.Store.Write(t.Context(), func(tx *sql.Tx) error {
		scope := model.Scope{PrimaryRootID: "root-1", Roots: []model.Root{{ID: "root-1", Path: rootDir}}}
		sel := model.Selection{Provider: "codex", Model: "gpt-5.4", Permission: "ask"}
		chatA := model.Chat{ID: "chat-a", AgentID: "agent-a", Title: "Alpha Chat", Source: "user"}
		sessA := model.Session{ID: "sess-a", ChatID: "chat-a", AgentID: "agent-a", Kind: "main", Scope: scope, Selection: sel, QueuePaused: true}
		runActive := model.Run{
			ID: "run-active", SessionID: "sess-a", ChatID: "chat-a", AgentID: "agent-a",
			Sequence: 1, Input: "Build feature", Selection: sel, Status: "running", CanSteer: true,
			Items: []model.Item{{ID: "steer-1", Kind: "user", Status: "completed", Message: &model.Message{ID: "steer-1", Input: "Keep it concise"}}},
		}
		chatB := model.Chat{ID: "chat-b", AgentID: "agent-b", Title: "Beta Chat", Source: "user"}
		sessB := model.Session{ID: "sess-b", ChatID: "chat-b", AgentID: "agent-b", Kind: "topic", Title: "Beta Topic", Scope: scope, Selection: sel, QueuePaused: true}
		runQueued := model.Run{
			ID: "run-queued", SessionID: "sess-b", ChatID: "chat-b", AgentID: "agent-b",
			Sequence: 2, Input: "Review after alpha", Selection: sel, Status: "queued", Operation: "reply", Delivery: "queue",
			AfterRunIDs: []string{"run-active"},
		}
		reqQ := model.Request{
			ID: "req-1", RunID: "run-active", ChatID: "chat-a", SessionID: "sess-a",
			Kind: "question", Title: "Confirm", Status: "pending",
			ExpiresAt: time.Now().Add(2 * time.Minute).UTC().Format(time.RFC3339),
			Questions: []model.Question{{ID: "q1", Text: "Proceed?"}},
		}
		for _, c := range []model.Chat{chatA, chatB} {
			if _, err := tx.Exec("INSERT INTO chats(id,agent_id,data) VALUES(?,?,?)", c.ID, c.AgentID, store.JSON(c)); err != nil {
				return err
			}
		}
		for _, s := range []model.Session{sessA, sessB} {
			act := model.Conversation{ID: s.ID, ChatID: s.ChatID, AgentID: s.AgentID, Kind: s.Kind, Title: s.Title}
			if _, err := tx.Exec("INSERT INTO sessions(id,chat_id,kind,data,activity) VALUES(?,?,?,?,?)", s.ID, s.ChatID, s.Kind, store.JSON(s), store.JSON(act)); err != nil {
				return err
			}
		}
		for _, r := range []model.Run{runActive, runQueued} {
			if _, err := tx.Exec("INSERT INTO runs(id,session_id,chat_id,agent_id,command_id,input_hash,status,data) VALUES(?,?,?,?,?,?,?,?)",
				r.ID, r.SessionID, r.ChatID, r.AgentID, "cmd-"+r.ID, "h-"+r.ID, r.Status, store.JSON(r)); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("INSERT INTO run_dependencies(run_id,after_run_id) VALUES('run-queued','run-active')"); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO requests(id,run_id,chat_id,status,data) VALUES(?,?,?,?,?)", reqQ.ID, reqQ.RunID, reqQ.ChatID, reqQ.Status, store.JSON(reqQ))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Overview ?progress=1 returns full runs with waitingOn and scopePaths.
	var ov p.NodeOverview
	raw := callPeer(t, h, actor, http.MethodGet, "/peer/v1/overview?progress=1", nil, http.StatusOK)
	if err := json.Unmarshal(raw, &ov); err != nil {
		t.Fatal(err)
	}
	if len(ov.Runs) != 2 {
		t.Fatalf("expected 2 overview runs, got %d", len(ov.Runs))
	}
	var foundQueued *model.Run
	for i := range ov.Runs {
		if ov.Runs[i].ID == "run-queued" {
			foundQueued = &ov.Runs[i]
		}
	}
	if foundQueued == nil || len(foundQueued.WaitingOn) != 1 || foundQueued.WaitingOn[0].RunID != "run-active" {
		t.Fatalf("expected waitingOn on overview queued run, got %+v", foundQueued)
	}
	if len(foundQueued.ScopePaths) != 1 || foundQueued.ScopePaths[0] != rootDir {
		t.Fatalf("expected scopePaths on overview run, got %+v", foundQueued.ScopePaths)
	}

	// 2. Chat endpoint returns queuedRuns with waitingOn and preserves steered user item message.
	var chatResp struct {
		model.ChatView
		QueuedRuns []model.Run `json:"queuedRuns"`
	}
	raw = callPeer(t, h, actor, http.MethodGet, "/peer/v1/chats/chat-a?steps=lazy", nil, http.StatusOK)
	if err := json.Unmarshal(raw, &chatResp); err != nil {
		t.Fatal(err)
	}
	if len(chatResp.Runs) != 1 || len(chatResp.Runs[0].Items) != 1 || chatResp.Runs[0].Items[0].Message == nil || chatResp.Runs[0].Items[0].Message.Input != "Keep it concise" {
		t.Fatalf("expected steered user item message preserved, got %+v", chatResp.Runs)
	}

	// 3. Session runs endpoint returns session metadata (queuePaused) + queuedRuns with waitingOn.
	var sessResp struct {
		model.SessionRuns
		Session    *model.Session `json:"session"`
		QueuedRuns []model.Run    `json:"queuedRuns"`
	}
	raw = callPeer(t, h, actor, http.MethodGet, "/peer/v1/sessions/sess-b/runs?steps=lazy", nil, http.StatusOK)
	if err := json.Unmarshal(raw, &sessResp); err != nil {
		t.Fatal(err)
	}
	if sessResp.Session == nil || !sessResp.Session.QueuePaused {
		t.Fatalf("expected session with queuePaused=true, got %+v", sessResp.Session)
	}
	if len(sessResp.QueuedRuns) != 1 || len(sessResp.QueuedRuns[0].WaitingOn) != 1 {
		t.Fatalf("expected 1 queued run with waitingOn, got %+v", sessResp.QueuedRuns)
	}

	// 4. Send message with afterRunIds via peer/v1/messages.
	var afterReceipt p.Receipt
	raw = callPeer(t, h, actor, http.MethodPost, "/peer/v1/messages", map[string]any{
		"commandId":   uuid.NewString(),
		"chatId":      "chat-b",
		"sessionId":   "sess-b",
		"operation":   "reply",
		"delivery":    "queue",
		"text":        "Follow up after active",
		"afterRunIds": []string{"run-active"},
	}, http.StatusOK)
	if err := json.Unmarshal(raw, &afterReceipt); err != nil {
		t.Fatal(err)
	}
	if afterReceipt.RunID == "" {
		t.Fatalf("expected runId in receipt, got %+v", afterReceipt)
	}

	// 5. Edit queued run via peer/v1/messages with editRunId.
	callPeer(t, h, actor, http.MethodPost, "/peer/v1/messages", map[string]any{
		"commandId":   uuid.NewString(),
		"chatId":      "chat-b",
		"sessionId":   "sess-b",
		"operation":   "reply",
		"delivery":    "queue",
		"editRunId":   afterReceipt.RunID,
		"text":        "Edited follow up",
		"afterRunIds": []string{"run-active"},
	}, http.StatusOK)

	// 6. Remove queued run via peer/v1/runs/{id}/queue.
	callPeer(t, h, actor, http.MethodPost, "/peer/v1/runs/run-queued/queue", map[string]any{
		"commandId": uuid.NewString(),
		"action":    "remove",
	}, http.StatusOK)
	var removed model.Run
	removed, err = store.Get[model.Run](t.Context(), a.Store.DB, "SELECT data FROM runs WHERE id='run-queued'")
	if err != nil || removed.Status != "cancelled" {
		t.Fatalf("expected run-queued to be cancelled, got %+v err=%v", removed, err)
	}

	// 7. Cancel question timeout via peer/v1/requests/{id}/cancel-timeout and advance peer revision.
	var revBefore int64
	if err := a.Store.DB.QueryRow("SELECT revision FROM peer_clock WHERE singleton=1").Scan(&revBefore); err != nil {
		t.Fatal(err)
	}
	callPeer(t, h, actor, http.MethodPost, "/peer/v1/requests/req-1/cancel-timeout", map[string]any{
		"commandId": uuid.NewString(),
	}, http.StatusOK)
	reqAfter, err := store.Get[model.Request](t.Context(), a.Store.DB, "SELECT data FROM requests WHERE id='req-1'")
	if err != nil || reqAfter.ExpiresAt != "" {
		t.Fatalf("expected expiresAt cleared, got %+v err=%v", reqAfter, err)
	}
	var revAfter int64
	if err := a.Store.DB.QueryRow("SELECT revision FROM peer_clock WHERE singleton=1").Scan(&revAfter); err != nil {
		t.Fatal(err)
	}
	if revAfter <= revBefore {
		t.Fatalf("expected peer_clock revision to advance after cancel-timeout: before=%d after=%d", revBefore, revAfter)
	}

	// 8. Comparison rejects unexposed agent.
	callPeer(t, h, actor, http.MethodPost, "/peer/v1/comparisons", map[string]any{
		"commandId": uuid.NewString(),
		"chatId":    "chat-a",
		"agentIds":  []string{"agent-a", "agent-hidden"},
		"text":      "Should fail",
	}, http.StatusNotFound)

	// 9. Create & fetch comparison across exposed agents.
	var comp model.Comparison
	raw = callPeer(t, h, actor, http.MethodPost, "/peer/v1/comparisons", map[string]any{
		"commandId":   uuid.NewString(),
		"chatId":      "chat-a",
		"agentIds":    []string{"agent-a", "agent-b"},
		"sharedScope": true,
		"text":        "Compare both agents",
	}, http.StatusOK)
	if err := json.Unmarshal(raw, &comp); err != nil {
		t.Fatal(err)
	}
	if comp.ID == "" || len(comp.SessionIDs) != 2 {
		t.Fatalf("unexpected comparison: %+v", comp)
	}

	var compRes p.PeerComparison
	raw = callPeer(t, h, actor, http.MethodGet, "/peer/v1/comparisons/"+comp.ID+"?steps=lazy", nil, http.StatusOK)
	if err := json.Unmarshal(raw, &compRes); err != nil {
		t.Fatal(err)
	}
	if len(compRes.Results) != 2 {
		t.Fatalf("expected 2 comparison results, got %d", len(compRes.Results))
	}

	// 10. Chat page includes the comparison entry.
	raw = callPeer(t, h, actor, http.MethodGet, "/peer/v1/chats/chat-a?steps=lazy", nil, http.StatusOK)
	chatResp = struct {
		model.ChatView
		QueuedRuns []model.Run `json:"queuedRuns"`
	}{}
	if err := json.Unmarshal(raw, &chatResp); err != nil {
		t.Fatal(err)
	}
	if len(chatResp.Comparisons) != 1 || chatResp.Comparisons[0].ID != comp.ID {
		t.Fatalf("expected comparison in chat page, got %+v", chatResp.Comparisons)
	}
}
