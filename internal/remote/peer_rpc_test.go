package remote

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"

	"lever/internal/model"
	p "lever/internal/remoteproto"
	"lever/internal/store"
	"lever/internal/syncrpc"
)

func TestPeerSyncRPCGetOverviewAndChatPageOverPeerMux(t *testing.T) {
	h, actor, _ := setupPeerTestHost(t, p.AccessWorkspace)
	a := h.App
	if err := a.Store.Write(t.Context(), func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO agents(id,data) VALUES('agent-rpc',?)", store.JSON(model.Agent{ID: "agent-rpc", Name: "RPC Agent"})); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO hub_exposed_agents(hub,space,agent_id) VALUES(?,?,?)", actor.scope.HubID, actor.scope.SpaceID, "agent-rpc"); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO chats(id,agent_id,data) VALUES('chat-rpc','agent-rpc',?)", store.JSON(model.Chat{ID: "chat-rpc", AgentID: "agent-rpc", Title: "RPC Chat"})); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO sessions(id,chat_id,kind,data) VALUES('sess-rpc','chat-rpc','main',?)", store.JSON(model.Session{ID: "sess-rpc", ChatID: "chat-rpc", AgentID: "agent-rpc", Kind: "main"})); err != nil {
			return err
		}
		run := model.Run{ID: "run-rpc-1", ChatID: "chat-rpc", SessionID: "sess-rpc", AgentID: "agent-rpc", Status: "completed", Input: "hello rpc"}
		return store.InsertRun(tx, &run, "cmd-rpc-1", "hash-rpc-1")
	}); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.servePeer(w, r, actor)
	}))
	defer srv.Close()

	client := syncrpc.NewClient(srv.Client(), srv.URL+"/peer/v1/rpc")

	ov, err := client.GetOverview(t.Context(), &syncrpc.GetOverviewRequest{IncludeProgress: true})
	if err != nil {
		t.Fatal(err)
	}
	if ov.SyncCursor.Epoch != a.Store.Epoch() || ov.SyncCursor.Sequence <= 0 {
		t.Fatalf("expected valid atomic SyncCursor on GetOverview, got %+v", ov.SyncCursor)
	}

	page, err := client.GetChatPage(t.Context(), &syncrpc.GetChatPageRequest{ChatID: "chat-rpc", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if page.SyncCursor.Epoch != a.Store.Epoch() || len(page.View.Runs) != 1 || page.WindowMinSequence <= 0 || len(page.WindowRunIDs) != 1 {
		t.Fatalf("unexpected GetChatPage result: %+v", page)
	}

	found, err := client.LookupCommand(t.Context(), &syncrpc.LookupCommandRequest{CommandID: "cmd-rpc-1"})
	if err != nil || !found.Found || found.Receipt == nil || found.Receipt.RunID != "run-rpc-1" {
		t.Fatalf("expected LookupCommand to find runs.command_id, got %+v err=%v", found, err)
	}

	// Verify MarkRead and MarkCleared work over ConnectRPC for visible sessions and reject hidden ones.
	if err := a.Store.Write(t.Context(), func(tx *sql.Tx) error {
		act := model.Conversation{ID: "sess-rpc", ChatID: "chat-rpc", AgentID: "agent-rpc", Kind: "main", Title: "RPC Chat", UnreadSequence: 10}
		if _, err := tx.Exec("UPDATE sessions SET activity=? WHERE id='sess-rpc'", store.JSON(act)); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO agents(id,data) VALUES('agent-rpc-hidden',?)", store.JSON(model.Agent{ID: "agent-rpc-hidden", Name: "Hidden"})); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO chats(id,agent_id,data) VALUES('chat-rpc-hidden','agent-rpc-hidden',?)", store.JSON(model.Chat{ID: "chat-rpc-hidden", AgentID: "agent-rpc-hidden", Title: "Hidden"})); err != nil {
			return err
		}
		hiddenAct := model.Conversation{ID: "sess-rpc-hidden", ChatID: "chat-rpc-hidden", AgentID: "agent-rpc-hidden", Kind: "main", Title: "Hidden", UnreadSequence: 10}
		_, err := tx.Exec("INSERT INTO sessions(id,chat_id,kind,data,activity) VALUES('sess-rpc-hidden','chat-rpc-hidden','main',?,?)",
			store.JSON(model.Session{ID: "sess-rpc-hidden", ChatID: "chat-rpc-hidden", AgentID: "agent-rpc-hidden", Kind: "main"}), store.JSON(hiddenAct))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.MarkRead(t.Context(), &syncrpc.MarkReadRequest{Items: []model.ReadMark{{SessionID: "sess-rpc", Sequence: 10}}}); err != nil {
		t.Fatalf("MarkRead RPC failed: %v", err)
	}
	if _, err := client.MarkCleared(t.Context(), &syncrpc.MarkClearedRequest{Items: []model.ClearMark{{SessionID: "sess-rpc", Sequence: 10}}}); err != nil {
		t.Fatalf("MarkCleared RPC failed: %v", err)
	}
	var readSeq, clearedSeq int64
	if err := a.Store.DB.QueryRow("SELECT coalesce(json_extract(activity,'$.readSequence'),0), coalesce(json_extract(activity,'$.clearedSequence'),0) FROM sessions WHERE id='sess-rpc'").Scan(&readSeq, &clearedSeq); err != nil || readSeq != 10 || clearedSeq != 10 {
		t.Fatalf("expected read=10 cleared=10 after RPC, got read=%d cleared=%d (%v)", readSeq, clearedSeq, err)
	}
	if _, err := client.MarkCleared(t.Context(), &syncrpc.MarkClearedRequest{Items: []model.ClearMark{{SessionID: "sess-rpc", Sequence: 0}}}); err != nil {
		t.Fatalf("MarkCleared restore RPC failed: %v", err)
	}
	if err := a.Store.DB.QueryRow("SELECT coalesce(json_extract(activity,'$.clearedSequence'),0) FROM sessions WHERE id='sess-rpc'").Scan(&clearedSeq); err != nil || clearedSeq != 0 {
		t.Fatalf("expected cleared=0 after RPC restore, got %d (%v)", clearedSeq, err)
	}
	if _, err := client.MarkCleared(t.Context(), &syncrpc.MarkClearedRequest{Items: []model.ClearMark{{SessionID: "sess-rpc-hidden", Sequence: 10}}}); err == nil {
		t.Fatal("expected MarkCleared RPC to reject hidden session")
	}
}
