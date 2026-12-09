package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lever/internal/app"
	"lever/internal/cli"
	"lever/internal/localipc"
	"lever/internal/model"
)

func TestTopicCLIFromActiveExecutionAndFirstReplyHandoff(t *testing.T) {
	t.Setenv("LEVER_EXECUTION_TOKEN", "")
	t.Setenv("LEVER_AGENT_URL", "")
	f := newFixture(t)
	f.startLocalCLI()
	agent := f.agent("pi")
	chat := f.chat(agent)

	waiting := f.wait(f.send(chat.ID, "main", "", "[pi-question]").ID, "waiting_user")
	rawToken, err := os.ReadFile(filepath.Join(f.root, "pi-execution-token"))
	token := strings.TrimSpace(string(rawToken))
	if err != nil || token == "" {
		t.Fatalf("Pi runtime did not receive execution token: %v", err)
	}

	runExecCLI := func(stdin string, out any, args ...string) error {
		t.Helper()
		t.Setenv("LEVER_AGENT_URL", f.s.URL+"/agent-cli")
		t.Setenv("LEVER_EXECUTION_TOKEN", token)
		var stdout, stderr bytes.Buffer
		handled, err := cli.RunWithInput(args, f.a.Store.Dir, strings.NewReader(stdin), &stdout, &stderr)
		if !handled {
			t.Fatalf("CLI did not handle %v", args)
		}
		if err == nil && out != nil {
			if uErr := json.Unmarshal(stdout.Bytes(), out); uErr != nil {
				t.Fatalf("decode %v output %q: %v", args, stdout.String(), uErr)
			}
		}
		return err
	}

	// Execution token cannot bypass requestKey on scoped create; explicit --chat prompts for approval.
	if err := runExecCLI("", nil, "topic", "create", "--title", "Missing key"); err == nil {
		t.Fatal("expected error when --request-key is omitted")
	}
	crossChatErrCh := make(chan error, 1)
	go func() {
		crossChatErrCh <- runExecCLI("", nil, "topic", "create", "--chat", chat.ID, "--title", "Cross chat", "--request-key", "k-chat")
	}()
	var crossChatApproval model.Request
	crossDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(crossDeadline) {
		var overview model.Overview
		f.request("GET", "/overview", nil, 200, &overview)
		for _, req := range overview.Requests {
			if req.RunID == waiting.ID && req.Status == "pending" && req.Kind == "approval" && req.Title == "Create Lever topics" {
				crossChatApproval = req
				break
			}
		}
		if crossChatApproval.ID != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if crossChatApproval.ID == "" {
		t.Fatal("expected interactive approval card when --chat is passed with execution capability")
	}
	f.request("POST", "/requests/"+crossChatApproval.ID+"/answer", model.Answer{Allow: false, OptionID: "deny"}, 200, nil)
	if err := <-crossChatErrCh; err == nil || !strings.Contains(err.Error(), "declined") {
		t.Fatalf("expected declined error when --chat topic create is rejected, got %v", err)
	}

	// Batch create 2 topics via stdin JSON.
	batchPayload := `[
		{"requestKey":"idea-1","title":"Idea 1: Isolate token","brief":"Split agent CLI traffic onto a dedicated capability route."},
		{"requestKey":"idea-2","title":"Idea 2: Batch CLI","brief":"Allow creating multiple topics in one shell call."}
	]`
	var created []app.TopicCreateResult
	if err := runExecCLI(batchPayload, &created, "topic", "create", "--json", "-"); err != nil {
		t.Fatalf("batch topic create failed: %v", err)
	}
	if len(created) != 2 || !created[0].Created || !created[1].Created || created[0].ChatID != chat.ID || created[1].Title != "Idea 2: Batch CLI" {
		t.Fatalf("unexpected batch result: %+v", created)
	}

	// Idempotent replay returns same session IDs with created=false.
	var replayed []app.TopicCreateResult
	if err := runExecCLI(batchPayload, &replayed, "topic", "create", "--json", "-"); err != nil {
		t.Fatalf("idempotent replay failed: %v", err)
	}
	if len(replayed) != 2 || replayed[0].SessionID != created[0].SessionID || replayed[0].Created || replayed[1].SessionID != created[1].SessionID || replayed[1].Created {
		t.Fatalf("unexpected replay result: %+v", replayed)
	}

	// Reusing a request key with a different payload conflicts.
	if err := runExecCLI("", nil, "topic", "create", "--title", "Changed title", "--request-key", "idea-1"); err == nil {
		t.Fatal("expected conflict when reusing requestKey with different input")
	}

	// Single create via flags + stdin brief.
	var single app.TopicCreateResult
	if err := runExecCLI("Detailed **markdown** brief for option 3.", &single, "topic", "create", "--title", "Idea 3: Brief", "--brief", "-", "--request-key", "idea-3"); err != nil {
		t.Fatalf("single topic create failed: %v", err)
	}
	if !single.Created || single.SessionID == "" {
		t.Fatalf("unexpected single create result: %+v", single)
	}

	// Per-run cap (10 topics max): we already have 3, adding 8 more must fail cleanly.
	var tooMany []app.TopicCreateItem
	for i := 4; i <= 11; i++ {
		tooMany = append(tooMany, app.TopicCreateItem{RequestKey: fmt.Sprintf("idea-%d", i), Title: fmt.Sprintf("Idea %d", i)})
	}
	rawTooMany, _ := json.Marshal(tooMany)
	if err := runExecCLI(string(rawTooMany), nil, "topic", "create", "--json", "-"); err == nil {
		t.Fatal("expected error when exceeding per-run topic limit")
	}

	// Read-only control-plane queries succeed over LEVER_AGENT_URL in all permission modes,
	// while control-plane writes prompt for interactive user approval in non-full_access mode.
	for _, allowedRead := range [][]string{{"agent", "list"}, {"chat", "list"}} {
		if err := runExecCLI("", nil, allowedRead...); err != nil {
			t.Fatalf("read-only agent CLI command %v failed: %v", allowedRead, err)
		}
	}
	sendErrCh := make(chan error, 1)
	go func() {
		sendErrCh <- runExecCLI("", nil, "chat", "send", "--chat", chat.ID, "--text", "hi")
	}()
	var sendApproval model.Request
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var overview model.Overview
		f.request("GET", "/overview", nil, 200, &overview)
		for _, req := range overview.Requests {
			if req.RunID == waiting.ID && req.Status == "pending" && req.Kind == "approval" && req.Title == "Send message via Lever CLI" {
				sendApproval = req
				break
			}
		}
		if sendApproval.ID != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if sendApproval.ID == "" {
		t.Fatal("expected interactive approval card for chat send over LEVER_AGENT_URL")
	}
	f.request("POST", "/requests/"+sendApproval.ID+"/answer", model.Answer{Allow: false, OptionID: "deny"}, 200, nil)
	if err := <-sendErrCh; err == nil || !strings.Contains(err.Error(), "declined") {
		t.Fatalf("expected declined error for chat send, got %v", err)
	}

	// List topics scoped to the current Chat.
	var listed []model.TopicSummary
	if err := runExecCLI("", &listed, "topic", "list"); err != nil {
		t.Fatalf("topic list failed: %v", err)
	}
	if len(listed) != 3 {
		t.Fatalf("expected 3 created topics, got %d: %+v", len(listed), listed)
	}

	// Stop the waiting run and check persisted receipts & overview visibility.
	f.request("POST", "/runs/"+waiting.ID+"/stop", nil, 200, nil)
	stopped := f.wait(waiting.ID, "interrupted")
	if len(stopped.CreatedTopics) != 3 || stopped.CreatedTopics[0].SessionID != created[0].SessionID {
		t.Fatalf("missing createdTopics receipts on run: %+v", stopped.CreatedTopics)
	}

	var sessionView model.SessionView
	f.request("GET", "/sessions/"+created[0].SessionID, nil, 200, &sessionView)
	if sessionView.Root != nil {
		t.Fatalf("expected 0-run topic, got root run: %+v", sessionView.Root)
	}
	if sessionView.Session.Opening == nil || sessionView.Session.Opening.OriginRunID != waiting.ID || !strings.Contains(sessionView.Session.Opening.Brief, "dedicated capability route") {
		t.Fatalf("unexpected topic opening: %+v", sessionView.Session.Opening)
	}

	var overview model.Overview
	f.request("GET", "/overview", nil, 200, &overview)
	foundInSidebar := false
	for _, conv := range overview.Conversations {
		if conv.ID == created[0].SessionID && conv.Title == "Idea 1: Isolate token" && strings.Contains(conv.Preview, "dedicated capability route") {
			foundInSidebar = true
		}
	}
	if !foundInSidebar {
		t.Fatalf("created 0-run topic missing from overview conversations: %+v", overview.Conversations)
	}

	// First reply into the newly created topic triggers handoff with the opening brief.
	reply := f.wait(f.send(chat.ID, "reply", created[0].SessionID, "Looks good, let's refine the route name.").ID, "completed")
	if !reply.Handoff {
		t.Fatal("expected first reply on brief-seeded topic to enable handoff")
	}
	historyFile := filepath.Join(f.a.Store.Dir, "sessions", created[0].SessionID, "history-"+reply.ID+".jsonl")
	historyRaw, err := os.ReadFile(historyFile)
	if err != nil || !strings.Contains(string(historyRaw), "topic_opening") || !strings.Contains(string(historyRaw), "dedicated capability route") {
		t.Fatalf("expected topic opening in handoff history file, err=%v content=%q", err, string(historyRaw))
	}
}

func TestLocalIPCOperatorTokenRequiredWithoutExecutionToken(t *testing.T) {
	t.Setenv("LEVER_EXECUTION_TOKEN", "")
	t.Setenv("LEVER_AGENT_URL", "")
	f := newFixture(t)
	f.startLocalCLI()
	agent := f.agent("codex")
	chat := f.chat(agent)

	// Legitimate local operator CLI succeeds (automatically sends X-Lever-Operator).
	var opCreated app.TopicCreateResult
	var stdout, stderr bytes.Buffer
	handled, err := cli.Run([]string{"topic", "create", "--chat", chat.ID, "--title", "Operator topic", "--brief", "Started from shell"}, f.a.Store.Dir, &stdout, &stderr)
	if !handled || err != nil {
		t.Fatalf("operator topic create failed: handled=%v err=%v stderr=%s", handled, err, stderr.String())
	}
	if err := json.Unmarshal(stdout.Bytes(), &opCreated); err != nil || !opCreated.Created || opCreated.SessionID == "" {
		t.Fatalf("unexpected operator topic create output: %q (%v)", stdout.String(), err)
	}

	// Raw localipc call missing both Authorization and X-Lever-Operator is rejected.
	rawClient := &http.Client{
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return localipc.Dial(ctx, f.a.Store.Dir)
			},
		},
	}
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodGet, "/agents", ""},
		{http.MethodGet, "/chats", ""},
		{http.MethodGet, "/topics?chat=" + chat.ID, ""},
		{http.MethodPost, "/topics", `{"chatId":"` + chat.ID + `","title":"Spoofed"}`},
		{http.MethodPost, "/context/find", `{"chatId":"` + chat.ID + `"}`},
	} {
		req, err := http.NewRequest(tc.method, "http://lever"+tc.path, strings.NewReader(tc.body))
		if err != nil {
			t.Fatal(err)
		}
		if tc.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := rawClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed to dial: %v", tc.method, tc.path, err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Fatalf("%s %s without operator token returned %d, want 403", tc.method, tc.path, res.StatusCode)
		}
	}
}
