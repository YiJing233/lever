//go:build !windows

package terminal

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func waitForCondition(t *testing.T, timeout time.Duration, check func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestStartCommandRunsToExitWithoutViewerAndExpiresAfterExit(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "done")
	released := make(chan struct{})
	m := &Manager{grace: 80 * time.Millisecond}
	defer m.Close()

	key := Key{Agent: "a", Worktree: "w", ID: "setup-1"}
	started, err := m.StartCommand(key, "sleep 0.22; printf ok > done", dir, func() {
		close(released)
	})
	if err != nil || !started {
		t.Fatalf("StartCommand: started=%v err=%v", started, err)
	}

	// Wait longer than reconnectGrace with no viewer attached.
	time.Sleep(130 * time.Millisecond)
	m.mu.Lock()
	_, stillPresent := m.sessions[key]
	m.mu.Unlock()
	if !stillPresent {
		t.Fatal("StartCommand session was terminated before finishing")
	}

	select {
	case <-released:
	case <-time.After(3 * time.Second):
		t.Fatal("StartCommand did not finish and release scope lease")
	}
	data, err := os.ReadFile(marker)
	if err != nil || string(data) != "ok" {
		t.Fatalf("marker = %q (%v), want ok", data, err)
	}

	// Once exited with no viewer attached, the session must be reclaimed after grace.
	waitForCondition(t, 2*time.Second, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.sessions[key] == nil
	}, "exited setup session eviction")
}

func TestStartCommandSurvivesDetachWhileRunning(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "done")
	released := make(chan struct{})
	m := &Manager{grace: 80 * time.Millisecond}
	defer m.Close()

	key := Key{Agent: "a", Worktree: "w", ID: "setup-2"}
	if started, err := m.StartCommand(key, "sleep 0.22; printf ok > done", dir, func() {
		close(released)
	}); err != nil || !started {
		t.Fatalf("StartCommand: started=%v err=%v", started, err)
	}

	sess, viewer, _, err := m.Attach(key, dir, 80, 24, false, nil)
	if err != nil || sess == nil {
		t.Fatalf("Attach: sess=%v err=%v", sess, err)
	}
	m.Detach(key, sess, viewer)

	select {
	case <-released:
	case <-time.After(3 * time.Second):
		t.Fatal("detached setup command did not finish")
	}
	data, err := os.ReadFile(marker)
	if err != nil || string(data) != "ok" {
		t.Fatalf("marker = %q (%v), want ok", data, err)
	}

	waitForCondition(t, 2*time.Second, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.sessions[key] == nil
	}, "detached exited setup session eviction")
}

func TestStartProcessStillExpiresWithoutViewer(t *testing.T) {
	dir := t.TempDir()
	m := &Manager{grace: 60 * time.Millisecond}
	defer m.Close()

	key := Key{Provider: "p", ID: "login-1"}
	cmd := exec.Command("/bin/sh", "-c", "sleep 5")
	if started, err := m.StartProcess(key, cmd, dir, nil); err != nil || !started {
		t.Fatalf("StartProcess: started=%v err=%v", started, err)
	}

	waitForCondition(t, 2*time.Second, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.sessions[key] == nil
	}, "unwatched StartProcess eviction")
}

func readUntilText(t *testing.T, s *Session, v *Viewer, marker string) (string, int64, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var buf strings.Builder
	var lastSeq = v.StartSeq
	var sawResync bool
	for {
		frame, ready, resync := s.Next(ctx, v)
		if resync {
			sawResync = true
			buf.Reset()
			lastSeq = v.StartSeq
			continue
		}
		if ready {
			continue
		}
		if frame == nil {
			t.Fatalf("stream ended before %q (got %q)", marker, buf.String())
		}
		lastSeq = frame.Seq
		buf.Write(frame.Data)
		if strings.Contains(buf.String(), marker) {
			return buf.String(), lastSeq, sawResync
		}
	}
}

