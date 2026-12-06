//go:build !windows

package terminal

import (
	"os"
	"os/exec"
	"path/filepath"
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
