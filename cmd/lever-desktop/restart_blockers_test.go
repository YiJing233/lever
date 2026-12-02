package main

import (
	"strings"
	"testing"
	"time"

	"lever/internal/store"
)

func TestFormatRestartBlocker(t *testing.T) {
	now := time.Date(2026, 12, 2, 6, 32, 0, 0, time.UTC)
	line := formatRestartBlocker(store.DesktopRestartBlocker{
		RunID:     "run-1",
		AgentName: "go/src",
		Status:    "running",
		StartedAt: "2026-12-02T03:52:54Z",
		Input:     "按这个方案实现\n提交一下前后端新MR",
	}, now)
	want := "  - [running] go/src (2h39m6s) 按这个方案实现 提交一下前后端新MR"
	if line != want {
		t.Fatalf("got %q, want %q", line, want)
	}

	longInput := strings.Repeat("a", 80)
	truncated := formatRestartBlocker(store.DesktopRestartBlocker{
		RunID:  "run-2",
		Status: "queued",
		Input:  longInput,
	}, now)
	if !strings.HasPrefix(truncated, "  - [queued] run-2 ") || !strings.HasSuffix(truncated, "…") {
		t.Fatalf("unexpected truncated line: %q", truncated)
	}
}
