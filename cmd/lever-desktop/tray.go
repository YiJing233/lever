package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	"lever/internal/device"
)

const (
	trayItemID       = "app.lever.desktop.tray"
	trayPanelWidth   = 384
	trayPanelHeight  = 520
	trayPanelRadius  = 16
	trayPanelGap     = 6
)

var (
	trayStateChanged      = mygo.NewEvent[TrayState]("lever:tray-state")
	trayVisibilityChanged = mygo.NewEvent[TrayVisibilityEvent]("lever:tray-visibility")
)

// Tray manages Lever's menu bar / system tray icon, anchored Quick Panel flyout,
// close-to-tray lifecycle, global shortcut, keep-awake assertion, and login startup.
type Tray struct {
	mu sync.Mutex

	dataDir string
	origin  string
	pairURL string

	prefs                TrayPreferences
	summary              TrayStatusSummary
	desktopNotifications bool
	openAtLogin          bool
	openAtLoginSupported bool
	openAtLoginErr       string
	keepAwake            bool
	keepAwakeCancel      func()
	shortcutRegistered   string
	shortcutErr          string

	tray             *mygo.Tray
	flyout           *mygo.Window
	flyoutFocusNext  bool
	mainWindow       *mygo.Window
	ensureMainWindow func() *mygo.Window

	notifications *Notifications
	updates       *Updates
	monitor       *trayMonitor

	// Deduplication cache for native status bar updates (avoids redundant AppKit redraws).
	trayRendered bool
	lastVisual   trayIconVisual
	lastDark     bool
	lastTitle    string
	lastTooltip  string
	lastBadge    int

	started  bool
	quitting atomic.Bool
}

func newTray(dataDir string, notifications *Notifications, updates *Updates) *Tray {
	return &Tray{
		dataDir:              dataDir,
		prefs:                loadTrayPreferences(dataDir),
		summary:              defaultTraySummary(),
		openAtLoginSupported: detectOpenAtLoginSupported(),
		notifications:        notifications,
		updates:              updates,
		lastBadge:            -1,
	}
}

func detectOpenAtLoginSupported() bool {
	if runtime.GOOS == "windows" {
		return true
	}
	if runtime.GOOS == "darwin" {
		exe, err := os.Executable()
		if err == nil && strings.Contains(exe, ".app/Contents/MacOS/") {
			return true
		}
	}
	return false
}

func (t *Tray) bindRuntime(origin, pairURL string, ensureMain func() *mygo.Window) {
	t.mu.Lock()
	t.origin = origin
	t.pairURL = pairURL
	t.ensureMainWindow = ensureMain
	t.mu.Unlock()
}

func (t *Tray) attachMainWindow(window *mygo.Window) {
	t.mu.Lock()
	t.mainWindow = window
	t.mu.Unlock()

	window.OnClose(func(e *mygo.CloseEvent) {
		if t.quitting.Load() || !t.shouldCloseToTray() {
			return
		}
		e.PreventDefault()
		window.Hide()
		t.syncDockPolicy(false)
	})
	window.OnClosed(func() {
		t.mu.Lock()
		if t.mainWindow == window {
			t.mainWindow = nil
		}
		t.mu.Unlock()
	})
}

func (t *Tray) shouldCloseToTray() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return trayPlatformSupported() && t.prefs.Enabled && t.prefs.CloseToTray
}

func (t *Tray) startInBackground(flagBackground bool) bool {
	if !trayPlatformSupported() {
		return false
	}
	t.mu.Lock()
	canHide := t.prefs.Enabled && t.prefs.CloseToTray
	t.mu.Unlock()
	if !canHide {
		return false
	}
	return flagBackground || mygo.App.WasOpenedAtLogin()
}

func (t *Tray) start() {
	if !trayPlatformSupported() {
		return
	}
	t.mu.Lock()
	if t.started {
		t.mu.Unlock()
		return
	}
	t.started = true
	openSupported := t.openAtLoginSupported
	origin := t.origin
	pairURL := t.pairURL
	prefs := t.prefs
	t.mu.Unlock()

	if openSupported {
		openAtLogin := mygo.App.OpenAtLogin()
		t.mu.Lock()
		t.openAtLogin = openAtLogin
		t.mu.Unlock()
	}

	if prefs.Enabled {
		t.installTrayItem()
	}
	t.applyGlobalShortcut(prefs.GlobalShortcut)

	if origin != "" {
		mon := newTrayMonitor(origin, pairURL, prefs.StatusTextMode, t.onMonitorSummary, t.onMonitorNotice)
		t.mu.Lock()
		t.monitor = mon
		t.mu.Unlock()
		mon.start()
	}
	t.emitState()
}

