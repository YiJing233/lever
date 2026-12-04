package app

import (
	"testing"
	"time"

	"lever/internal/model"
)

func TestAutoRetryClassifyRunError(t *testing.T) {
	cases := []struct {
		err      string
		want     string
		wantHint time.Duration
	}{
		{"API Error: 503 Service Unavailable", autoRetryReasonTrans, 0},
		{"HTTP 429 Too Many Requests: retry-after 45 seconds", autoRetryReasonTrans, 45 * time.Second},
		{"server_overloaded: upstream connect error", autoRetryReasonTrans, 0},
		{"connection lost mid-response (ECONNRESET)", autoRetryReasonTrans, 0},
		{"usage_limit_exceeded: 5-hour limit reached, resets in 12 minutes", autoRetryReasonUsage, 12 * time.Minute},
		{"401 Unauthorized: OAuth token has expired (503)", "", 0},
		{"invalid_api_key: please run /login", "", 0},
		{"context_window_exceeded: prompt is too long", "", 0},
		{"model_not_found: gpt-99", "", 0},
		{"exit status 1 on port 5030", "", 0},
		{"exit 1 after 500 ms", "", 0},
		{"processed 502 items before validation error", "", 0},
		{"HTTP 503 (req-400-abc)", autoRetryReasonTrans, 0},
		{"status=504 gateway timeout", autoRetryReasonTrans, 0},
	}
	for _, tc := range cases {
		got, hint := ClassifyRunError(tc.err)
		if got != tc.want || hint != tc.wantHint {
			t.Errorf("ClassifyRunError(%q) = (%q, %v), want (%q, %v)", tc.err, got, hint, tc.want, tc.wantHint)
		}
	}
}

func TestAutoRetrySettingsAndOverview(t *testing.T) {
	dir := t.TempDir()
	a, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer a.Close()

	got, err := a.AutoRetrySettings(t.Context())
	if err != nil {
		t.Fatalf("AutoRetrySettings: %v", err)
	}
	if !got.Enabled || got.MaxTransientRetries != model.DefaultMaxTransientRetries || !got.WaitForUsageReset {
		t.Fatalf("unexpected defaults: %+v", got)
	}
	if _, err := a.SaveAutoRetrySettings(t.Context(), model.AutoRetrySettings{MaxTransientRetries: -1}); err == nil {
		t.Fatal("expected validation error for negative retries")
	}
	saved, err := a.SaveAutoRetrySettings(t.Context(), model.AutoRetrySettings{
		Enabled:             true,
		MaxTransientRetries: 3,
		WaitForUsageReset:   false,
	})
	if err != nil {
		t.Fatalf("SaveAutoRetrySettings: %v", err)
	}
	if saved.MaxTransientRetries != 3 || saved.WaitForUsageReset {
		t.Fatalf("unexpected saved settings: %+v", saved)
	}
	ov, err := a.Overview(t.Context())
	if err != nil {
		t.Fatalf("Overview: %v", err)
	}
	if ov.AutoRetrySettings != saved {
		t.Fatalf("overview autoRetrySettings = %+v, want %+v", ov.AutoRetrySettings, saved)
	}
}