func TestMultiViewerAttachBroadcastAndSameClientReplacement(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("HISTFILE", "/dev/null")
	dir := t.TempDir()
	m := &Manager{grace: 80 * time.Millisecond, shellIdle: 2 * time.Second}
	defer m.Close()

	key := Key{Agent: "agent-1", Conversation: "sess-1", ID: "term-1"}
	s1, v1, started, err := m.AttachWithOptions(key, dir, 100, 30, AttachOptions{
		Start: true, ClientID: "desk-1", ClientType: "desktop", Mode: "control",
	}, nil)
	if err != nil || !started || s1 == nil {
		t.Fatalf("first attach: s=%v started=%v err=%v", s1, started, err)
	}
	defer m.Detach(key, s1, v1)

	// Second distinct client attaches concurrently in observe mode (no ErrBusy).
	s2, v2, started2, err := m.AttachWithOptions(key, dir, 50, 20, AttachOptions{
		Start: false, ClientID: "mob-1", ClientType: "mobile", Mode: "observe",
	}, nil)
	if err != nil || started2 || s2 != s1 {
		t.Fatalf("second attach: s=%v started=%v err=%v", s2, started2, err)
	}
	defer m.Detach(key, s2, v2)

	if got := s1.ViewerCount(); got != 2 {
		t.Fatalf("ViewerCount = %d, want 2", got)
	}
	// Observer input is ignored without disconnecting; desktop input reaches both.
	if !s1.Input(t.Context(), v2, []byte("echo SHOULD_NOT_RUN\r")) {
		t.Fatal("observer Input returned false")
	}
	if !s1.Input(t.Context(), v1, []byte("printf 'MULTI_OK\\n'\r")) {
		t.Fatal("controller Input returned false")
	}
	out1, _, _ := readUntilText(t, s1, v1, "MULTI_OK")
	out2, _, _ := readUntilText(t, s1, v2, "MULTI_OK")
	if strings.Contains(out1, "SHOULD_NOT_RUN") || strings.Contains(out2, "SHOULD_NOT_RUN") {
		t.Fatalf("observer input leaked into PTY: out1=%q out2=%q", out1, out2)
	}

	// Reattaching with the same clientId seamlessly replaces the previous viewer.
	s3, v3, _, err := m.AttachWithOptions(key, dir, 100, 30, AttachOptions{
		Start: false, ClientID: "desk-1", ClientType: "desktop", Mode: "control",
	}, nil)
	if err != nil || s3 != s1 {
		t.Fatalf("same-client replacement failed: s=%v err=%v", s3, err)
	}
	defer m.Detach(key, s3, v3)

	select {
	case <-v1.Kicked():
	default:
		t.Fatal("previous viewer with same clientId was not kicked")
	}
	if got := s1.ViewerCount(); got != 2 {
		t.Fatalf("ViewerCount after replacement = %d, want 2", got)
	}
}

