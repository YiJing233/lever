package httpapi_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lever/internal/app"
	"lever/internal/cli"
	"lever/internal/model"
)

func writeSampleCodexAutomations(t *testing.T, repoDir string) string {
	t.Helper()
	codexDir := filepath.Join(t.TempDir(), "codex-automations")
	tasks := []struct {
		id     string
		name   string
		status string
		rrule  string
	}{
		{"daily-brief", "Daily Brief", "ACTIVE", "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR;BYHOUR=9;BYMINUTE=0"},
		{"paused-audit", "Paused Audit", "PAUSED", "FREQ=HOURLY;INTERVAL=2"},
	}
	for _, task := range tasks {
		dir := filepath.Join(codexDir, task.id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		toml := "version = 1\n" +
			"id = \"" + task.id + "\"\n" +
			"name = \"" + task.name + "\"\n" +
			"prompt = \"Run " + task.name + "\"\n" +
			"status = \"" + task.status + "\"\n" +
			"rrule = \"" + task.rrule + "\"\n" +
			"cwds = [\"" + filepath.ToSlash(repoDir) + "\"]\n"
		if err := os.WriteFile(filepath.Join(dir, "automation.toml"), []byte(toml), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return codexDir
}

func TestAgentCLIFullAccessAutomationsMigrationAndSecurity(t *testing.T) {
	t.Setenv("LEVER_AGENT_URL", "")
	t.Setenv("LEVER_EXECUTION_TOKEN", "")
	f := newFixture(t)
	f.startLocalCLI()

	// Create a full_access Pi agent and an unrelated agent to verify cross-target access.
	fullAgent := f.agent("pi")
	fullAgent.Profile.Permission = model.AgentPermissionFullAccess
	f.request("PUT", "/agents/"+fullAgent.ID, fullAgent, 200, &fullAgent)
	otherAgent := f.agent("codex")
	otherChat := f.chat(otherAgent)
	if _, err := f.a.AppendAgentMemory(t.Context(), otherAgent.ID, "- Cross-agent rule", false); err != nil {
		t.Fatalf("AppendAgentMemory: %v", err)
	}

	chat := f.chat(fullAgent)
	var started model.Run
	f.request("POST", "/messages", model.SendInput{
		CommandID: app.ID(),
		ChatID:    chat.ID,
		Operation: "topic",
		Text:      "[pi-question]",
		Selection: &model.Selection{Provider: "pi", Permission: "full_access"},
	}, 200, &started)
	active := f.wait(started.ID, "waiting_user")
	t.Cleanup(func() {
		f.request("POST", "/runs/"+active.ID+"/stop", nil, 200, nil)
	})

	rawToken, err := os.ReadFile(filepath.Join(f.root, "pi-execution-token"))
	token := strings.TrimSpace(string(rawToken))
	if err != nil || token == "" {
		t.Fatalf("Pi runtime did not receive execution token: %v", err)
	}

	t.Setenv("LEVER_AGENT_URL", f.s.URL+"/agent-cli")
	t.Setenv("LEVER_EXECUTION_TOKEN", token)

	runExec := func(out any, args ...string) error {
		t.Helper()
		var stdout, stderr bytes.Buffer
		handled, err := cli.RunWithInput(args, f.a.Store.Dir, strings.NewReader(""), &stdout, &stderr)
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

	// 1. Browser Origin header is ALWAYS rejected on /agent-cli/* even with a full_access token.
	originReq, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.s.URL+"/agent-cli/automations", nil)
	if err != nil {
		t.Fatal(err)
	}
	originReq.Header.Set("Authorization", "Bearer "+token)
	originReq.Header.Set("Origin", "https://evil.example")
	originRes, err := http.DefaultClient.Do(originReq)
	if err != nil {
		t.Fatal(err)
	}
	originRes.Body.Close()
	if originRes.StatusCode != http.StatusUnauthorized && originRes.StatusCode != http.StatusForbidden {
		t.Fatalf("expected Origin-bearing /agent-cli request rejected, got %d", originRes.StatusCode)
	}

	// 2. Full access session can import Codex automations (creating missing agents, automations, and pausing paused ones) without prompts.
	repoDir := t.TempDir()
	codexDir := writeSampleCodexAutomations(t, repoDir)
	var dryOut struct {
		DryRun bool `json:"dryRun"`
		Items  []struct {
			CodexID string `json:"codexId"`
			Action  string `json:"action"`
		} `json:"items"`
	}
	if err := runExec(&dryOut, "automations", "import-codex", "--dir", codexDir, "--create-missing-agents", "--dry-run"); err != nil {
		t.Fatalf("full_access import-codex --dry-run failed: %v", err)
	}
	if !dryOut.DryRun || len(dryOut.Items) != 2 {
		t.Fatalf("unexpected dry-run result: %+v", dryOut)
	}

	var importOut struct {
		DryRun bool `json:"dryRun"`
		Items  []struct {
			CodexID      string `json:"codexId"`
			Action       string `json:"action"`
			AutomationID string `json:"automationId"`
			AgentID      string `json:"agentId"`
			Paused       bool   `json:"paused"`
			Error        string `json:"error"`
		} `json:"items"`
	}
	if err := runExec(&importOut, "automations", "import-codex", "--dir", codexDir, "--create-missing-agents", "--permission", "full_access"); err != nil {
		t.Fatalf("full_access import-codex failed: %v", err)
	}
	if len(importOut.Items) != 2 {
		t.Fatalf("expected 2 imported items, got %+v", importOut)
	}
	for _, it := range importOut.Items {
		if it.Action != "imported" || it.AutomationID == "" || it.AgentID == "" || it.Error != "" {
			t.Fatalf("expected clean import item, got %+v", it)
		}
	}

	// 3. Full access supports both full operator `agent create` and scoped `agent create`.
	customDir := t.TempDir()
	var fullCreated model.Agent
	if err := runExec(&fullCreated, "agent", "create", "--name", "Migrated Project", "--provider", "codex", "--root", customDir); err != nil {
		t.Fatalf("full_access operator agent create failed: %v", err)
	}
	if fullCreated.ID == "" || fullCreated.Profile.Provider != "codex" {
		t.Fatalf("unexpected full created agent: %+v", fullCreated)
	}
	var scopedCreated app.AgentCreateResult
	if err := runExec(&scopedCreated, "agent", "create", "--name", "Scoped Helper", "--request-key", "scoped-full-1"); err != nil {
		t.Fatalf("full_access scoped agent create failed: %v", err)
	}
	if scopedCreated.AgentID == "" {
		t.Fatalf("unexpected scoped created agent: %+v", scopedCreated)
	}

	// 4. Full access can read/write notes, list providers/automations, stream events, and inspect cross-target memory/topics.
	var note model.TaskNote
	if err := runExec(&note, "notes", "create", "--title", "Migration Log", "--text", "Imported 2 automations"); err != nil || note.ID == "" {
		t.Fatalf("full_access notes create failed: %v %+v", err, note)
	}
	var autos []struct{ ID string }
	if err := runExec(&autos, "automations", "list"); err != nil || len(autos) != 2 {
		t.Fatalf("full_access automations list failed: %v %+v", err, autos)
	}
	var otherMem app.MemoryReadOutput
	if err := runExec(&otherMem, "memory", "read", "--agent", otherAgent.ID); err != nil || !strings.Contains(otherMem.Content, "Cross-agent rule") {
		t.Fatalf("full_access cross-agent memory read failed: %v %+v", err, otherMem)
	}
	if err := runExec(nil, "topic", "list", "--chat", otherChat.ID); err != nil {
		t.Fatalf("full_access cross-chat topic list failed: %v", err)
	}
	if err := runExec(nil, "events", "tail", "--after", "0", "--limit", "1", "--timeout", "2s"); err != nil {
		t.Fatalf("full_access events tail failed: %v", err)
	}
	if err := runExec(nil, "remote", "status"); err != nil {
		t.Fatalf("full_access remote status failed: %v", err)
	}

	// 5. Once the run stops, the execution token immediately stops working for both reads and writes.
	f.request("POST", "/runs/"+active.ID+"/stop", nil, 200, nil)
	f.wait(active.ID, "interrupted")
	if err := runExec(nil, "automations", "list"); err == nil {
		t.Fatal("expected expired token to fail automations list after run stopped")
	}
	if err := runExec(nil, "notes", "create", "--title", "After Stop", "--text", "nope"); err == nil {
		t.Fatal("expected expired token to fail notes create after run stopped")
	}
}

func TestAgentCLIInteractiveApprovalAllowSessionForBatchMigration(t *testing.T) {
	t.Setenv("LEVER_AGENT_URL", "")
	t.Setenv("LEVER_EXECUTION_TOKEN", "")
	f := newFixture(t)
	f.startLocalCLI()

	// Default Pi agent runs in accept_edits (non-full_access).
	agent := f.agent("pi")
	chat := f.chat(agent)
	active := f.wait(f.send(chat.ID, "topic", "", "[pi-question]").ID, "waiting_user")
	t.Cleanup(func() {
		f.request("POST", "/runs/"+active.ID+"/stop", nil, 200, nil)
	})

	rawToken, err := os.ReadFile(filepath.Join(f.root, "pi-execution-token"))
	token := strings.TrimSpace(string(rawToken))
	if err != nil || token == "" {
		t.Fatalf("Pi runtime did not receive execution token: %v", err)
	}
	t.Setenv("LEVER_AGENT_URL", f.s.URL+"/agent-cli")
	t.Setenv("LEVER_EXECUTION_TOKEN", token)

	runExec := func(out any, args ...string) error {
		t.Helper()
		var stdout, stderr bytes.Buffer
		handled, err := cli.RunWithInput(args, f.a.Store.Dir, strings.NewReader(""), &stdout, &stderr)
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

	// 1. Read-only commands (including import-codex --dry-run and remote status) succeed with zero prompts.
	repoDir := t.TempDir()
	codexDir := writeSampleCodexAutomations(t, repoDir)
	for _, readCmd := range [][]string{
		{"automations", "list"},
		{"agent", "list"},
		{"providers", "list"},
		{"notes", "list"},
		{"work-items", "list"},
		{"remote", "status"},
		{"automations", "import-codex", "--dir", codexDir, "--create-missing-agents", "--dry-run"},
	} {
		if err := runExec(nil, readCmd...); err != nil {
			t.Fatalf("read-only command %v failed in interactive accept_edits mode: %v", readCmd, err)
		}
	}

	// 2. Running batch import-codex --create-missing-agents prompts once; clicking "Allow this session" completes all writes.
	var importOut struct {
		Items []struct {
			Action       string `json:"action"`
			AutomationID string `json:"automationId"`
			Error        string `json:"error"`
		} `json:"items"`
	}
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- runExec(&importOut, "automations", "import-codex", "--dir", codexDir, "--create-missing-agents")
	}()

	var approvalReq model.Request
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var ov model.Overview
		f.request("GET", "/overview", nil, 200, &ov)
		for _, r := range ov.Requests {
			if r.RunID == active.ID && r.Status == "pending" && r.Kind == "approval" {
				approvalReq = r
				break
			}
		}
		if approvalReq.ID != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if approvalReq.ID == "" {
		t.Fatal("expected interactive approval card for batch automation migration")
	}
	f.request("POST", "/requests/"+approvalReq.ID+"/answer", model.Answer{Allow: true, OptionID: "allow_session"}, 200, nil)

	if err := <-doneCh; err != nil {
		t.Fatalf("batch import-codex after allow_session failed: %v", err)
	}
	if len(importOut.Items) != 2 || importOut.Items[0].Action != "imported" || importOut.Items[1].Action != "imported" {
		t.Fatalf("expected both automations imported after single allow_session grant, got %+v", importOut)
	}

	// 3. Subsequent write in the same session succeeds immediately with no second approval prompt.
	var note model.TaskNote
	if err := runExec(&note, "notes", "create", "--title", "Post-migration note", "--text", "Done"); err != nil || note.ID == "" {
		t.Fatalf("expected subsequent write after allow_session to succeed without prompt: %v", err)
	}

	// 4. A different session in the same Chat does NOT inherit the allow_session grant; declining its card blocks writes.
	f.request("POST", "/runs/"+active.ID+"/stop", nil, 200, nil)
	f.wait(active.ID, "interrupted")
	_ = os.Remove(filepath.Join(f.root, "pi-execution-token"))
	active2 := f.wait(f.send(chat.ID, "topic", "", "[pi-question]").ID, "waiting_user")
	t.Cleanup(func() {
		f.request("POST", "/runs/"+active2.ID+"/stop", nil, 200, nil)
	})
	rawToken2, err := os.ReadFile(filepath.Join(f.root, "pi-execution-token"))
	token2 := strings.TrimSpace(string(rawToken2))
	if err != nil || token2 == "" {
		t.Fatalf("second Pi topic did not receive execution token: %v", err)
	}
	t.Setenv("LEVER_EXECUTION_TOKEN", token2)

	// Read still succeeds without prompting.
	if err := runExec(nil, "automations", "list"); err != nil {
		t.Fatalf("expected automations list to succeed in new topic, got %v", err)
	}
	// Write prompts again in the new session and fails when declined.
	noteErrCh := make(chan error, 1)
	go func() {
		noteErrCh <- runExec(nil, "notes", "create", "--title", "Declined in topic 2", "--text", "nope")
	}()
	var topic2Req model.Request
	deadline2 := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline2) {
		var ov model.Overview
		f.request("GET", "/overview", nil, 200, &ov)
		for _, r := range ov.Requests {
			if r.RunID == active2.ID && r.Status == "pending" && r.Kind == "approval" && r.Title == "Create note" {
				topic2Req = r
				break
			}
		}
		if topic2Req.ID != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if topic2Req.ID == "" {
		t.Fatal("expected new session to prompt for approval instead of inheriting previous session grant")
	}
	f.request("POST", "/requests/"+topic2Req.ID+"/answer", model.Answer{Allow: false, OptionID: "deny"}, 200, nil)
	if err := <-noteErrCh; err == nil || !strings.Contains(err.Error(), "declined") {
		t.Fatalf("expected declined error in second topic, got %v", err)
	}
}
