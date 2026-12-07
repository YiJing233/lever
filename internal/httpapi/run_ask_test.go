package httpapi_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lever/internal/app"
	"lever/internal/cli"
	"lever/internal/model"
)

func TestAgentCLIRunAsk(t *testing.T) {
	f := newFixture(t)
	f.startLocalCLI()
	agent := f.agent("pi")
	chat := f.chat(agent)

	sent := f.send(chat.ID, "main", "", "[pi-question]")
	activeRun := f.wait(sent.ID, "waiting_user")
	defer func() {
		f.request("POST", "/runs/"+activeRun.ID+"/stop", nil, 200, nil)
		f.wait(activeRun.ID, "interrupted")
	}()

	rawToken, err := os.ReadFile(filepath.Join(f.root, "pi-execution-token"))
	token := strings.TrimSpace(string(rawToken))
	if err != nil || token == "" {
		t.Fatalf("Pi runtime did not receive execution token: %v", err)
	}

	t.Setenv("LEVER_AGENT_URL", f.s.URL+"/agent-cli")
	t.Setenv("LEVER_EXECUTION_TOKEN", token)

	pendingQuestions := func() []model.Request {
		var overview model.Overview
		f.request("GET", "/overview", nil, 200, &overview)
		var out []model.Request
		for _, r := range overview.Requests {
			if r.RunID == activeRun.ID && r.Kind == "question" && r.Status == "pending" {
				out = append(out, r)
			}
		}
		return out
	}

	// 1. Secret input with action URL + --write-file saves 0600 file and redacts persisted SQLite answer.
	type cliOutcome struct {
		stdout string
		stderr string
		err    error
	}
	done := make(chan cliOutcome, 1)
	go func() {
		var out, errOut bytes.Buffer
		err := runLeverCLI(t, f.a.Store.Dir, []string{
			"ask", "Paste the Google authorization code",
			"--title", "Google sign-in",
			"--body", "Select all scopes before copying the code.",
			"--url", "https://accounts.google.com/o/oauth2/v2/auth?scope=openid",
			"--url-label", "Open sign-in page",
			"--placeholder", "4/0A...",
			"--secret",
			"--write-file",
		}, &out, &errOut)
		done <- cliOutcome{stdout: strings.TrimSpace(out.String()), stderr: errOut.String(), err: err}
	}()

	var askReq model.Request
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, r := range pendingQuestions() {
			if r.Title == "Google sign-in" {
				askReq = r
				break
			}
		}
		if askReq.ID != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if askReq.ID == "" {
		t.Fatal("timed out waiting for pending lever ask question request")
	}
	if len(askReq.Questions) != 1 {
		t.Fatalf("expected 1 question, got %+v", askReq.Questions)
	}
	q := askReq.Questions[0]
	if !q.Secret || q.ActionURL != "https://accounts.google.com/o/oauth2/v2/auth?scope=openid" || q.ActionLabel != "Open sign-in page" || q.Placeholder != "4/0A..." {
		t.Fatalf("unexpected question metadata: %+v", q)
	}
	if !askReq.NoTimeout || askReq.ExpiresAt != "" {
		t.Fatalf("expected default no-timeout for agent lever ask, got noTimeout=%v expiresAt=%q", askReq.NoTimeout, askReq.ExpiresAt)
	}

	rawSecret := "super-secret-oauth-code-12345"
	if err := f.a.Answer(t.Context(), askReq.ID, model.Answer{
		Allow:   true,
		Answers: map[string][]string{q.ID: {rawSecret}},
	}); err != nil {
		t.Fatalf("Answer failed: %v", err)
	}

	res := <-done
	if res.err != nil {
		t.Fatalf("lever ask failed: %v (stderr=%s)", res.err, res.stderr)
	}
	secretPath := res.stdout
	if strings.Contains(secretPath, rawSecret) {
		t.Fatalf("--write-file stdout leaked raw secret: %q", secretPath)
	}
	wantPrefix := filepath.Join(f.a.Store.Dir, "sessions", activeRun.SessionID, "secrets") + string(filepath.Separator)
	if !strings.HasPrefix(secretPath, wantPrefix) {
		t.Fatalf("secret file path = %q, want prefix %q", secretPath, wantPrefix)
	}
	info, err := os.Stat(secretPath)
	if err != nil {
		t.Fatalf("stat secret file: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("secret file mode = %o, want 0600", mode)
	}
	data, err := os.ReadFile(secretPath)
	if err != nil || string(data) != rawSecret {
		t.Fatalf("secret file contents = %q (%v), want %q", string(data), err, rawSecret)
	}

	// Verify raw secret is redacted from persisted request row and SSE events.
	var storedJSON string
	if err := f.a.Store.DB.QueryRow("SELECT data FROM requests WHERE id=?", askReq.ID).Scan(&storedJSON); err != nil {
		t.Fatalf("query stored request: %v", err)
	}
	if strings.Contains(storedJSON, rawSecret) {
		t.Fatalf("persisted request leaked raw secret: %s", storedJSON)
	}
	var storedReq model.Request
	if err := json.Unmarshal([]byte(storedJSON), &storedReq); err != nil {
		t.Fatalf("unmarshal stored request: %v", err)
	}
	if got := storedReq.Answer.Answers[q.ID]; len(got) != 1 || got[0] != "[redacted]" {
		t.Fatalf("expected redacted placeholder in stored request, got %+v", got)
	}
	var leakedEvents int
	if err := f.a.Store.DB.QueryRow("SELECT COUNT(*) FROM events WHERE data LIKE ?", "%"+rawSecret+"%").Scan(&leakedEvents); err != nil {
		t.Fatalf("query events: %v", err)
	}
	if leakedEvents != 0 {
		t.Fatalf("events table leaked raw secret in %d row(s)", leakedEvents)
	}
	// Answering an already-answered secret request again must return conflict.
	if err := f.a.Answer(t.Context(), askReq.ID, model.Answer{
		Allow:   true,
		Answers: map[string][]string{q.ID: {rawSecret}},
	}); err == nil {
		t.Fatal("expected conflict on duplicate secret answer")
	}

	// 2. Reject unsafe action URLs (javascript:, file:, embedded credentials).
	for _, badURL := range []string{"javascript:alert(1)", "file:///etc/passwd", "https://user:pass@example.com/auth"} {
		var out, errOut bytes.Buffer
		err := runLeverCLI(t, f.a.Store.Dir, []string{"ask", "Sign in", "--url", badURL}, &out, &errOut)
		if err == nil {
			t.Fatalf("expected unsafe url %q to be rejected", badURL)
		}
	}

	// 3. --confirm mode with dismiss exits with code 1.
	dismissDone := make(chan error, 1)
	go func() {
		var out, errOut bytes.Buffer
		dismissDone <- runLeverCLI(t, f.a.Store.Dir, []string{
			"ask", "Finish browser sign-in",
			"--title", "Browser sign-in",
			"--confirm", "--confirm-label", "Signed in",
			"--json",
		}, &out, &errOut)
	}()
	var confirmReq model.Request
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, r := range pendingQuestions() {
			if r.Title == "Browser sign-in" {
				confirmReq = r
				break
			}
		}
		if confirmReq.ID != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if confirmReq.ID == "" || len(confirmReq.Questions[0].Options) != 1 || confirmReq.Questions[0].Options[0].Label != "Signed in" {
		t.Fatalf("unexpected confirm request: %+v", confirmReq)
	}
	if err := f.a.Answer(t.Context(), confirmReq.ID, model.Answer{Allow: false}); err != nil {
		t.Fatalf("dismiss Answer failed: %v", err)
	}
	if err := <-dismissDone; cli.ExitCode(err) != 1 {
		t.Fatalf("expected exit code 1 on dismiss, got err=%v code=%d", err, cli.ExitCode(err))
	}

	// 4. --timeout expiry returns exit code 3.
	var expOut, expErr bytes.Buffer
	err = runLeverCLI(t, f.a.Store.Dir, []string{"ask", "Quick code?", "--timeout", "1s"}, &expOut, &expErr)
	var ee *cli.ExitError
	if !errors.As(err, &ee) || ee.Code != 3 {
		t.Fatalf("expected exit code 3 on timeout, got %v (stderr=%s)", err, expErr.String())
	}

	var _ app.RunAskResult
}

func runLeverCLI(t *testing.T, dataDir string, args []string, out, errOut *bytes.Buffer) error {
	t.Helper()
	handled, err := cli.RunWithInput(args, dataDir, strings.NewReader(""), out, errOut)
	if !handled {
		t.Fatalf("expected CLI command %v to be handled", args)
	}
	return err
}