func (t *Tray) stop() {
	t.quitting.Store(true)

	t.mu.Lock()
	mon := t.monitor
	t.monitor = nil
	cancelAwake := t.keepAwakeCancel
	t.keepAwakeCancel = nil
	t.keepAwake = false
	shortcut := t.shortcutRegistered
	t.shortcutRegistered = ""
	flyout := t.flyout
	t.flyout = nil
	tr := t.tray
	t.tray = nil
	t.mu.Unlock()

	if mon != nil {
		mon.stop()
	}
	if cancelAwake != nil {
		cancelAwake()
	}
	if shortcut != "" {
		mygo.GlobalShortcut.Unregister(shortcut)
	}
	if flyout != nil && !flyout.IsDestroyed() {
		flyout.Destroy()
	}
	if tr != nil {
		tr.Destroy()
	}
}

func (t *Tray) onUpdateState(state UpdateState) {
	t.mu.Lock()
	changed := t.summary.UpdateStatus != state.Status || t.summary.UpdateVersion != state.Version
	t.summary.UpdateStatus = state.Status
	t.summary.UpdateVersion = state.Version
	t.mu.Unlock()
	if changed {
		t.emitState()
	}
}

func (t *Tray) onLocaleChanged() {
	t.mu.Lock()
	t.lastTooltip = "" // force tooltip refresh in new language
	t.mu.Unlock()
	t.refreshTrayVisual(false)
}

func (t *Tray) onMonitorSummary(next TrayStatusSummary) {
	t.mu.Lock()
	next.UpdateStatus = t.summary.UpdateStatus
	next.UpdateVersion = t.summary.UpdateVersion
	changed := next != t.summary
	t.summary = next
	t.mu.Unlock()
	if !changed {
		return
	}
	t.refreshTrayVisual(false)
	t.emitState()
}

func (t *Tray) onMonitorNotice(notice trayNotice) {
	t.mu.Lock()
	enabled := t.desktopNotifications
	t.mu.Unlock()
	if !enabled || t.notifications == nil {
		return
	}
	title := notificationTitleForKind(notice.Kind)
	t.notifications.showBackground(notice.ID, notice.Target, title, notice.AgentName)
}

func (t *Tray) installTrayItem() {
	mygo.RunOnMain(func() {
		t.mu.Lock()
		if t.tray != nil || t.quitting.Load() {
			t.mu.Unlock()
			return
		}
		summary := t.summary
		prefs := t.prefs
		t.mu.Unlock()

		visual := trayVisualForSummary(summary)
		iconPNG, isTemplate := renderTrayIconPNG(visual, false)
		tr, err := mygo.NewTray(mygo.TrayOptions{
			ID:              trayItemID,
			Icon:            iconPNG,
			IconIsTemplate:  isTemplate,
			Title:           formatTrayTitle(prefs.StatusTextMode, summary),
			MonospacedTitle: true,
			ToolTip:         formatTrayTooltip(summary, isChineseLocale()),
		})
		if err != nil {
			slog.Warn("create tray icon", "error", err)
			return
		}

		tr.OnClick(func() {
			t.TogglePanel()
		})
		tr.OnRightClick(func() {
			t.showContextMenu()
		})
		tr.OnAppearanceChange(func() {
			t.refreshTrayVisual(true)
		})

		t.mu.Lock()
		t.tray = tr
		t.trayRendered = false
		t.mu.Unlock()

		t.refreshTrayVisual(true)
	})
}

func (t *Tray) removeTrayItem() {
	mygo.RunOnMain(func() {
		t.mu.Lock()
		flyout := t.flyout
		t.flyout = nil
		tr := t.tray
		t.tray = nil
		t.trayRendered = false
		t.mu.Unlock()

		if flyout != nil && !flyout.IsDestroyed() {
			flyout.Destroy()
		}
		if tr != nil {
			tr.Destroy()
		}
	})
}

