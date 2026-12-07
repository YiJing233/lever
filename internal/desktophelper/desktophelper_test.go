package desktophelper

import (
	"bytes"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"lever/internal/model"
	"lever/internal/store"
)

func TestHTMLFileURL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "报告 #100%.HTM")
	if err := os.WriteFile(path, []byte("<p>report</p>"), 0600); err != nil {
		t.Fatal(err)
	}
	link, err := HTMLFileURL(path, "#part%202")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(link)
	if err != nil || parsed.Scheme != "file" || parsed.Host != "" || parsed.RawQuery != "" ||
		parsed.Path != "/"+strings.TrimPrefix(filepath.ToSlash(path), "/") || parsed.Fragment != "part 2" {
		t.Fatalf("unexpected original file URL: %q (%v)", link, err)
	}
	directory := filepath.Join(dir, "folder.html")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"relative.html", "https://example.test/report.html", "/view/runs/id/preview?kind=html&path=page.html", filepath.Join(dir, "missing.html"), directory, filepath.Join(dir, "script.js")} {
		if _, err := HTMLFileURL(invalid, ""); err == nil {
			t.Errorf("accepted non-file target %q", invalid)
		}
	}
	if _, err := HTMLFileURL(path, "https://example.test/"); err == nil {
		t.Error("accepted a second URL instead of a fragment")
	}
}

func TestFormatRestartBlocker(t *testing.T) {
	now := time.Date(2026, 12, 2, 6, 32, 0, 0, time.UTC)
	line := FormatRestartBlocker(store.DesktopRestartBlocker{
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
	truncated := FormatRestartBlocker(store.DesktopRestartBlocker{
		RunID:  "run-2",
		Status: "queued",
		Input:  longInput,
	}, now)
	if !strings.HasPrefix(truncated, "  - [queued] run-2 ") || !strings.HasSuffix(truncated, "…") {
		t.Fatalf("unexpected truncated line: %q", truncated)
	}
}

func TestRenderTrayIconPNG(t *testing.T) {
	for _, visual := range []TrayIconVisual{TrayIconIdle, TrayIconRunning, TrayIconAttention, TrayIconUnread} {
		data, tmpl := RenderTrayIconPNG(visual, true)
		if (visual == TrayIconIdle) != tmpl {
			t.Fatalf("visual=%d tmpl=%v", visual, tmpl)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("decode png visual=%d: %v", visual, err)
		}
		if img.Bounds().Dx() != 36 || img.Bounds().Dy() != 36 {
			t.Fatalf("unexpected bounds %v", img.Bounds())
		}
	}

	// Verify monogram stem ink adapts to light/dark menu bars while status dot keeps color.
	lightPNG, _ := RenderTrayIconPNG(TrayIconRunning, false)
	darkPNG, _ := RenderTrayIconPNG(TrayIconRunning, true)
	lightImg, err := png.Decode(bytes.NewReader(lightPNG))
	if err != nil {
		t.Fatal(err)
	}
	darkImg, err := png.Decode(bytes.NewReader(darkPNG))
	if err != nil {
		t.Fatal(err)
	}
	lr, lg, lb, la := lightImg.At(12, 18).RGBA()
	dr, dg, db, da := darkImg.At(12, 18).RGBA()
	if la != 0xffff || lr != 0 || lg != 0 || lb != 0 {
		t.Fatalf("expected opaque black glyph on light menu bar, got (%d,%d,%d,%d)", lr, lg, lb, la)
	}
	if da != 0xffff || dr != 0xffff || dg != 0xffff || db != 0xffff {
		t.Fatalf("expected opaque white glyph on dark menu bar, got (%d,%d,%d,%d)", dr, dg, db, da)
	}
	// Green status dot center at (28.8, 8.2) stays green in both variants.
	for name, img := range map[string]struct {
		r, g, b, a uint32
	}{
		"light": func() (out struct{ r, g, b, a uint32 }) {
			out.r, out.g, out.b, out.a = lightImg.At(29, 8).RGBA()
			return out
		}(),
		"dark": func() (out struct{ r, g, b, a uint32 }) {
			out.r, out.g, out.b, out.a = darkImg.At(29, 8).RGBA()
			return out
		}(),
	} {
		if img.a != 0xffff || img.g <= img.r || img.g <= img.b {
			t.Fatalf("expected green status dot on %s icon, got (%d,%d,%d,%d)", name, img.r, img.g, img.b, img.a)
		}
	}

	// Non-macOS idle icons on dark taskbars must use white ink because template tinting is macOS-only.
	idleDarkPNG, _ := RenderTrayIconPNG(TrayIconIdle, true)
	idleDarkImg, err := png.Decode(bytes.NewReader(idleDarkPNG))
	if err != nil {
		t.Fatal(err)
	}
	ir, ig, ib, ia := idleDarkImg.At(12, 18).RGBA()
	wantIdle := uint32(0xffff)
	if runtime.GOOS == "darwin" {
		wantIdle = 0
	}
	if ia != 0xffff || ir != wantIdle || ig != wantIdle || ib != wantIdle {
		t.Fatalf("unexpected dark idle glyph ink on %s: (%d,%d,%d,%d)", runtime.GOOS, ir, ig, ib, ia)
	}
}

func TestTrayFormatting(t *testing.T) {
	s := TrayStatusSummary{PendingCount: 2, RunningCount: 3, UnreadCount: 1, LowestQuotaPercent: 42, TodayCostUSD: 1.25}
	if title := FormatTrayTitle(TrayStatusTextCounts, s); title != " 2·3" {
		t.Fatalf("counts title = %q", title)
	}
	if title := FormatTrayTitle(TrayStatusTextQuota, s); title != " 42%" {
		t.Fatalf("quota title = %q", title)
	}
	if title := FormatTrayTitle(TrayStatusTextToday, s); title != " $1.25" {
		t.Fatalf("today title = %q", title)
	}
	if tip := FormatTrayTooltip(s, true); !strings.Contains(tip, "2 项待处理") {
		t.Fatalf("zh tooltip = %q", tip)
	}
	if tip := FormatTrayTooltip(s, false); !strings.Contains(tip, "2 needs attention") {
		t.Fatalf("en tooltip = %q", tip)
	}
}

func TestTrayMonitorAppliesEventsAndExtractsNotice(t *testing.T) {
	m := NewTrayMonitor("http://127.0.0.1:4778", "http://127.0.0.1:4778/#token=abc", TrayStatusTextIcon, nil, nil)
	m.applyOverview(model.Overview{
		Agents: []model.Agent{{ID: "a1", Name: "Alpha"}},
		Conversations: []model.Conversation{{
			ID: "s1", ChatID: "c1", AgentID: "a1", Kind: "main", UnreadSequence: 1, ReadSequence: 1,
		}},
	})
	summary, changed, notice := m.applyEvent(model.Event{
		Type:      "request",
		SessionID: "s1",
		Request:   &model.Request{ID: "req-1", RunID: "r1", Kind: "approval", Status: "pending"},
	})
	if !changed || summary.PendingCount != 1 || notice == nil || notice.Kind != "approval" || notice.AgentName != "Alpha" {
		t.Fatalf("unexpected result summary=%+v changed=%v notice=%+v", summary, changed, notice)
	}
	// Duplicate request does not emit duplicate notice.
	if _, _, dup := m.applyEvent(model.Event{
		Type:      "request",
		SessionID: "s1",
		Request:   &model.Request{ID: "req-1", RunID: "r1", Kind: "approval", Status: "pending"},
	}); dup != nil {
		t.Fatalf("expected duplicate notice to be suppressed, got %+v", dup)
	}
}
