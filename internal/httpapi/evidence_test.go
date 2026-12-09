package httpapi_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lever/internal/cli"
	"lever/internal/model"
)

func TestSessionEvidencesHTTPAndCLI(t *testing.T) {
	t.Setenv("LEVER_EXECUTION_TOKEN", "")
	t.Setenv("LEVER_AGENT_URL", "")
	f := newFixture(t)
	f.startLocalCLI()
	agent := f.agent("pi")
	chat := f.chat(agent)

	waiting := f.wait(f.send(chat.ID, "topic", "", "[pi-question]").ID, "waiting_user")
	rawToken, err := os.ReadFile(filepath.Join(f.root, "pi-execution-token"))
	token := strings.TrimSpace(string(rawToken))
	if err != nil || token == "" {
		t.Fatalf("Pi runtime did not receive execution token: %v", err)
	}

	runExecCLI := func(out any, args ...string) error {
		t.Helper()
		t.Setenv("LEVER_AGENT_URL", f.s.URL+"/agent-cli")
		t.Setenv("LEVER_EXECUTION_TOKEN", token)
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

	// Explicit --session override prompts for interactive user approval in non-full_access mode; declining blocks it.
	evErrCh := make(chan error, 1)
	go func() {
		evErrCh <- runExecCLI(nil, "evidence", "set", "--session", waiting.SessionID, "--key", "pr", "--label", "PR #1")
	}()
	var evApproval model.Request
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var ov model.Overview
		f.request(http.MethodGet, "/overview", nil, http.StatusOK, &ov)
		for _, req := range ov.Requests {
			if req.RunID == waiting.ID && req.Status == "pending" && req.Kind == "approval" && req.Title == "Update session evidence" {
				evApproval = req
				break
			}
		}
		if evApproval.ID != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if evApproval.ID == "" {
		t.Fatal("expected interactive approval card when --session override is passed with execution token")
	}
	f.request(http.MethodPost, "/requests/"+evApproval.ID+"/answer", model.Answer{Allow: false, OptionID: "deny"}, http.StatusOK, nil)
	if err := <-evErrCh; err == nil || !strings.Contains(err.Error(), "declined") {
		t.Fatalf("expected declined error when --session override is rejected, got %v", err)
	}
	if err := runExecCLI(nil, "evidence", "set", "--key", "xss", "--label", "Bad", "--url", "javascript:alert(1)"); err == nil {
		t.Fatal("expected error for javascript: evidence URL")
	}
	if err := runExecCLI(nil, "evidence", "set", "--key", "esc", "--label", "Escape", "--url", "../secret.txt"); err == nil {
		t.Fatal("expected error for escaping relative path")
	}

	// Agent upserts status pill on its own session, then updates in place.
	var list []model.SessionEvidence
	if err := runExecCLI(&list, "evidence", "set", "--key", "ci/e2e", "--kind", "check", "--status", "running", "--label", "E2E running", "--url", "https://ci.example.com/1"); err != nil {
		t.Fatalf("agent evidence set: %v", err)
	}
	if len(list) != 1 || list[0].Key != "ci/e2e" || list[0].Status != "running" || list[0].Source != "agent" {
		t.Fatalf("unexpected evidence list: %+v", list)
	}
	if err := runExecCLI(&list, "evidence", "set", "--key", "ci/e2e", "--kind", "check", "--status", "failed", "--label", "E2E 2 failed", "--summary", "drag-sort timeout", "--url", "https://ci.example.com/1"); err != nil {
		t.Fatalf("agent evidence update: %v", err)
	}
	if len(list) != 1 || list[0].Status != "failed" || list[0].Summary != "drag-sort timeout" {
		t.Fatalf("expected in-place upsert, got %+v", list)
	}

	// Verify projection into overview conversations and session view.
	var ov model.Overview
	f.request(http.MethodGet, "/overview", nil, http.StatusOK, &ov)
	var found *model.Conversation
	for i := range ov.Conversations {
		if ov.Conversations[i].ID == waiting.SessionID {
			found = &ov.Conversations[i]
			break
		}
	}
	if found == nil || len(found.Evidences) != 1 || found.Evidences[0].Label != "E2E 2 failed" {
		t.Fatalf("overview conversation missing evidence projection: %+v", found)
	}

	// Manual UI HTTP pin with auto-generated key and default source "manual".
	var httpList []model.SessionEvidence
	f.request(http.MethodPut, "/sessions/"+url.PathEscape(waiting.SessionID)+"/evidences", model.SessionEvidenceInput{
		Label:  "PPE ready",
		Kind:   "preview",
		Status: "passed",
		URL:    "https://ppe.example.com",
	}, http.StatusOK, &httpList)
	if len(httpList) != 2 || httpList[1].Source != "manual" || !strings.HasPrefix(httpList[1].Key, "pin-") {
		t.Fatalf("unexpected manual pin result: %+v", httpList)
	}

	// Manual UI HTTP pin with URL only auto-derives label and kind.
	f.request(http.MethodPut, "/sessions/"+url.PathEscape(waiting.SessionID)+"/evidences", model.SessionEvidenceInput{
		URL: "https://github.com/org/lever/pull/412",
	}, http.StatusOK, &httpList)
	if len(httpList) != 3 || httpList[2].Label != "PR #412" || httpList[2].Kind != "link" || httpList[2].Status != "info" {
		t.Fatalf("expected auto-derived PR label, got %+v", httpList)
	}
	derivedKey := httpList[2].Key

	// Reject manual pin when both label and url are empty.
	f.request(http.MethodPut, "/sessions/"+url.PathEscape(waiting.SessionID)+"/evidences", model.SessionEvidenceInput{
		Status: "info",
	}, http.StatusBadRequest, nil)

	// Manual status toggle on an agent-pinned key preserves its agent source.
	f.request(http.MethodPut, "/sessions/"+url.PathEscape(waiting.SessionID)+"/evidences", model.SessionEvidenceInput{
		Key:     "ci/e2e",
		Kind:    "check",
		Label:   "E2E 2 failed",
		Status:  "passed",
		Summary: "drag-sort timeout",
		URL:     "https://ci.example.com/1",
	}, http.StatusOK, &httpList)
	if len(httpList) != 3 || httpList[0].Key != "ci/e2e" || httpList[0].Status != "passed" || httpList[0].Source != "agent" {
		t.Fatalf("expected manual update to preserve agent source, got %+v", httpList)
	}

	// Remove derived pin via HTTP so remaining count assertions stay tight.
	f.request(http.MethodDelete, "/sessions/"+url.PathEscape(waiting.SessionID)+"/evidences?key="+url.QueryEscape(derivedKey), nil, http.StatusOK, &httpList)
	if len(httpList) != 2 {
		t.Fatalf("expected derived pin removed, got %+v", httpList)
	}

	// Remove agent key via HTTP query parameter (supports slashes in keys like ci/e2e).
	f.request(http.MethodDelete, "/sessions/"+url.PathEscape(waiting.SessionID)+"/evidences?key="+url.QueryEscape("ci/e2e"), nil, http.StatusOK, &httpList)
	if len(httpList) != 1 || httpList[0].Label != "PPE ready" {
		t.Fatalf("expected ci/e2e removed, got %+v", httpList)
	}

	// Local operator CLI lists & removes remaining evidence using explicit --session.
	t.Setenv("LEVER_AGENT_URL", "")
	t.Setenv("LEVER_EXECUTION_TOKEN", "")
	var stdout, stderr bytes.Buffer
	handled, err := cli.RunWithInput([]string{"evidence", "remove", "--session", waiting.SessionID, "--key", httpList[0].Key}, f.a.Store.Dir, strings.NewReader(""), &stdout, &stderr)
	if !handled || err != nil {
		t.Fatalf("operator evidence remove failed (handled=%v): %v %s", handled, err, stderr.String())
	}
	var remaining []model.SessionEvidence
	if err := json.Unmarshal(stdout.Bytes(), &remaining); err != nil || len(remaining) != 0 {
		t.Fatalf("expected empty evidences after remove, got %q (%v)", stdout.String(), err)
	}

	// Builtin lever-evidence skill should be bundled alongside lever-topics.
	skillPath := filepath.Join(f.a.Store.Dir, "sessions", waiting.SessionID, "skills", "lever-evidence", model.SkillEntry)
	if _, err := os.Stat(skillPath); err != nil {
		t.Fatalf("expected builtin lever-evidence skill bundled: %v", err)
	}

	// Cleanly cancel waiting run before teardown.
	f.request(http.MethodPost, "/runs/"+url.PathEscape(waiting.ID)+"/stop", nil, http.StatusOK, nil)
	f.wait(waiting.ID, "interrupted")
}