func (t *Tray) refreshTrayVisual(forceIcon bool) {
	mygo.RunOnMain(func() {
		t.mu.Lock()
		tr := t.tray
		summary := t.summary
		prefs := t.prefs
		rendered := t.trayRendered
		lastVisual := t.lastVisual
		lastDark := t.lastDark
		lastTitle := t.lastTitle
		lastTooltip := t.lastTooltip
		lastBadge := t.lastBadge
		t.mu.Unlock()

		// Keep Dock badge synchronized with actionable items on macOS.
		if runtime.GOOS == "darwin" {
			badge := summary.PendingCount
			if badge != lastBadge {
				mygo.App.SetBadgeCount(badge)
				t.mu.Lock()
				t.lastBadge = badge
				t.mu.Unlock()
			}
		}

		if tr == nil {
			return
		}

		visual := trayVisualForSummary(summary)
		dark := tr.Dark()
		title := ""
		if runtime.GOOS == "darwin" {
			title = formatTrayTitle(prefs.StatusTextMode, summary)
		}
		tooltip := formatTrayTooltip(summary, isChineseLocale())

		if forceIcon || !rendered || visual != lastVisual || (visual != trayIconIdle && dark != lastDark) {
			iconPNG, isTemplate := renderTrayIconPNG(visual, dark)
			if err := tr.SetIcon(iconPNG, isTemplate); err != nil {
				slog.Warn("update tray icon", "error", err)
			}
		}
		if !rendered || title != lastTitle {
			tr.SetTitle(title)
		}
		if !rendered || tooltip != lastTooltip {
			tr.SetToolTip(tooltip)
		}

		t.mu.Lock()
		t.trayRendered = true
		t.lastVisual = visual
		t.lastDark = dark
		t.lastTitle = title
		t.lastTooltip = tooltip
		t.mu.Unlock()
	})
}

func (t *Tray) ensureFlyoutLocked() *mygo.Window {
	if t.flyout != nil && !t.flyout.IsDestroyed() {
		return t.flyout
	}
	if t.tray == nil || t.origin == "" {
		return nil
	}
	opts := mygo.FlyoutOptions{
		Tray:         t.tray,
		Placement:    mygo.PlacementBottom,
		Gap:          trayPanelGap,
		Width:        trayPanelWidth,
		Height:       trayPanelHeight,
		Focusable:    true,
		Hidden:       true,
		Shadow:       true,
		CornerRadius: trayPanelRadius,
		Page: mygo.PageOptions{
			TrustedOrigins: []string{t.origin},
		},
	}
	if runtime.GOOS == "darwin" {
		opts.Vibrancy = mygo.VibrancyPopover
	}
	flyout := mygo.NewFlyout(opts)
	flyout.OnClose(func(e *mygo.CloseEvent) {
		if t.quitting.Load() {
			return
		}
		e.PreventDefault()
		flyout.Hide()
	})
	flyout.OnClosed(func() {
		t.mu.Lock()
		if t.flyout == flyout {
			t.flyout = nil
		}
		t.mu.Unlock()
	})
	flyout.OnShow(func() {
		t.mu.Lock()
		focus := t.flyoutFocusNext
		t.flyoutFocusNext = false
		t.mu.Unlock()
		_ = trayVisibilityChanged.Emit(flyout, TrayVisibilityEvent{
			Visible:       true,
			FocusComposer: focus,
		})
	})
	flyout.OnHide(func() {
		_ = trayVisibilityChanged.Emit(flyout, TrayVisibilityEvent{
			Visible:       false,
			FocusComposer: false,
		})
	})

	origin := t.origin
	page := flyout.Page()
	page.SetPermissionHandler(func(mygo.PermissionRequest) bool { return false })
	external := func(raw string) {
		u, err := url.Parse(raw)
		if err == nil && (u.Scheme == "https" || u.Scheme == "http") {
			_ = mygo.Shell.OpenExternal(raw)
		}
	}
	page.SetWindowOpenHandler(func(request mygo.WindowOpenRequest) *mygo.WindowOptions {
		external(request.URL)
		return nil
	})
	page.OnWillNavigate(func(event *mygo.NavigateEvent) {
		u, err := url.Parse(event.URL)
		base, _ := url.Parse(origin)
		if err != nil || u.Scheme != base.Scheme || u.Host != base.Host {
			event.PreventDefault()
			external(event.URL)
		}
	})
	_ = page.LoadURL(trayPanelURL(origin, t.pairURL))
	t.flyout = flyout
	return flyout
}

