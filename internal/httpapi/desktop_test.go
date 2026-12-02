package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"lever/internal/app"
	"lever/internal/host"
	"lever/internal/httpapi"
	"lever/internal/model"
	"lever/internal/store"
)

func TestDesktopReattachPreservesExecution(t *testing.T) {
	const address = "127.0.0.1:0"
	dir := t.TempDir()
	firstVite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "first frontend")
	}))
	defer firstVite.Close()
	secondVite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "second frontend")
	}))
	defer secondVite.Close()

	ready, report := io.Pipe()
	defer ready.Close()
	done := make(chan struct{})
	var backendErr error
	go func() {
		defer close(done)
		defer report.Close()
		backendErr = host.ServeDesktop(t.Context(), dir, address, firstVite.URL, report)
	}()
	t.Cleanup(func() { <-done })
	var startup struct{ Error string }
	if err := json.NewDecoder(ready).Decode(&startup); err != nil || startup.Error != "" {
		t.Fatalf("start desktop backend: %v %s", err, startup.Error)
	}
	first, err := host.ConnectDesktop(dir, address, firstVite.URL, false)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	pair, err := url.Parse(first.PairURL)
	if err != nil {
		t.Fatal(err)
	}
	token, err := url.ParseQuery(pair.Fragment)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, s: &httpapi.Server{URL: first.URL, Token: token.Get("token")}, root: t.TempDir()}
	f.request("POST", "/provider-candidates/lever.codex/codex", nil, 200, nil)
	chat := f.chat(f.agent("codex"))
	run := f.send(chat.ID, "main", "", "[approval]")
	var overview model.Overview
	deadline := time.Now().Add(10 * time.Second)
	for len(overview.Requests) == 0 && time.Now().Before(deadline) {
		f.request("GET", "/overview", nil, 200, &overview)
		time.Sleep(20 * time.Millisecond)
	}
	if len(overview.Requests) != 1 || overview.Requests[0].RunID != run.ID {
		t.Fatalf("pending approval before quit: %+v", overview.Requests)
	}
	requestID := overview.Requests[0].ID
	first.Close()
	select {
	case <-done:
		t.Fatalf("backend exited with pending work: %v", backendErr)
	case <-time.After(750 * time.Millisecond):
	}

	second, err := host.ConnectDesktop(dir, address, secondVite.URL, false)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if second.PairURL != first.PairURL {
		t.Fatal("reopen started a different backend")
	}
	// A failed fresh launch must be reported even with a healthy backend that
	// a normal window could attach to.
	logPath := filepath.Join(dir, "backend.log")
	if err := os.Mkdir(logPath, 0700); err != nil {
		t.Fatal(err)
	}
	restarted, err := host.ConnectDesktop(dir, address, secondVite.URL, true)
	if err == nil {
		restarted.Close()
		t.Fatal("explicit restart attached to the running backend")
	}
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || pathErr.Path != logPath {
		t.Fatalf("fresh launch error = %v, want backend log open failure", err)
	}
	response, err := http.Get(second.URL)
	if err != nil {
		t.Fatal(err)
	}
	content, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != http.StatusOK || string(content) != "second frontend" {
		t.Fatalf("reopen used stale Vite origin: %d %q %v", response.StatusCode, content, err)
	}
	f.request("GET", "/overview", nil, 200, &overview)
	if len(overview.Requests) != 1 || overview.Requests[0].ID != requestID || len(overview.Runs) != 1 || overview.Runs[0].ID != run.ID || overview.Runs[0].Status != "waiting_user" {
		t.Fatal("reopen lost the Run or its pending approval")
	}
	f.request("POST", "/requests/"+requestID+"/answer", model.Answer{Allow: true}, 200, nil)
	var history model.SessionRuns
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		f.request("GET", "/sessions/"+run.SessionID+"/runs", nil, 200, &history)
		if len(history.Runs) == 1 && history.Runs[0].ID == run.ID && history.Runs[0].Status == "completed" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(history.Runs) != 1 || history.Runs[0].ID != run.ID || history.Runs[0].Status != "completed" {
		t.Fatal("the original Run did not complete after approval")
	}
	second.Close()
	select {
	case <-done:
		if backendErr != nil {
			t.Fatal(backendErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("idle backend stayed open after the desktop closed")
	}
}

func TestDesktopVersionMismatchDefersHandoffUntilActiveRunFinishes(t *testing.T) {
	const address = "127.0.0.1:0"
	dir := t.TempDir()

	prevVersion := host.DesktopVersion
	t.Cleanup(func() { host.DesktopVersion = prevVersion })
	host.DesktopVersion = "0.2.0"

	ready, report := io.Pipe()
	defer ready.Close()
	done := make(chan struct{})
	var backendErr error
	go func() {
		defer close(done)
		defer report.Close()
		backendErr = host.ServeDesktop(t.Context(), dir, address, "", report)
	}()
	t.Cleanup(func() { <-done })

	var startup struct{ Error string }
	if err := json.NewDecoder(ready).Decode(&startup); err != nil || startup.Error != "" {
		t.Fatalf("start desktop backend: %v %s", err, startup.Error)
	}
	first, err := host.ConnectDesktop(dir, address, "", false)
	if err != nil {
		t.Fatal(err)
	}
	pair, err := url.Parse(first.PairURL)
	if err != nil {
		t.Fatal(err)
	}
	token, err := url.ParseQuery(pair.Fragment)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, s: &httpapi.Server{URL: first.URL, Token: token.Get("token")}, root: t.TempDir()}
	f.request("POST", "/provider-candidates/lever.codex/codex", nil, 200, nil)
	chat := f.chat(f.agent("codex"))
	run := f.send(chat.ID, "main", "", "[approval]")
	var overview model.Overview
	deadline := time.Now().Add(10 * time.Second)
	for len(overview.Requests) == 0 && time.Now().Before(deadline) {
		f.request("GET", "/overview", nil, 200, &overview)
		time.Sleep(20 * time.Millisecond)
	}
	if len(overview.Requests) != 1 {
		t.Fatalf("expected pending approval, got %+v", overview.Requests)
	}
	requestID := overview.Requests[0].ID

	// Close the 0.2.0 desktop window and reconnect as a 0.3.0 shell while run is active.
	first.Close()
	host.DesktopVersion = "0.3.0"
	reattached, err := host.ConnectDesktop(dir, address, "", false)
	if err != nil {
		t.Fatalf("ConnectDesktop while busy: %v", err)
	}
	defer reattached.Close()
	if reattached.Version != "0.2.0" {
		t.Fatalf("expected busy handoff to keep running 0.2.0 backend, got %q", reattached.Version)
	}

	// Finish the active run on the preserved backend, then close the window so it drains cleanly.
	f.request("POST", "/requests/"+requestID+"/answer", model.Answer{Allow: true}, 200, nil)
	var history model.SessionRuns
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		f.request("GET", "/sessions/"+run.SessionID+"/runs", nil, 200, &history)
		if len(history.Runs) == 1 && history.Runs[0].ID == run.ID && history.Runs[0].Status == "completed" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(history.Runs) != 1 || history.Runs[0].ID != run.ID || history.Runs[0].Status != "completed" {
		t.Fatalf("expected active run to complete on preserved backend, got %+v", history.Runs)
	}
	reattached.Close()

	select {
	case <-done:
		if backendErr != nil {
			t.Fatal(backendErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("drained backend did not exit after active run completed and window closed")
	}
}

func TestDesktopPrepareRestartSuspendsAndAutoResumesAcrossProviders(t *testing.T) {
	const address = "127.0.0.1:0"
	dir := t.TempDir()
	root := t.TempDir()

	startBackend := func(ctx context.Context, version string) (<-chan error, func()) {
		host.DesktopVersion = version
		ready, report := io.Pipe()
		done := make(chan error, 1)
		go func() {
			defer report.Close()
			done <- host.ServeDesktop(ctx, dir, address, "", report)
		}()
		var startup struct{ Error string }
		if err := json.NewDecoder(ready).Decode(&startup); err != nil || startup.Error != "" {
			t.Fatalf("start desktop backend %s: %v %s", version, err, startup.Error)
		}
		_ = ready.Close()
		return done, func() {
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("backend %s exited with error: %v", version, err)
				}
			case <-time.After(5 * time.Second):
				t.Errorf("backend %s did not exit", version)
			}
		}
	}

	prevVersion := host.DesktopVersion
	t.Cleanup(func() { host.DesktopVersion = prevVersion })

	oldDone, _ := startBackend(t.Context(), "0.2.0")
	first, err := host.ConnectDesktop(dir, address, "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()

	clientFor := func(d *host.Desktop) *fixture {
		pair, err := url.Parse(d.PairURL)
		if err != nil {
			t.Fatal(err)
		}
		q, err := url.ParseQuery(pair.Fragment)
		if err != nil {
			t.Fatal(err)
		}
		return &fixture{t: t, s: &httpapi.Server{URL: d.URL, Token: q.Get("token")}, root: root}
	}
	f1 := clientFor(first)
	for _, id := range []string{"codex", "claude", "antigravity", "pi"} {
		f1.request("POST", "/provider-candidates/lever."+id+"/"+id, nil, 200, nil)
	}

	waitRunReady := func(fx *fixture, id string, check func(model.Run) bool) model.Run {
		t.Helper()
		var r model.Run
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			fx.request("GET", "/runs/"+id, nil, 200, &r)
			if check(r) {
				return r
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("run %s did not reach expected state: %+v", id, r)
		return r
	}

	// Verify aborted relaunch rollback: prepare-restart -> cancel-restart immediately resumes in place.
	rollbackChat := f1.chat(f1.agent("codex"))
	rollbackRun := f1.send(rollbackChat.ID, "main", "", "[pausable] Aborted restart rollback")
	waitRunReady(f1, rollbackRun.ID, func(r model.Run) bool { return r.CanPause && hasPauseTestOutput(r, "Partial reply before the pause") })
	f1.request("POST", "/desktop/prepare-restart", map[string]any{}, 200, nil)
	if busy, err := store.DesktopRestartBusy(dir); err != nil || busy {
		t.Fatalf("expected DesktopRestartBusy=false after prepare-restart, got busy=%v err=%v", busy, err)
	}
	f1.request("POST", "/desktop/cancel-restart", map[string]any{}, 200, nil)
	rollbackDone := waitRunReady(f1, rollbackRun.ID, func(r model.Run) bool { return r.Status == "completed" })
	if !hasPauseTestOutput(rollbackDone, "Continued from the saved native turn") {
		t.Fatalf("cancel-restart did not resume paused turn: %+v", rollbackDone.Items)
	}

	// 1. Codex pausable turn + queued follow-up message behind it.
	codexChat := f1.chat(f1.agent("codex"))
	codexRun := f1.send(codexChat.ID, "main", "", "[pausable] Codex work across update")
	var queuedFollow model.Run
	f1.request("POST", "/messages", model.SendInput{
		CommandID: app.ID(), ChatID: codexChat.ID, Operation: "main", Delivery: "queue", Text: "Queued follow-up after update",
	}, 200, &queuedFollow)

	// 2. Claude pausable turn.
	claudeChat := f1.chat(f1.agent("claude"))
	claudeRun := f1.send(claudeChat.ID, "main", "", "[pausable] Claude work across update")

	// 3. Antigravity (ACP) turn with partial streamed output.
	agyChat := f1.chat(f1.acpAgent(model.Provider{ID: "antigravity", Name: "Antigravity"}))
	agyRun := f1.send(agyChat.ID, "main", "", "[hang] Antigravity work across update")

	// 4. Pi turn (non-pausable runtime) with partial streamed output.
	piChat := f1.chat(f1.piAgent())
	piRun := f1.send(piChat.ID, "main", "", "[partial-hang] Pi work across update")

	waitRunReady(f1, codexRun.ID, func(r model.Run) bool { return r.CanPause && hasPauseTestOutput(r, "Partial reply before the pause") })
	waitRunReady(f1, claudeRun.ID, func(r model.Run) bool { return r.CanPause && hasPauseTestOutput(r, "Partial reply before the pause") })
	waitRunReady(f1, agyRun.ID, func(r model.Run) bool { return hasRunText(r, "ACP waiting") })
	waitRunReady(f1, piRun.ID, func(r model.Run) bool { return hasPauseTestOutput(r, "Partial reply before stop") })

	// 5. Unbound zero-item turn still starting when suspend triggers.
	slowScope := filepath.Join(root, "slow-native-binding")
	if err := os.MkdirAll(slowScope, 0700); err != nil {
		t.Fatal(err)
	}
	slowAgent := model.Agent{
		Name: "Slow Codex",
		Profile: model.Profile{
			Provider: "codex", Permission: "ask",
			Scope: model.Scope{Roots: []model.Root{{ID: "root", Path: slowScope}}, PrimaryRootID: "root"},
			Skills: []string{}, Delegations: []model.DelegationRule{},
		},
	}
	f1.request("POST", "/agents", slowAgent, 200, &slowAgent)
	slowChat := f1.chat(slowAgent)
	unboundRun := f1.send(slowChat.ID, "main", "", "Zero-item unbound prompt across update")

	if busy, err := store.DesktopRestartBusy(dir); err != nil || !busy {
		t.Fatalf("expected DesktopRestartBusy=true before prepare-restart, got busy=%v err=%v", busy, err)
	}

	// One-click suspend for restart.
	f1.request("POST", "/desktop/prepare-restart", map[string]any{}, 200, nil)
	if busy, err := store.DesktopRestartBusy(dir); err != nil || busy {
		t.Fatalf("expected DesktopRestartBusy=false after prepare-restart, got busy=%v err=%v", busy, err)
	}

	// Simulate desktop relaunch into 0.3.0: old window closes, old backend exits, new 0.3.0 backend starts.
	first.Close()
	select {
	case err := <-oldDone:
		if err != nil {
			t.Fatalf("old backend exited with error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("suspended 0.2.0 backend did not exit after window closed")
	}

	_, waitNew := startBackend(t.Context(), "0.3.0")
	second, err := host.ConnectDesktop(dir, address, "", false)
	if err != nil {
		t.Fatalf("attach 0.3.0 backend: %v", err)
	}
	f2 := clientFor(second)

	// Verify all five active turns + the queued follow-up automatically resume and complete on 0.3.0!
	codexDone := waitRunReady(f2, codexRun.ID, func(r model.Run) bool { return r.Status == "completed" })
	if !hasPauseTestOutput(codexDone, "Partial reply before the pause") || !hasPauseTestOutput(codexDone, "Continued from the saved native turn") {
		t.Fatalf("Codex did not preserve partial + continued output across update: %+v", codexDone.Items)
	}
	waitRunReady(f2, queuedFollow.ID, func(r model.Run) bool { return r.Status == "completed" })

	claudeDone := waitRunReady(f2, claudeRun.ID, func(r model.Run) bool { return r.Status == "completed" })
	if !hasPauseTestOutput(claudeDone, "Partial reply before the pause") || !hasPauseTestOutput(claudeDone, "Continued from the saved native turn") {
		t.Fatalf("Claude did not preserve partial + continued output across update: %+v", claudeDone.Items)
	}

	agyDone := waitRunReady(f2, agyRun.ID, func(r model.Run) bool { return r.Status == "completed" })
	if !hasRunText(agyDone, "ACP waiting") || len(agyDone.Items) < 2 {
		t.Fatalf("Antigravity did not continue in place across update: %+v", agyDone.Items)
	}

	piDone := waitRunReady(f2, piRun.ID, func(r model.Run) bool { return r.Status == "completed" })
	if !hasPauseTestOutput(piDone, "Partial reply before stop") || len(piDone.Items) < 2 {
		t.Fatalf("Pi did not continue in place across update: %+v", piDone.Items)
	}

	unboundDone := waitRunReady(f2, unboundRun.ID, func(r model.Run) bool { return r.Status == "completed" })
	if unboundDone.Handoff || len(unboundDone.Items) == 0 {
		t.Fatalf("unbound zero-item run did not restart cleanly in place: %+v", unboundDone)
	}

	second.Close()
	waitNew()
}
