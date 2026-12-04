package main

import (
	"bytes"
	"image/png"
	"path/filepath"
	"runtime"
	"testing"

	"lever/internal/model"
)

func TestTrayPreferencesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	def := loadTrayPreferences(dir)
	if def.StatusTextMode != trayStatusTextIcon {
		t.Fatalf("default statusTextMode = %q, want %q", def.StatusTextMode, trayStatusTextIcon)
	}
	want := TrayPreferences{
		Enabled:        true,
		CloseToTray:    true,
		HideDockClosed: runtime.GOOS == "darwin",
		StatusTextMode: trayStatusTextCounts,
		GlobalShortcut: "Alt+Space",
	}
	if runtime.GOOS != "darwin" {
		want.StatusTextMode = trayStatusTextIcon
	}
	if err := saveTrayPreferences(dir, want); err != nil {
		t.Fatalf("saveTrayPreferences: %v", err)
	}
	got := loadTrayPreferences(dir)
	if got != want {
		t.Fatalf("loaded = %+v, want %+v", got, want)
	}

	// Disabling tray automatically disables closeToTray and hideDockClosed.
	disabled := normalizeTrayPreferences(TrayPreferences{
		Enabled:        false,
		CloseToTray:    true,
		HideDockClosed: true,
		StatusTextMode: "invalid",
	})
	if disabled.CloseToTray || disabled.HideDockClosed || disabled.StatusTextMode != trayStatusTextIcon {
		t.Fatalf("normalize disabled = %+v", disabled)
	}
	if filepath.Join(dir, trayPrefsFile) == "" {
		t.Fatal("unexpected empty path")
	}
}

func TestTrayIconRendering(t *testing.T) {
	idlePNG, idleTpl := renderTrayIconPNG(trayIconIdle, false)
	if !idleTpl {
		t.Fatal("idle icon must be a template image")
	}
	img, err := png.Decode(bytes.NewReader(idlePNG))
	if err != nil {
		t.Fatalf("decode idle png: %v", err)
	}
	if img.Bounds().Dx() != 36 || img.Bounds().Dy() != 36 {
		t.Fatalf("bounds = %v, want 36x36", img.Bounds())
	}

	attnPNG, attnTpl := renderTrayIconPNG(trayIconAttention, true)
	if attnTpl {
		t.Fatal("attention icon with colored dot must not be template")
	}
	attnImg, err := png.Decode(bytes.NewReader(attnPNG))
	if err != nil {
		t.Fatalf("decode attention png: %v", err)
	}
	// Verify the amber status dot pixel around (29, 8) is orange.
	r, g, b, a := attnImg.At(29, 8).RGBA()
	if a == 0 || r <= b || g <= b {
		t.Fatalf("expected warm orange attention dot at (29,8), got rgba=(%d,%d,%d,%d)", r>>8, g>>8, b>>8, a>>8)
	}
}

func TestFormatTrayTitle(t *testing.T) {
	s := TrayStatusSummary{
		PendingCount:       2,
		RunningCount:       3,
		UnreadCount:        1,
		LowestQuotaPercent: 42,
		TodayCostUSD:       1.35,
		TodayTokens:        125000,
	}
	if got := formatTrayTitle(trayStatusTextIcon, s); got != "" {
		t.Fatalf("icon mode = %q, want empty", got)
	}
	if got := formatTrayTitle(trayStatusTextCounts, s); got != " 2·3" {
		t.Fatalf("counts mode = %q, want %q", got, " 2·3")
	}
	if got := formatTrayTitle(trayStatusTextQuota, s); got != " 42%" {
		t.Fatalf("quota mode = %q, want %q", got, " 42%")
	}
	if got := formatTrayTitle(trayStatusTextToday, s); got != " $1.35" {
		t.Fatalf("today mode = %q, want %q", got, " $1.35")
	}
	s.TodayCostUSD = 0
	if got := formatTrayTitle(trayStatusTextToday, s); got != " 125K" {
		t.Fatalf("today tokens fallback = %q, want %q", got, " 125K")
	}
}