func (t *Tray) showPanel(focusComposer bool) {
	mygo.RunOnMain(func() {
		t.mu.Lock()
		if t.quitting.Load() || t.tray == nil {
			t.mu.Unlock()
			if !t.quitting.Load() {
				t.ShowMainWindow()
			}
			return
		}
		t.flyoutFocusNext = focusComposer
		flyout := t.ensureFlyoutLocked()
		t.mu.Unlock()
		if flyout == nil {
			return
		}
		// Re-anchor to the tray copy on whichever display was last clicked.
		flyout.SetAnchor(mygo.Rectangle{})
		flyout.Show()
	})
}

func (t *Tray) showContextMenu() {
	mygo.RunOnMain(func() {
		t.mu.Lock()
		flyout := t.flyout
		summary := t.summary
		keepAwake := t.keepAwake
		shortcut := t.prefs.GlobalShortcut
		t.mu.Unlock()

		if flyout != nil && !flyout.IsDestroyed() && flyout.IsVisible() {
			flyout.Hide()
		}

		txt := nativeText()
		statusLabel := formatTrayStatusLine(summary, isChineseLocale())

		items := []*mygo.MenuItem{
			{Label: statusLabel, Disabled: true},
			mygo.Separator(),
			{Label: txt.trayOpenLever, Click: func(*mygo.MenuItem, *mygo.Window) {
				t.ShowMainWindow()
			}},
			{Label: txt.trayQuickPanel, Accelerator: shortcut, Click: func(*mygo.MenuItem, *mygo.Window) {
				t.showPanel(true)
			}},
			mygo.Separator(),
			{
				Label:   txt.trayKeepAwake,
				Type:    mygo.MenuItemCheckbox,
				Checked: keepAwake,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					_, _ = t.SetKeepAwake(!keepAwake)
				},
			},
		}

		if summary.UpdateStatus == "ready" && summary.UpdateVersion != "" {
			items = append(items, &mygo.MenuItem{
				Label: fmt.Sprintf(txt.trayRestartToUpdate, summary.UpdateVersion),
				Click: func(*mygo.MenuItem, *mygo.Window) {
					t.OpenTarget(NotificationTarget{Kind: "settings", Section: "updates"})
				},
			})
		} else if summary.UpdateStatus == "available" && summary.UpdateVersion != "" {
			items = append(items, &mygo.MenuItem{
				Label: fmt.Sprintf(txt.trayUpdateAvailable, summary.UpdateVersion),
				Click: func(*mygo.MenuItem, *mygo.Window) {
					t.OpenTarget(NotificationTarget{Kind: "settings", Section: "updates"})
				},
			})
		} else if t.updates != nil {
			items = append(items, &mygo.MenuItem{
				Label: txt.checkForUpdates,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					t.ShowMainWindow()
					t.updates.requestCheckFromMenu()
				},
			})
		}

		items = append(items,
			&mygo.MenuItem{
				Label: txt.traySettings,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					t.OpenTarget(NotificationTarget{Kind: "settings", Section: "general"})
				},
			},
			mygo.Separator(),
			&mygo.MenuItem{
				Label: txt.trayQuit,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					t.Quit()
				},
			},
		)

		mygo.NewMenu(items).Popup(nil)
	})
}

func formatTrayStatusLine(s TrayStatusSummary, zh bool) string {
	var parts []string
	if zh {
		if s.PendingCount > 0 {
			parts = append(parts, fmt.Sprintf("%d 项待处理", s.PendingCount))
		}
		if s.RunningCount > 0 {
			parts = append(parts, fmt.Sprintf("%d 个运行中", s.RunningCount))
		}
		if s.UnreadCount > 0 {
			parts = append(parts, fmt.Sprintf("%d 条未读", s.UnreadCount))
		}
		if len(parts) == 0 {
			return "Lever · 空闲"
		}
		return strings.Join(parts, " · ")
	}
	if s.PendingCount > 0 {
		parts = append(parts, fmt.Sprintf("%d needs attention", s.PendingCount))
	}
	if s.RunningCount > 0 {
		parts = append(parts, fmt.Sprintf("%d running", s.RunningCount))
	}
	if s.UnreadCount > 0 {
		parts = append(parts, fmt.Sprintf("%d unread", s.UnreadCount))
	}
	if len(parts) == 0 {
		return "Lever · Idle"
	}
	return strings.Join(parts, " · ")
}

