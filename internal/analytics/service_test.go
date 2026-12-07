package analytics

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type capturedEvent struct {
	APIKey     string         `json:"api_key"`
	Event      string         `json:"event"`
	DistinctID string         `json:"distinct_id"`
	UUID       string         `json:"uuid"`
	Timestamp  string         `json:"timestamp"`
	Properties map[string]any `json:"properties"`
}

func newTestCollector(t *testing.T, handler func(capturedEvent)) (*httptest.Server, func() []capturedEvent) {
	t.Helper()
	var mu sync.Mutex
	var events []capturedEvent
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload capturedEvent
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		events = append(events, payload)
		mu.Unlock()
		if handler != nil {
			handler(payload)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"Ok"}`))
	}))
	t.Cleanup(server.Close)
	return server, func() []capturedEvent {
		mu.Lock()
		defer mu.Unlock()
		out := make([]capturedEvent, len(events))
		copy(out, events)
		return out
	}
}

func waitForEvents(t *testing.T, get func() []capturedEvent, count int) []capturedEvent {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if got := get(); len(got) >= count {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d events, got %d", count, len(get()))
	return nil
}

func TestDevAndUnpackagedBuildsNeverCollect(t *testing.T) {
	server, get := newTestCollector(t, nil)
	cases := []struct {
		name string
		opts Options
	}{
		{"unpackaged", Options{Version: "0.3.0", Packaged: false, Development: false}},
		{"development", Options{Version: "0.3.0", Packaged: true, Development: true}},
		{"invalid_version", Options{Version: "dev", Packaged: true, Development: false}},
		{"empty_version", Options{Version: "", Packaged: true, Development: false}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tc.opts.DataDir = dir
			tc.opts.Endpoint = server.URL
			tc.opts.Token = "test_token"
			svc, err := Open(tc.opts)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer svc.Close()

			prefs := svc.Preferences()
			if prefs.Available || prefs.Enabled || !prefs.NoticeSeen {
				t.Fatalf("unexpected prefs: %+v", prefs)
			}
			if _, err := svc.SetEnabled(true); err != nil {
				t.Fatalf("SetEnabled: %v", err)
			}
			svc.RecordAppOpened(SurfaceDesktop)
			r := svc.StartRun(RunSpec{Feature: FeatureChat, Runtime: RuntimeCodex, Model: "gpt-5.4", Trigger: TriggerUser, Surface: SurfaceDesktop, Mode: ModeTopic})
			r.Finish(OutcomeCompleted, 0, "")
			time.Sleep(40 * time.Millisecond)

			if _, statErr := os.Stat(filepath.Join(dir, "analytics.json")); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("expected no analytics.json for disabled build, err=%v", statErr)
			}
		})
	}
	if got := get(); len(got) != 0 {
		t.Fatalf("expected 0 events, got %d", len(got))
	}
}

func TestNoticeRequiredAndTripleIsolation(t *testing.T) {
	server, get := newTestCollector(t, nil)
	dir := t.TempDir()
	now := time.Date(2026, 12, 7, 3, 0, 0, 0, time.UTC)
	svc, err := Open(Options{
		Version:  "0.3.0",
		Packaged: true,
		DataDir:  dir,
		Endpoint: server.URL,
		Token:    "test_token",
		Now:      func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer svc.Close()

	// Before acknowledgment, nothing is emitted.
	prefs := svc.Preferences()
	if !prefs.Available || prefs.NoticeSeen {
		t.Fatalf("expected available & unseen notice, got %+v", prefs)
	}
	svc.RecordAppOpened(SurfaceDesktop)
	time.Sleep(40 * time.Millisecond)
	if len(get()) != 0 {
		t.Fatalf("emitted events before notice acknowledgement")
	}

	// Acknowledge and record open + user run.
	prefs, err = svc.SetEnabled(true)
	if err != nil || !prefs.Enabled || !prefs.NoticeSeen || !prefs.Available {
		t.Fatalf("SetEnabled(true): prefs=%+v err=%v", prefs, err)
	}
	svc.RecordAppOpened(SurfaceDesktop)
	svc.RecordAppOpened(SurfaceDesktop) // deduped per process

	run := svc.StartRun(RunSpec{
		Feature:  FeatureChat,
		Runtime:  RuntimeClaude,
		Model:    "claude-opus-4-6[1m]",
		Trigger:  TriggerUser,
		Surface:  SurfaceDesktop,
		Mode:     ModeTopic,
		Delivery: DeliverySteer,
		Handoff:  true,
	})
	now = now.Add(1500 * time.Millisecond)
	run.Finish(OutcomeCompleted, 1, "")
	run.Finish(OutcomeFailed, 2, ErrorTimeout) // idempotent

	// Automation run must NOT emit active day or activation events.
	autoRun := svc.StartRun(RunSpec{
		Feature:  FeatureAutomation,
		Runtime:  RuntimeCodex,
		Model:    "gpt-5.4",
		Trigger:  TriggerAutomation,
		Surface:  SurfaceAutomation,
		Mode:     ModeMain,
		Delivery: DeliveryQueue,
	})
	autoRun.Finish(OutcomeFailed, 0, ErrorUsageLimit)

	// Expected events:
	// 1. lever_app_first_seen
	// 2. lever_app_opened
	// 3. lever_app_first_active
	// 4. lever_app_active_day
	// 5. lever_feature_active (chat)
	// 6. lever_feature_used (chat run)
	// 7. lever_run_completed (chat run)
	// 8. lever_app_activated (chat)
	// 9. lever_core_active_day (chat)
	// 10. lever_feature_used (automation run)
	// 11. lever_run_failed (automation run)
	events := waitForEvents(t, get, 11)
	if len(events) != 11 {
		t.Fatalf("expected 11 events, got %d", len(events))
	}

	for _, ev := range events {
		if !strings.HasPrefix(ev.Event, "lever_") {
			t.Fatalf("event %q missing lever_ prefix", ev.Event)
		}
		if !strings.HasPrefix(ev.DistinctID, "lever_") {
			t.Fatalf("distinct_id %q missing lever_ prefix", ev.DistinctID)
		}
		if ev.Properties["product"] != "lever" {
			t.Fatalf("product = %v, want lever", ev.Properties["product"])
		}
		if ev.Properties["source"] != "lever_app" {
			t.Fatalf("source = %v, want lever_app", ev.Properties["source"])
		}
		if ev.Properties["schema_version"] != float64(1) {
			t.Fatalf("schema_version = %v, want 1", ev.Properties["schema_version"])
		}
		if v, ok := ev.Properties["$process_person_profile"]; !ok || v != false {
			t.Fatalf("$process_person_profile = %v (present=%v), want false", v, ok)
		}
		if ev.Properties["cohort_origin"] != "new_instance" {
			t.Fatalf("cohort_origin = %v, want new_instance", ev.Properties["cohort_origin"])
		}
		if ev.Properties["first_app_version"] != "0.3.0" {
			t.Fatalf("first_app_version = %v, want 0.3.0", ev.Properties["first_app_version"])
		}
	}

	used := events[5]
	completed := events[6]
	if used.Event != "lever_feature_used" || completed.Event != "lever_run_completed" {
		t.Fatalf("unexpected run event pair: %s, %s", used.Event, completed.Event)
	}
	if used.Properties["run_id"] != completed.Properties["run_id"] || used.Properties["run_id"] == "" {
		t.Fatalf("run_id mismatch: %v vs %v", used.Properties["run_id"], completed.Properties["run_id"])
	}
	if completed.Properties["model"] != "claude-opus-4-6[1m]" {
		t.Fatalf("model = %v, want claude-opus-4-6[1m]", completed.Properties["model"])
	}
	if completed.Properties["duration_ms"] != float64(1500) {
		t.Fatalf("duration_ms = %v, want 1500", completed.Properties["duration_ms"])
	}
	if completed.Properties["auto_retry_count"] != float64(1) {
		t.Fatalf("auto_retry_count = %v, want 1", completed.Properties["auto_retry_count"])
	}
	failed := events[10]
	if failed.Event != "lever_run_failed" || failed.Properties["error_code"] != "usage_limit" {
		t.Fatalf("unexpected failed event: %+v", failed)
	}

	info, err := os.Stat(filepath.Join(dir, "analytics.json"))
	if err != nil {
		t.Fatalf("stat analytics.json: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("analytics.json mode = %o, want 600", mode)
	}
}

func TestExistingInstanceCohortSkipsFirstActive(t *testing.T) {
	server, get := newTestCollector(t, nil)
	svc, err := Open(Options{
		Version:          "0.3.0",
		Packaged:         true,
		ExistingInstance: true,
		DataDir:          t.TempDir(),
		Endpoint:         server.URL,
		Token:            "test_token",
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer svc.Close()

	if _, err := svc.SetEnabled(true); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	svc.RecordFeatureUse(FeatureReview, "diff", TriggerUser, SurfaceDesktop)
	events := waitForEvents(t, get, 4)
	for _, ev := range events {
		if ev.Event == "lever_app_first_active" {
			t.Fatalf("existing instance should not emit lever_app_first_active")
		}
		if ev.Properties["cohort_origin"] != "existing_instance" {
			t.Fatalf("cohort_origin = %v, want existing_instance", ev.Properties["cohort_origin"])
		}
		if ev.Properties["first_app_version"] != "unknown" {
			t.Fatalf("first_app_version = %v, want unknown", ev.Properties["first_app_version"])
		}
	}
}

func TestOptOutCancelsInFlightAndInvalidatesRuns(t *testing.T) {
	started := make(chan struct{}, 1)
	canceled := make(chan struct{}, 1)
	var mu sync.Mutex
	var names []string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload capturedEvent
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if payload.Event == "lever_app_first_seen" {
			select {
			case started <- struct{}{}:
			default:
			}
			<-r.Context().Done()
			select {
			case canceled <- struct{}{}:
			default:
			}
			return
		}
		mu.Lock()
		names = append(names, payload.Event)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"status":1}`))
	}))
	defer server.Close()

	svc, err := Open(Options{
		Version:  "0.3.0",
		Packaged: true,
		DataDir:  t.TempDir(),
		Endpoint: server.URL,
		Token:    "test_token",
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer svc.Close()

	if _, err := svc.SetEnabled(true); err != nil {
		t.Fatalf("SetEnabled(true): %v", err)
	}
	run := svc.StartRun(RunSpec{Feature: FeatureChat, Runtime: RuntimeCodex, Model: "gpt-5.4", Trigger: TriggerUser, Surface: SurfaceDesktop, Mode: ModeMain})
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first request never started")
	}

	if _, err := svc.SetEnabled(false); err != nil {
		t.Fatalf("SetEnabled(false): %v", err)
	}
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight request was not cancelled on opt-out")
	}

	// Re-enabling must NOT revive stale run handles from the prior generation.
	if _, err := svc.SetEnabled(true); err != nil {
		t.Fatalf("SetEnabled(true) again: %v", err)
	}
	run.Finish(OutcomeCompleted, 0, "")
	svc.SettingChanged("theme", "dark")

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(names)
		mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(40 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	for _, name := range names {
		if name == "lever_run_completed" {
			t.Fatalf("stale run handle leaked after opt-out: %v", names)
		}
	}
}

