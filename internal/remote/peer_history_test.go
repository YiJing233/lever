package remote

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"lever/internal/model"
	p "lever/internal/remoteproto"
	"lever/internal/store"
)

func TestPeerHistoryExpandsStepsAndOpaqueToolIDs(t *testing.T) {
	host, actor, _ := setupPeerTestHost(t, p.AccessChat)
	chat := model.Chat{ID: "history-chat", AgentID: "agent-a"}
	session := model.Session{ID: "history-main", ChatID: chat.ID, AgentID: chat.AgentID, Kind: "main"}
	tool := model.Item{ID: "read/进度 50%", Title: "Read", Kind: "tool", Status: "completed", Text: strings.Repeat("result", 128*1024)}
	run := model.Run{ID: "history-run", AgentID: chat.AgentID, ChatID: chat.ID, SessionID: session.ID, Status: "completed",
		Items: []model.Item{tool, {ID: "answer", Kind: "text", Text: "Done", Status: "completed"}}}
	if err := host.App.Store.Write(t.Context(), func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO chats(id,agent_id,data) VALUES(?,?,?)", chat.ID, chat.AgentID, store.JSON(chat)); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO sessions(id,chat_id,kind,data) VALUES(?,?,?,?)", session.ID, chat.ID, session.Kind, store.JSON(session)); err != nil {
			return err
		}
		return store.InsertRun(tx, &run, run.ID, run.ID)
	}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/chats/" + chat.ID, "/sessions/" + session.ID + "/runs"} {
		var page model.SessionRuns
		body := callPeer(t, host, actor, http.MethodGet, "/peer/v1"+path+"?limit=12&steps=collapsed&toolOutput=lazy", nil, 200)
		if err := json.Unmarshal(body, &page); err != nil || len(body) >= 4096 || len(page.Runs) != 1 || page.Runs[0].StepCount != 1 || len(page.Runs[0].Items) != 1 || page.Runs[0].Items[0].Text != "Done" {
			t.Fatalf("unexpected collapsed %s: %d bytes, %v", path, len(body), err)
		}
	}
	path := "/peer/v1/runs/" + run.ID
	var detail p.PeerRun
	body := callPeer(t, host, actor, http.MethodGet, path+"?toolOutput=lazy", nil, 200)
	if err := json.Unmarshal(body, &detail); err != nil || len(body) >= 4096 || len(detail.Run.Items) != 2 || !slices.Equal(detail.Run.Items[0].DetailIDs, []string{tool.ID}) {
		t.Fatal("expanding steps fetched or lost the tool output", err)
	}
	body = callPeer(t, host, actor, http.MethodGet, path+"/details?item="+url.QueryEscape(tool.ID), nil, 200)
	var text string
	if err := json.Unmarshal(body, &text); err != nil || text != tool.Text {
		t.Fatal("expanded output differs", err)
	}
	callPeer(t, host, actor, http.MethodGet, path+"/details?item=answer", nil, 404)
}