func TestTrayPanelURL(t *testing.T) {
	if got := trayPanelURL("http://127.0.0.1:4778", "http://127.0.0.1:4778/#token=secret123"); got != "http://127.0.0.1:4778/tray#token=secret123" {
		t.Fatalf("trayPanelURL = %q", got)
	}
	if got := trayPanelURL("http://127.0.0.1:4778/", "http://127.0.0.1:4778"); got != "http://127.0.0.1:4778/tray" {
		t.Fatalf("trayPanelURL without token = %q", got)
	}
}

func TestTrayMonitorOverviewAndEvents(t *testing.T) {
	var summaries []TrayStatusSummary
	var notices []trayNotice
	mon := newTrayMonitor("http://127.0.0.1:4778", "http://127.0.0.1:4778/#token=tok", trayStatusTextIcon, func(s TrayStatusSummary) {
		summaries = append(summaries, s)
	}, func(n trayNotice) {
		notices = append(notices, n)
	})

	mon.applyOverview(model.Overview{
		Agents: []model.Agent{{ID: "a1", Name: "Builder"}},
		Conversations: []model.Conversation{
			{ID: "s1", ChatID: "c1", AgentID: "a1", Kind: "topic", UnreadSequence: 5, ReadSequence: 2},
			{ID: "s2", ChatID: "c1", AgentID: "a1", Kind: "topic", BackgroundOnly: true, UnreadSequence: 9, ReadSequence: 0},
		},
		Runs: []model.Run{
			{ID: "r1", SessionID: "s1", ChatID: "c1", AgentID: "a1", Status: "running"},
		},
		Requests: []model.Request{
			{ID: "req1", RunID: "r1", SessionID: "s1", ChatID: "c1", Kind: "approval", Status: "pending"},
		},
	})
	if len(summaries) != 1 {
		t.Fatalf("summaries len = %d, want 1", len(summaries))
	}
	got := summaries[0]
	if got.PendingCount != 1 || got.RunningCount != 1 || got.UnreadCount != 1 {
		t.Fatalf("initial summary = %+v, want pending=1 running=1 unread=1", got)
	}
	if len(notices) != 0 {
		t.Fatalf("initial overview should not emit notices, got %d", len(notices))
	}

	// Progress events must be ignored completely.
	if _, changed, notice := mon.applyEvent(model.Event{Type: "progress"}); changed || notice != nil {
		t.Fatal("progress event must be ignored")
	}

	// New pending approval emits both updated summary and background notice.
	summary, changed, notice := mon.applyEvent(model.Event{
		Type: "request",
		Conversation: &model.Conversation{
			ID: "s3", ChatID: "c1", AgentID: "a1", Kind: "topic",
		},
		Request: &model.Request{
			ID: "req2", RunID: "r2", SessionID: "s3", ChatID: "c1", Kind: "approval", Status: "pending",
		},
	})
	if !changed || summary.PendingCount != 2 {
		t.Fatalf("after req2: changed=%v summary=%+v", changed, summary)
	}
	if notice == nil || notice.ID != "req2" || notice.Kind != "approval" || notice.AgentName != "Builder" {
		t.Fatalf("unexpected notice = %+v", notice)
	}

	// Answering req1 reduces pending count.
	summary, changed, _ = mon.applyEvent(model.Event{
		Type:    "request",
		Request: &model.Request{ID: "req1", Status: "answered"},
	})
	if !changed || summary.PendingCount != 1 {
		t.Fatalf("after answer req1: changed=%v summary=%+v", changed, summary)
	}

	// Marking s1 read clears unread count.
	summary, changed, _ = mon.applyEvent(model.Event{
		Type:         "read",
		SessionID:    "s1",
		ReadSequence: 5,
	})
	if !changed || summary.UnreadCount != 0 {
		t.Fatalf("after read s1: changed=%v summary=%+v", changed, summary)
	}
}