func (t *Tray) syncDockPolicy(windowVisible bool) {
	if runtime.GOOS != "darwin" {
		return
	}
	t.mu.Lock()
	hideDock := t.prefs.Enabled && t.prefs.CloseToTray && t.prefs.HideDockClosed
	t.mu.Unlock()

	mygo.RunOnMain(func() {
		if windowVisible || !hideDock {
			if mygo.App.ActivationPolicy() != mygo.ActivationPolicyRegular {
				mygo.App.SetActivationPolicy(mygo.ActivationPolicyRegular)
			}
		} else if mygo.App.ActivationPolicy() != mygo.ActivationPolicyAccessory {
			mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
		}
	})
}

func (t *Tray) applyGlobalShortcut(shortcut string) {
	shortcut = strings.TrimSpace(shortcut)
	t.mu.Lock()
	prev := t.shortcutRegistered
	t.mu.Unlock()

	if prev == shortcut {
		return
	}
	if prev != "" {
		mygo.GlobalShortcut.Unregister(prev)
		t.mu.Lock()
		t.shortcutRegistered = ""
		t.shortcutErr = ""
		t.mu.Unlock()
	}
	if shortcut == "" {
		return
	}
	err := mygo.GlobalShortcut.Register(shortcut, func() {
		t.toggleFromShortcut()
	})
	t.mu.Lock()
	if err != nil {
		t.shortcutErr = err.Error()
	} else {
		t.shortcutRegistered = shortcut
		t.shortcutErr = ""
	}
	t.mu.Unlock()
}

func (t *Tray) toggleFromShortcut() {
	mygo.RunOnMain(func() {
		t.mu.Lock()
		enabled := t.prefs.Enabled && t.tray != nil
		flyout := t.flyout
		t.mu.Unlock()

		if !enabled {
			t.ShowMainWindow()
			return
		}
		if flyout != nil && !flyout.IsDestroyed() && flyout.IsVisible() {
			flyout.Hide()
			return
		}
		t.showPanel(true)
	})
}

func (t *Tray) snapshotLocked() TrayState {
	return TrayState{
		Supported:            trayPlatformSupported(),
		Platform:             runtime.GOOS,
		Preferences:          t.prefs,
		OpenAtLogin:          t.openAtLogin,
		OpenAtLoginSupported: t.openAtLoginSupported,
		OpenAtLoginError:     t.openAtLoginErr,
		KeepAwake:            t.keepAwake,
		GlobalShortcutError:  t.shortcutErr,
		Summary:              t.summary,
	}
}

func (t *Tray) emitState() {
	state := t.State()
	mygo.RunOnMain(func() {
		for _, w := range mygo.Windows() {
			if !w.IsDestroyed() {
				_ = trayStateChanged.Emit(w, state)
			}
		}
	})
}

// ---- Bound methods exposed to trusted local desktop pages ----

// State returns the current menu bar / tray configuration and status snapshot.
func (t *Tray) State() TrayState {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.snapshotLocked()
}

// SetPreferences updates persisted menu bar preferences and applies them immediately.
func (t *Tray) SetPreferences(in TrayPreferences) (TrayState, error) {
	if !trayPlatformSupported() {
		return t.State(), nil
	}
	if err := validateGlobalShortcut(in.GlobalShortcut); err != nil {
		return t.State(), err
	}
	next := normalizeTrayPreferences(in)
	if err := saveTrayPreferences(t.dataDir, next); err != nil {
		return t.State(), err
	}

	t.mu.Lock()
	prev := t.prefs
	t.prefs = next
	mon := t.monitor
	mainWin := t.mainWindow
	t.mu.Unlock()

	if prev.Enabled != next.Enabled {
		if next.Enabled {
			t.installTrayItem()
		} else {
			t.removeTrayItem()
			// Never strand the user without any visible window or tray icon.
			if mainWin == nil || !mainWin.IsVisible() {
				t.ShowMainWindow()
			}
		}
	}
	if prev.StatusTextMode != next.StatusTextMode && mon != nil {
		mon.setMode(next.StatusTextMode)
	}
	if prev.GlobalShortcut != next.GlobalShortcut {
		t.applyGlobalShortcut(next.GlobalShortcut)
	}
	visible := mainWin != nil && !mainWin.IsDestroyed() && mainWin.IsVisible()
	t.syncDockPolicy(visible)
	t.refreshTrayVisual(false)
	t.emitState()
	return t.State(), nil
}

