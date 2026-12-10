package httpapi_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lever/internal/app"
	"lever/internal/model"
)

func TestSessionForkNativeCodexAndInheritedRuns(t *testing.T) {
	f := newFixture(t)
	agent := f.agent("codex")
	chat := f.chat(agent)

	turn1 := f.wait(f.send(chat.ID, "main", "", "first architecture choice").ID, "completed")
	turn2 := f.wait(f.send(chat.ID, "main", "", "second experiment to discard").ID, "completed")
	if turn1.NativeTurnID == nil || *turn1.NativeTurnID == "" {
		t.Fatalf("expected turn1 to record NativeTurnID, got %+v", turn1)
	}

	// Fork from earlier historical turn1: Codex should natively fork with lastTurnId.
	var forkA model.SessionView
	f.request("POST", "/sessions/"+turn1.SessionID+"/fork", model.ForkSessionInput{
		UpToRunID: turn1.ID,
	}, 200, &forkA)
	if forkA.Session.Kind != "topic" || forkA.Session.ChatID != chat.ID || forkA.Session.ID == turn1.SessionID {
		t.Fatalf("unexpected forked topic session: %+v", forkA.Session)
	}
	if forkA.Session.HandoffFrom == nil ||
		forkA.Session.HandoffFrom.SessionID != turn1.SessionID ||
		forkA.Session.HandoffFrom.UpToRunID != turn1.ID ||
		forkA.Session.HandoffFrom.UpToSequence != turn1.Sequence ||
		forkA.Session.HandoffFrom.Mode != "native" ||
		forkA.Session.HandoffFrom.TurnCount != 1 {
		t.Fatalf("unexpected forkA handoff metadata: %+v", forkA.Session.HandoffFrom)
	}
	if forkA.Session.NativeID == "" || !strings.Contains(forkA.Session.NativeID, *turn1.NativeTurnID) {
		t.Fatalf("expected Codex native fork to pass turn1 lastTurnId, got NativeID=%q", forkA.Session.NativeID)
	}

	// Inherited runs endpoint returns ONLY turn1 (excludes turn2).
	var inherited model.InheritedRuns
	f.request("GET", "/sessions/"+forkA.Session.ID+"/inherited-runs", nil, 200, &inherited)
	if inherited.Total != 1 || len(inherited.Runs) != 1 || inherited.Runs[0].ID != turn1.ID {
		t.Fatalf("expected inherited runs = [turn1], got %+v", inherited)
	}

	// Same turn can be forked multiple times in parallel.
	var forkB model.SessionView
	f.request("POST", "/sessions/"+turn1.SessionID+"/fork", model.ForkSessionInput{
		UpToRunID: turn1.ID,
	}, 200, &forkB)
	if forkB.Session.ID == forkA.Session.ID {
		t.Fatalf("expected second fork from same turn to create a distinct topic")
	}

	// Sending a reply in forkA reuses native fork (no handoff JSONL needed).
	replyA := f.wait(f.send(chat.ID, "reply", forkA.Session.ID, "explore option A").ID, "completed")
	if replyA.Handoff {
		t.Fatalf("expected native-forked Codex reply not to use text handoff, got %+v", replyA)
	}

	// Chained fork: main(turn1) -> forkA(replyA) -> forkC; inherited-runs walks both hops in order.
	var forkC model.SessionView
	f.request("POST", "/sessions/"+forkA.Session.ID+"/fork", model.ForkSessionInput{
		UpToRunID: replyA.ID,
	}, 200, &forkC)
	var inheritedC model.InheritedRuns
	f.request("GET", "/sessions/"+forkC.Session.ID+"/inherited-runs", nil, 200, &inheritedC)
	if inheritedC.Total != 2 || len(inheritedC.Runs) != 2 || inheritedC.Runs[0].ID != turn1.ID || inheritedC.Runs[1].ID != replyA.ID {
		t.Fatalf("expected chained inherited runs [turn1, replyA], got %+v", inheritedC)
	}

	// Switching provider before first turn in forkB falls back cleanly to portable handoff without leaking turn2.
	var switched model.Run
	f.request("POST", "/messages", model.SendInput{
		CommandID: app.ID(),
		ChatID:    chat.ID,
		Operation: "reply",
		SessionID: forkB.Session.ID,
		Text:      "explore option B on claude",
		Selection: &model.Selection{Provider: "claude"},
	}, 200, &switched)
	switched = f.wait(switched.ID, "completed")
	if !switched.Handoff {
		t.Fatalf("expected provider-switched fork to fall back to handoff")
	}
	historyBytes, err := os.ReadFile(filepath.Join(f.a.Store.Dir, "sessions", forkB.Session.ID, "history-"+switched.ID+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	history := string(historyBytes)
	if !strings.Contains(history, "first architecture choice") || strings.Contains(history, turn2.Input) {
		t.Fatalf("switched fork history violated boundary: %s", history)
	}
}

func TestSessionForkClaudeTipAndStaleTipFallback(t *testing.T) {
	f := newFixture(t)
	agent := f.agent("claude")
	chat := f.chat(agent)

	// Run first turn on Claude and seed a matching Claude transcript file on disk so forkClaude treats it as native-eligible.
	turn1 := f.wait(f.send(chat.ID, "main", "", "claude initial context").ID, "completed")
	var mainView model.SessionView
	f.request("GET", "/sessions/"+turn1.SessionID, nil, 200, &mainView)
	if mainView.Session.NativeID == "" {
		t.Fatalf("expected Claude turn1 to bind NativeID")
	}
	// Fake runtime uses "claude-<ts>" by default; replace with a UUID so findClaudeTranscriptPath matches.
	claudeUUID := app.ID()
	if _, err := f.a.Store.DB.Exec("UPDATE sessions SET data=json_set(data,'$.nativeId',?) WHERE id=?", claudeUUID, turn1.SessionID); err != nil {
		t.Fatal(err)
	}
	var providers []model.ProviderInfo
	f.request("GET", "/providers", nil, 200, &providers)
	var claudeConfigDir string
	for _, p := range providers {
		if p.ID == "claude" {
			claudeConfigDir = p.ConfigPath
			break
		}
	}
	if claudeConfigDir == "" {
		t.Fatalf("claude provider config path not found in %+v", providers)
	}
	projectDir := filepath.Join(claudeConfigDir, "projects", "test-proj")
	if err := os.MkdirAll(projectDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, claudeUUID+".jsonl"), []byte(`{"type":"user","uuid":"`+turn1.ID+`","message":{"role":"user","content":"claude initial context"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	// Fork 1: tip stays fresh -> deferred native --fork-session binds brand-new NativeID without JSONL handoff.
	var freshFork model.SessionView
	f.request("POST", "/sessions/"+turn1.SessionID+"/fork", model.ForkSessionInput{UpToRunID: turn1.ID}, 200, &freshFork)
	if freshFork.Session.HandoffFrom == nil || freshFork.Session.HandoffFrom.Mode != "native" {
		t.Fatalf("expected Claude tip fork to start in native mode, got %+v", freshFork.Session.HandoffFrom)
	}
	// Fork 2: created at tip, but parent advances before fork sends its first turn -> must safely downgrade to handoff.
	var staleFork model.SessionView
	f.request("POST", "/sessions/"+turn1.SessionID+"/fork", model.ForkSessionInput{UpToRunID: turn1.ID}, 200, &staleFork)

	freshReply := f.wait(f.send(chat.ID, "reply", freshFork.Session.ID, "fresh claude branch").ID, "completed")
	if freshReply.Handoff {
		t.Fatalf("expected fresh Claude tip fork to run natively without text handoff")
	}
	var freshAfter model.SessionView
	f.request("GET", "/sessions/"+freshFork.Session.ID, nil, 200, &freshAfter)
	if freshAfter.Session.NativeID == "" || freshAfter.Session.NativeID == claudeUUID {
		t.Fatalf("expected Claude --fork-session to bind a new NativeID, got %q", freshAfter.Session.NativeID)
	}

	// Now advance parent session so staleFork's UpToRunID is no longer tip.
	turn2 := f.wait(f.send(chat.ID, "main", "", "parent moved ahead").ID, "completed")
	staleReply := f.wait(f.send(chat.ID, "reply", staleFork.Session.ID, "stale branch reply").ID, "completed")
	if !staleReply.Handoff {
		t.Fatalf("expected stale Claude tip fork to downgrade to portable handoff")
	}
	staleHistory, err := os.ReadFile(filepath.Join(f.a.Store.Dir, "sessions", staleFork.Session.ID, "history-"+staleReply.ID+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(staleHistory), "claude initial context") || strings.Contains(string(staleHistory), turn2.Input) {
		t.Fatalf("stale Claude fork leaked parent's later turn: %s", string(staleHistory))
	}
}