func TestSlowViewerDoesNotStallPTYAndTriggersResync(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("HISTFILE", "/dev/null")
	dir := t.TempDir()
	m := &Manager{grace: 80 * time.Millisecond, shellIdle: 2 * time.Second}
	defer m.Close()

	key := Key{Agent: "agent-1", ID: "term-flood"}
	s, slow, _, err := m.AttachWithOptions(key, dir, 80, 24, AttachOptions{
		Start: true, ClientID: "slow", Mode: "observe",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Detach(key, s, slow)

	_, fast, _, err := m.AttachWithOptions(key, dir, 80, 24, AttachOptions{
		Start: false, ClientID: "fast", Mode: "control",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Detach(key, s, fast)

	// Disable echo so command echoes don't prematurely match markers.
	if !s.Input(t.Context(), fast, []byte("stty -echo; printf 'INIT_' && printf 'OK\\n'\r")) {
		t.Fatal("init Input failed")
	}
	readUntilText(t, s, fast, "INIT_OK")

	// Flood > 2.5 MiB while slow viewer never reads; PTY must finish without hanging.
	cmd := "python3 -c \"import sys; sys.stdout.write('A'*2600000 + '\\nFLOOD_' + 'DONE\\n'); sys.stdout.flush()\" 2>/dev/null || (yes AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA | head -n 45000; printf '\\nFLOOD_' && printf 'DONE\\n')\r"
	if !s.Input(t.Context(), fast, []byte(cmd)) {
		t.Fatal("fast Input failed")
	}
	readUntilText(t, s, fast, "FLOOD_DONE")

	// Now slow viewer reads and must receive a resync followed by FLOOD_DONE.
	_, _, sawResync := readUntilText(t, s, slow, "FLOOD_DONE")
	if !sawResync {
		t.Fatal("expected slow viewer to trigger resync after ring overflow")
	}
}

func TestIncrementalResumeAfterSeq(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("HISTFILE", "/dev/null")
	dir := t.TempDir()
	m := &Manager{grace: 80 * time.Millisecond, shellIdle: 2 * time.Second}
	defer m.Close()

	key := Key{Agent: "agent-1", ID: "term-inc"}
	s, v1, _, err := m.AttachWithOptions(key, dir, 80, 24, AttachOptions{
		Start: true, ClientID: "c1", Mode: "control",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Input(t.Context(), v1, []byte("stty -echo; printf 'FIRST_' && printf 'PART\\n'\r")) {
		t.Fatal("Input failed")
	}
	_, lastSeq, _ := readUntilText(t, s, v1, "FIRST_PART")
	gen := v1.Generation
	// Trigger background output while detached.
	if !s.Input(t.Context(), v1, []byte("(sleep 0.12; printf 'SECOND_' && printf 'PART\\n') &\r")) {
		t.Fatal("Input failed")
	}
	m.Detach(key, s, v1)
	time.Sleep(300 * time.Millisecond)

	s2, v2, started, err := m.AttachWithOptions(key, dir, 80, 24, AttachOptions{
		Start: false, ClientID: "c1", Mode: "control", AfterSeq: lastSeq, Generation: gen,
	}, nil)
	if err != nil || started || s2 != s {
		t.Fatalf("incremental attach failed: s=%v started=%v err=%v", s2, started, err)
	}
	defer m.Detach(key, s2, v2)
	if !v2.Incremental {
		t.Fatal("expected Incremental=true on valid AfterSeq/Generation")
	}
	out, _, _ := readUntilText(t, s2, v2, "SECOND_PART")
	if strings.Contains(out, "FIRST_PART") {
		t.Fatalf("incremental replay re-sent pre-cursor output: %q", out)
	}
}

func TestMobileControlRestoresDesktopSizeOnDetach(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("HISTFILE", "/dev/null")
	dir := t.TempDir()
	m := &Manager{grace: 80 * time.Millisecond, shellIdle: 2 * time.Second}
	defer m.Close()

	key := Key{Agent: "agent-1", ID: "term-size"}
	s, desk, _, err := m.AttachWithOptions(key, dir, 120, 40, AttachOptions{
		Start: true, ClientID: "desk", ClientType: "desktop", Mode: "control",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Detach(key, s, desk)

	_, mob, _, err := m.AttachWithOptions(key, dir, 48, 20, AttachOptions{
		Start: false, ClientID: "mob", ClientType: "mobile", Mode: "control",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !s.ResizeFor(mob, 48, 20) {
		t.Fatal("mobile ResizeFor failed")
	}
	waitForCondition(t, 2*time.Second, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.size == (Size{Cols: 48, Rows: 20})
	}, "mobile resize applied")

	// When mobile detaches, PTY restores desktop's 120x40 dimensions.
	m.Detach(key, s, mob)
	waitForCondition(t, 2*time.Second, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.size == (Size{Cols: 120, Rows: 40})
	}, "desktop size restored after mobile detach")
}

func TestBurstResizeListAndShellIdleTTL(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("HISTFILE", "/dev/null")
	dir := t.TempDir()
	m := &Manager{grace: 60 * time.Millisecond, shellIdle: 300 * time.Millisecond}
	defer m.Close()

	key := Key{Agent: "agent-1", Conversation: "sess-1", ID: "term-list"}
	s, v, _, err := m.AttachWithOptions(key, dir, 80, 24, AttachOptions{
		Start: true, ClientID: "desk", ClientType: "desktop", Mode: "control",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Burst 100 rapid resizes: none should fail and final size must win.
	for i := range 100 {
		if !s.ResizeFor(v, 80+i, 24+(i%10)) {
			t.Fatalf("ResizeFor failed at iteration %d", i)
		}
	}
	waitForCondition(t, 2*time.Second, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.size == (Size{Cols: 179, Rows: 33})
	}, "final coalesced resize")

	list := m.List("agent-1", "sess-1")
	if len(list) != 1 || list[0].ID != "term-list" || list[0].Status != "running" || list[0].ViewerCount != 1 {
		t.Fatalf("unexpected List result: %+v", list)
	}

	// Detach: interactive shell survives past short reconnectGrace (60ms), then
	// expires cleanly after shellIdle (300ms) WITHOUT tombstoning the ID.
	m.Detach(key, s, v)
	time.Sleep(120 * time.Millisecond)
	if len(m.List("agent-1", "sess-1")) != 1 {
		t.Fatal("interactive shell was prematurely killed by short reconnectGrace")
	}
	waitForCondition(t, 3*time.Second, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.sessions[key] == nil
	}, "shell idle expiration")

	// Idle expiration must NOT tombstone the key so a fresh start=1 succeeds.
	s2, v2, started, err := m.AttachWithOptions(key, dir, 80, 24, AttachOptions{Start: true}, nil)
	if err != nil || !started || s2 == nil {
		t.Fatalf("restarting after idle expiration should succeed, got s=%v started=%v err=%v", s2, started, err)
	}
	m.Detach(key, s2, v2)
}

func TestEnvironmentStripsMultiplexerVars(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"TMUX=/tmp/tmux-1000/default,123,0",
		"TMUX_PANE=%1",
		"ZELLIJ=0",
		"ZELLIJ_SESSION_NAME=foo",
		"ELECTRON_RUN_AS_NODE=1",
		"TERM=dumb",
	}
	env := environment(base)
	for _, entry := range env {
		k, _, _ := strings.Cut(entry, "=")
		switch k {
		case "TMUX", "TMUX_PANE", "ZELLIJ", "ZELLIJ_SESSION_NAME", "ELECTRON_RUN_AS_NODE":
			t.Fatalf("expected %s to be stripped from terminal env", k)
		}
	}
}