// SetOpenAtLogin registers or unregisters Lever Desktop to start at login.
func (t *Tray) SetOpenAtLogin(enabled bool) (TrayState, error) {
	if !trayPlatformSupported() {
		return t.State(), nil
	}
	err := mygo.App.SetOpenAtLogin(enabled)
	openActual := enabled
	if t.openAtLoginSupported {
		openActual = mygo.App.OpenAtLogin()
	}
	t.mu.Lock()
	if err != nil {
		t.openAtLoginErr = err.Error()
		if t.openAtLoginSupported {
			t.openAtLogin = openActual
		}
	} else {
		t.openAtLoginErr = ""
		t.openAtLogin = openActual
	}
	state := t.snapshotLocked()
	t.mu.Unlock()
	t.emitState()
	return state, err
}

// SetKeepAwake prevents or allows idle system sleep while Lever runs background Agents.
func (t *Tray) SetKeepAwake(enabled bool) (TrayState, error) {
	t.mu.Lock()
	if enabled == t.keepAwake {
		state := t.snapshotLocked()
		t.mu.Unlock()
		return state, nil
	}
	if !enabled {
		cancel := t.keepAwakeCancel
		t.keepAwakeCancel = nil
		t.keepAwake = false
		t.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		t.emitState()
		return t.State(), nil
	}
	t.mu.Unlock()

	cancel, err := device.PreventIdleSleep(context.Background())
	if err != nil {
		return t.State(), err
	}
	t.mu.Lock()
	if t.quitting.Load() {
		t.mu.Unlock()
		cancel()
		return t.State(), errors.New("application is quitting")
	}
	if prev := t.keepAwakeCancel; prev != nil {
		prev()
	}
	t.keepAwakeCancel = cancel
	t.keepAwake = true
	state := t.snapshotLocked()
	t.mu.Unlock()
	t.emitState()
	return state, nil
}

// SetDesktopNotifications syncs the user's notification toggle so background
// delivery works even when the main window is hidden or not yet created.
func (t *Tray) SetDesktopNotifications(enabled bool) {
	t.mu.Lock()
	t.desktopNotifications = enabled
	t.mu.Unlock()
}

// TogglePanel shows or hides the tray-anchored Quick Panel.
func (t *Tray) TogglePanel() {
	mygo.RunOnMain(func() {
		t.mu.Lock()
		flyout := t.flyout
		t.mu.Unlock()
		if flyout != nil && !flyout.IsDestroyed() && flyout.IsVisible() {
			flyout.Hide()
			return
		}
		t.showPanel(false)
	})
}

// HidePanel closes the tray-anchored Quick Panel without destroying it.
func (t *Tray) HidePanel() {
	mygo.RunOnMain(func() {
		t.mu.Lock()
		flyout := t.flyout
		t.mu.Unlock()
		if flyout != nil && !flyout.IsDestroyed() && flyout.IsVisible() {
			flyout.Hide()
		}
	})
}

// ShowMainWindow creates (if launched silently in background), restores, and focuses Lever's main window.
func (t *Tray) ShowMainWindow() {
	mygo.RunOnMain(func() {
		t.mu.Lock()
		flyout := t.flyout
		win := t.mainWindow
		ensure := t.ensureMainWindow
		t.mu.Unlock()

		if flyout != nil && !flyout.IsDestroyed() && flyout.IsVisible() {
			flyout.Hide()
		}
		if runtime.GOOS == "darwin" && mygo.App.ActivationPolicy() != mygo.ActivationPolicyRegular {
			mygo.App.SetActivationPolicy(mygo.ActivationPolicyRegular)
		}
		if (win == nil || win.IsDestroyed()) && ensure != nil {
			win = ensure()
		}
		if win == nil || win.IsDestroyed() {
			return
		}
		if win.IsMinimized() {
			win.Restore()
		}
		win.Show()
		mygo.App.Focus()
		win.Focus()
	})
}

// OpenTarget hides the Quick Panel, focuses the main window, and navigates to target.
func (t *Tray) OpenTarget(target NotificationTarget) {
	t.HidePanel()
	if t.notifications != nil {
		t.notifications.queueTarget(target)
	}
	t.ShowMainWindow()
	mygo.RunOnMain(func() {
		t.mu.Lock()
		win := t.mainWindow
		t.mu.Unlock()
		if win != nil && !win.IsDestroyed() {
			_ = agentNotificationClicked.Emit(win, struct{}{})
		}
	})
}

// Quit exits the desktop shell explicitly (bypassing close-to-tray).
func (t *Tray) Quit() {
	t.quitting.Store(true)
	mygo.App.Quit()
}
