package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	trayPrefsFile = "desktop-tray.json"

	trayStatusTextIcon   = "icon"
	trayStatusTextCounts = "counts"
	trayStatusTextQuota  = "quota"
	trayStatusTextToday  = "today"
)

// TrayPreferences configures Lever's menu bar / system tray presence and window lifecycle.
type TrayPreferences struct {
	Enabled        bool   `json:"enabled"`
	CloseToTray    bool   `json:"closeToTray"`
	HideDockClosed bool   `json:"hideDockClosed"`
	StatusTextMode string `json:"statusTextMode"`
	GlobalShortcut string `json:"globalShortcut"`
}

// TrayStatusSummary captures the glanceable background state rendered on the status bar item.
type TrayStatusSummary struct {
	PendingCount       int     `json:"pendingCount"`
	RunningCount       int     `json:"runningCount"`
	UnreadCount        int     `json:"unreadCount"`
	LowestQuotaPercent int     `json:"lowestQuotaPercent"`
	TodayCostUSD       float64 `json:"todayCostUsd"`
	TodayTokens        int64   `json:"todayTokens"`
	UpdateStatus       string  `json:"updateStatus,omitempty"`
	UpdateVersion      string  `json:"updateVersion,omitempty"`
}

// TrayState is pushed to desktop pages (main Settings and the /tray Quick Panel).
type TrayState struct {
	Supported            bool              `json:"supported"`
	Platform             string            `json:"platform"`
	Preferences          TrayPreferences   `json:"preferences"`
	OpenAtLogin          bool              `json:"openAtLogin"`
	OpenAtLoginSupported bool              `json:"openAtLoginSupported"`
	OpenAtLoginError     string            `json:"openAtLoginError,omitempty"`
	KeepAwake            bool              `json:"keepAwake"`
	GlobalShortcutError  string            `json:"globalShortcutError,omitempty"`
	Summary              TrayStatusSummary `json:"summary"`
}

// TrayVisibilityEvent notifies the /tray Quick Panel when it is shown or hidden.
type TrayVisibilityEvent struct {
	Visible       bool `json:"visible"`
	FocusComposer bool `json:"focusComposer"`
}

func trayPlatformSupported() bool {
	return runtime.GOOS == "darwin" || runtime.GOOS == "windows"
}

func defaultTrayPreferences() TrayPreferences {
	return TrayPreferences{
		Enabled:        trayPlatformSupported(),
		CloseToTray:    trayPlatformSupported(),
		HideDockClosed: false,
		StatusTextMode: trayStatusTextIcon,
		GlobalShortcut: "",
	}
}

func normalizeTrayPreferences(in TrayPreferences) TrayPreferences {
	out := in
	switch out.StatusTextMode {
	case trayStatusTextIcon, trayStatusTextCounts, trayStatusTextQuota, trayStatusTextToday:
	default:
		out.StatusTextMode = trayStatusTextIcon
	}
	out.GlobalShortcut = strings.TrimSpace(out.GlobalShortcut)
	if !out.Enabled {
		out.CloseToTray = false
		out.HideDockClosed = false
	}
	if !out.CloseToTray || runtime.GOOS != "darwin" {
		out.HideDockClosed = false
	}
	if runtime.GOOS != "darwin" {
		out.StatusTextMode = trayStatusTextIcon
	}
	return out
}

func loadTrayPreferences(dataDir string) TrayPreferences {
	prefs := defaultTrayPreferences()
	if strings.TrimSpace(dataDir) == "" {
		return normalizeTrayPreferences(prefs)
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, trayPrefsFile))
	if err != nil {
		return normalizeTrayPreferences(prefs)
	}
	var saved struct {
		Enabled        *bool   `json:"enabled"`
		CloseToTray    *bool   `json:"closeToTray"`
		HideDockClosed *bool   `json:"hideDockClosed"`
		StatusTextMode *string `json:"statusTextMode"`
		GlobalShortcut *string `json:"globalShortcut"`
	}
	if err := json.Unmarshal(raw, &saved); err != nil {
		return normalizeTrayPreferences(prefs)
	}
	if saved.Enabled != nil {
		prefs.Enabled = *saved.Enabled
	}
	if saved.CloseToTray != nil {
		prefs.CloseToTray = *saved.CloseToTray
	}
	if saved.HideDockClosed != nil {
		prefs.HideDockClosed = *saved.HideDockClosed
	}
	if saved.StatusTextMode != nil {
		prefs.StatusTextMode = *saved.StatusTextMode
	}
	if saved.GlobalShortcut != nil {
		prefs.GlobalShortcut = *saved.GlobalShortcut
	}
	return normalizeTrayPreferences(prefs)
}

func saveTrayPreferences(dataDir string, prefs TrayPreferences) error {
	if strings.TrimSpace(dataDir) == "" {
		return nil
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(normalizeTrayPreferences(prefs), "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	target := filepath.Join(dataDir, trayPrefsFile)
	tmp, err := os.CreateTemp(dataDir, "desktop-tray-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func defaultTraySummary() TrayStatusSummary {
	return TrayStatusSummary{
		LowestQuotaPercent: -1,
	}
}

func trayPairToken(pairURL string) string {
	const marker = "#token="
	idx := strings.Index(pairURL, marker)
	if idx < 0 {
		return ""
	}
	token := pairURL[idx+len(marker):]
	if amp := strings.IndexByte(token, '&'); amp >= 0 {
		token = token[:amp]
	}
	return strings.TrimSpace(token)
}

func trayPanelURL(origin, pairURL string) string {
	base := strings.TrimRight(origin, "/") + "/tray"
	if token := trayPairToken(pairURL); token != "" {
		return base + "#token=" + token
	}
	return base
}

func validateGlobalShortcut(shortcut string) error {
	shortcut = strings.TrimSpace(shortcut)
	if shortcut == "" {
		return nil
	}
	parts := strings.Split(shortcut, "+")
	if len(parts) < 2 {
		return errors.New("global shortcut must include a modifier and key")
	}
	return nil
}