func TestPersistFailureFencesCollection(t *testing.T) {
	server, get := newTestCollector(t, nil)
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	svc, err := Open(Options{
		Version:   "0.3.0",
		Packaged:  true,
		StatePath: filepath.Join(stateDir, "analytics.json"),
		Endpoint:  server.URL,
		Token:     "test_token",
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer svc.Close()

	// Replace stateDir with a regular file after Open so saveState fails on SetEnabled.
	if err := os.RemoveAll(stateDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	prefs, err := svc.SetEnabled(true)
	if err == nil {
		t.Fatal("expected persistence error")
	}
	if prefs.Enabled {
		t.Fatalf("expected collection fenced off after save error, got %+v", prefs)
	}
	svc.RecordAppOpened(SurfaceDesktop)
	time.Sleep(40 * time.Millisecond)
	if len(get()) != 0 {
		t.Fatalf("expected 0 events after persistence failure")
	}
}

func TestCorruptStateFailsClosed(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "analytics.json"), []byte(`{not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	svc, err := Open(Options{
		Version:  "0.3.0",
		Packaged: true,
		DataDir:  dir,
		Token:    "test_token",
	})
	if err == nil {
		t.Fatal("expected error for corrupt state file")
	}
	defer svc.Close()
	prefs := svc.Preferences()
	if prefs.Available || prefs.Enabled || !prefs.NoticeSeen {
		t.Fatalf("expected closed/disabled prefs, got %+v", prefs)
	}
}

func TestSanitizeModelAndClassifyRuntime(t *testing.T) {
	allowed := map[string]string{
		"":                                "default",
		"   ":                             "default",
		"gpt-5.4":                         "gpt-5.4",
		"claude-opus-4-6[1m]":             "claude-opus-4-6[1m]",
		"gemini-2.5-pro@20250101":         "gemini-2.5-pro@20250101",
		"openai/gpt-5.3-codex":            "openai/gpt-5.3-codex",
		"deepseek-official/deepseek-chat": "deepseek-official/deepseek-chat",
		"ollama:llama3.3:70b":             "ollama:llama3.3:70b",
	}
	for input, want := range allowed {
		if got := SanitizeModel(input); got != want {
			t.Errorf("SanitizeModel(%q) = %q, want %q", input, got, want)
		}
	}

	homePath := "/" + "Users" + "/demo/model.gguf"
	relHomePath := "models/" + "home" + "/demo/weights"
	skToken := "sk-" + "proj-" + strings.Repeat("a", 20)
	phxToken := "phx" + "_" + strings.Repeat("b", 20)
	redacted := []string{
		homePath,
		relHomePath,
		`C:\models\secret.bin`,
		"https://example.com/model",
		"../secret-model",
		"alice@example.com",
		"has spaces inside",
		skToken,
		"provider/" + phxToken,
		strings.Repeat("m", 121),
	}
	for _, input := range redacted {
		if got := SanitizeModel(input); got != ModelRedacted {
			t.Errorf("SanitizeModel(%q) = %q, want %q", input, got, ModelRedacted)
		}
	}

	if got := ClassifyRuntime("acp", "lever.dsh"); got != RuntimeDSH {
		t.Errorf("ClassifyRuntime(acp, lever.dsh) = %q, want dsh", got)
	}
	if got := ClassifyRuntime("acp", "custom.plugin"); got != RuntimeACP {
		t.Errorf("ClassifyRuntime(acp, custom.plugin) = %q, want acp", got)
	}
	for _, tc := range []struct {
		typ  string
		want Runtime
	}{
		{"codex", RuntimeCodex},
		{"claude", RuntimeClaude},
		{"pi", RuntimePi},
		{"antigravity", RuntimeAntigravity},
	} {
		if got := ClassifyRuntime(tc.typ, ""); got != tc.want {
			t.Errorf("ClassifyRuntime(%q) = %q, want %q", tc.typ, got, tc.want)
		}
	}
}

func TestAllowlistRejectsInvalidSettingsAndErrors(t *testing.T) {
	server, get := newTestCollector(t, nil)
	svc, err := Open(Options{
		Version:  "0.3.0",
		Packaged: true,
		DataDir:  t.TempDir(),
		Endpoint: server.URL,
		Token:    "test_token",
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer svc.Close()
	if _, err := svc.SetEnabled(true); err != nil {
		t.Fatal(err)
	}

	svc.SettingChanged("api_key", "secret")
	svc.SettingChanged("theme", "neon")
	svc.RecordFrontendError(ErrorCode("raw message"))
	svc.RecordAPIError("INVALID/PATH", FeatureChat, 500, ErrorInternal)
	svc.RecordAPIError("send_message", FeatureChat, 200, ErrorInternal)

	svc.SettingChanged("permission_preset", "yolo")
	svc.RecordFrontendError(ErrorReactBoundary)
	svc.RecordAPIError("send_message", FeatureChat, 502, "")
	svc.RecordPanic("overview")

	// first_seen + 4 valid events = 5
	events := waitForEvents(t, get, 5)
	time.Sleep(40 * time.Millisecond)
	if len(get()) != 5 {
		t.Fatalf("expected exactly 5 events, got %d", len(get()))
	}
	if events[1].Event != "lever_settings_changed" || events[1].Properties["value"] != "yolo" {
		t.Fatalf("unexpected setting event: %+v", events[1])
	}
	if events[3].Event != "lever_app_error" || events[3].Properties["error_code"] != "internal" {
		t.Fatalf("unexpected api error event: %+v", events[3])
	}
}
