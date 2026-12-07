package main

import (
	"context"
	_ "embed"
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"lever/internal/cli"
	"lever/internal/host"
	"lever/internal/provider"
	"lever/internal/store"
)

//go:embed icon.png
var appIcon []byte

func main() {
	if provider.AntigravityBrowserHelper() {
		return
	}
	if provider.MCPStdioHelper() {
		return
	}
	generate := os.Getenv("MYGO_GENERATE") != ""
	var dir, address, devOrigin *string
	var freshBackend, reloadOnSighup, startBackground bool
	host.DesktopVersion = mygo.App.Version()
	host.DesktopPackaged = mygo.App.IsPackaged()
	host.DesktopIsDev = mygo.IsDev()
	if !generate {
		dir = flag.String("data-dir", host.DefaultDir(), "Local data directory")
		printDir := flag.Bool("print-data-dir", false, "Print the effective data directory and exit")
		printRestartBusy := flag.Bool("print-restart-busy", false, "Print whether active runs need the current desktop backend")
		printRestartBlockers := flag.Bool("print-restart-blockers", false, "Print active runs blocking a desktop restart")
		address = flag.String("listen", "127.0.0.1:4778", "Stable loopback origin for desktop preferences")
		devOrigin = flag.String("dev-origin", "", "Vite development origin for frontend hot updates")
		flag.BoolVar(&freshBackend, "fresh-backend", false, "Start the backend from this executable when restarting the desktop")
		flag.BoolVar(&reloadOnSighup, "reload-on-sighup", false, "Reload the desktop frontend on SIGHUP")
		flag.BoolVar(&startBackground, "background", false, "Start silently in the menu bar / system tray without opening the main window")
		serve := flag.Bool(host.DesktopServerFlag, false, "Run the desktop's local backend without a window")
		flag.Parse()
		if *printDir {
			fmt.Println(filepath.Clean(*dir))
			return
		}
		if *printRestartBusy {
			busy, err := store.DesktopRestartBusy(*dir)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Println(busy)
			return
		}
		if *printRestartBlockers {
			blockers, err := store.DesktopRestartBlockers(*dir)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			for _, b := range blockers {
				fmt.Println(formatRestartBlocker(b, time.Now()))
			}
			return
		}
		if *serve {
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			err := host.ServeDesktop(ctx, *dir, *address, *devOrigin, os.Stdout)
			stop()
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		}
		if handled, err := cli.Run(flag.Args(), *dir, os.Stdout, os.Stderr); handled {
			if err != nil {
				if msg := err.Error(); msg != "" {
					fmt.Fprintln(os.Stderr, msg)
				}
				os.Exit(cli.ExitCode(err))
			}
			return
		}
	}
	mygo.App.SetName("Lever")
	mygo.App.SetLanguages("en-US", "zh-CN")
	notifications := &Notifications{}
	dialogs := &Dialogs{}
	browser := &Browser{tabs: make(map[string]*browserTab)}
	dataDir := ""
	if dir != nil {
		dataDir = *dir
	}
	updates := newUpdates(dataDir, browser)
	tray := newTray(dataDir, notifications, updates)
	updates.onStateChange = tray.onUpdateState
	updates.showMainWindowFn = tray.ShowMainWindow
	mygo.Bind(&Appearance{}, dialogs, notifications, browser, updates, tray)
	// Binding generation must not open the user's database or start a server.
	if generate {
		if err := mygo.App.Run(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	backend, err := host.ConnectDesktop(*dir, *address, *devOrigin, freshBackend)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		if freshBackend {
			os.Exit(1)
		}
		mygo.App.WhenReady(func() {
			go func() {
				_, _ = mygo.Dialog.Message(mygo.MessageOptions{Type: mygo.MessageError, Title: "Lever", Message: nativeText().startError, Detail: err.Error()})
				mygo.App.Quit()
			}()
		})
		_ = mygo.App.Run()
		return
	}
	defer backend.Close()
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		tray.quitting.Store(true)
	})
	mygo.App.OnQuit(func() {
		tray.stop()
		updates.stop()
		backend.Close()
	})
	if *devOrigin != "" {
		fmt.Println("Lever Desktop:", backend.URL)
	}
	if reloadOnSighup {
		reload := make(chan os.Signal, 1)
		signal.Notify(reload, syscall.SIGHUP)
		defer func() {
			signal.Stop(reload)
			close(reload)
		}()
		go func() {
			for range reload {
				mygo.RunOnMain(func() {
					if shell := browser.shell; shell != nil && !shell.IsDestroyed() {
						shell.Page().ReloadIgnoringCache()
					}
				})
			}
		}()
	}
	logFile, logErr := os.OpenFile(filepath.Join(*dir, "desktop.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if logErr == nil {
		defer logFile.Close()
		slog.SetDefault(slog.New(slog.NewTextHandler(logFile, nil)))
	}

	var mainWindow *mygo.Window
	ensureMainWindow := func() *mygo.Window {
		if mainWindow != nil && !mainWindow.IsDestroyed() {
			return mainWindow
		}
		options := mygo.WindowOptions{
			Title:     "Lever",
			Width:     1320,
			Height:    860,
			MinWidth:  680,
			MinHeight: 500,
			StateKey:  "main",
			Content:   ui.View(browser.paint),
		}
		if runtime.GOOS == "darwin" {
			options.TitleBarStyle = mygo.TitleBarHidden
			options.TrafficLightPosition = &mygo.Point{X: 12, Y: 17}
			options.TitleBarHeight = 48
		} else if runtime.GOOS == "windows" {
			options.TitleBarStyle = mygo.TitleBarHidden
			options.TitleBarHeight = 40
			options.AutoHideMenuBar = true
		}
		window := mygo.NewWindow(options)
		if err := browser.attach(window, backend.URL, backend.PairURL); err != nil {
			slog.Error("load workbench", "error", err)
			window.Destroy()
			return nil
		}
		mainWindow = window
		tray.attachMainWindow(window)
		window.OnClosed(func() {
			if mainWindow == window {
				mainWindow = nil
			}
		})
		return window
	}
	getMainWindow := func() *mygo.Window {
		return mainWindow
	}
	tray.bindRuntime(backend.URL, backend.PairURL, ensureMainWindow)
	notifications.setWindowHooks(getMainWindow, tray.ShowMainWindow)

	mygo.App.OnNotificationClick(notifications.open)
	if runtime.GOOS == "darwin" {
		mygo.App.OnLocaleChanged(func(string) {
			mygo.App.SetMenu(darwinMenu(updates))
			tray.onLocaleChanged()
		})
	} else {
		mygo.App.OnLocaleChanged(func(string) {
			tray.onLocaleChanged()
		})
	}
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows && !tray.quitting.Load() {
			tray.ShowMainWindow()
		}
	})
	mygo.App.WhenReady(func() {
		if runtime.GOOS == "darwin" {
			mygo.App.SetMenu(darwinMenu(updates))
			if err := mygo.App.Dock.SetIcon(appIcon); err != nil {
				slog.Warn("set app icon", "error", err)
			}
		}
		tray.start()
		if tray.startInBackground(startBackground) {
			tray.syncDockPolicy(false)
		} else {
			if win := ensureMainWindow(); win == nil {
				mygo.App.Quit()
				return
			}
		}
		updates.start()
	})
	mygo.App.OnWindowAllClosed(func() {
		if tray.quitting.Load() || !tray.shouldCloseToTray() {
			mygo.App.Quit()
		}
	})
	if err = mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
}

func darwinMenu(updates *Updates) *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: "Lever", Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleAbout},
			{Label: nativeText().checkForUpdates, Click: func(*mygo.MenuItem, *mygo.Window) {
				updates.requestCheckFromMenu()
			}},
			mygo.Separator(),
			{Role: mygo.RoleServices},
			mygo.Separator(),
			{Role: mygo.RoleHide},
			{Role: mygo.RoleHideOthers},
			{Role: mygo.RoleUnhide},
			mygo.Separator(),
			{Role: mygo.RoleQuit},
		}},
		{Role: mygo.RoleFileMenu, Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleClose, Accelerator: "Cmd+Shift+W"},
		}},
		{Role: mygo.RoleEditMenu},
		{Role: mygo.RoleViewMenu},
		{Role: mygo.RoleWindowMenu},
	})
}

func (browser *Browser) attach(window *mygo.Window, origin, start string) error {
	shell, err := window.NewWebView(mygo.WebViewOptions{Page: mygo.PageOptions{TrustedOrigins: []string{origin}}})
	if err != nil {
		return err
	}
	browser.shell = shell
	unregisterSurfaceDraggedTypes(window)
	window.Invalidate()
	page := shell.Page()
	page.OnDOMReady(func() {
		if browser.frame != nil {
			_ = frameChanged.EmitPage(page, *browser.frame)
		}
	})
	page.SetPermissionHandler(func(mygo.PermissionRequest) bool { return false })
	page.OnDidFailLoad(func(e *mygo.LoadError) {
		slog.Error("desktop page failed", "code", e.Code, "description", e.Description)
	})
	page.OnDidFinishLoad(func() { slog.Info("desktop page loaded") })
	external := func(raw string) {
		u, err := url.Parse(raw)
		if err == nil && (u.Scheme == "https" || u.Scheme == "http") {
			_ = mygo.Shell.OpenExternal(raw)
		}
	}
	page.SetWindowOpenHandler(func(request mygo.WindowOpenRequest) *mygo.WindowOptions { external(request.URL); return nil })
	page.OnWillNavigate(func(event *mygo.NavigateEvent) {
		u, err := url.Parse(event.URL)
		base, _ := url.Parse(origin)
		if err != nil || u.Scheme != base.Scheme || u.Host != base.Host {
			event.PreventDefault()
			external(event.URL)
		}
	})
	page.OnDidNavigate(func(string) { browser.reset() })
	window.OnClosed(browser.reset)
	return page.LoadURL(start)
}

func formatRestartBlocker(b store.DesktopRestartBlocker, now time.Time) string {
	label := strings.TrimSpace(b.AgentName)
	if label == "" {
		label = b.RunID
	}
	var parts []string
	parts = append(parts, fmt.Sprintf("  - [%s] %s", b.Status, label))
	if b.StartedAt != "" {
		if ts, err := time.Parse(time.RFC3339Nano, b.StartedAt); err == nil {
			elapsed := max(now.Sub(ts).Truncate(time.Second), 0)
			parts = append(parts, fmt.Sprintf("(%s)", elapsed))
		}
	}
	if summary := strings.Join(strings.Fields(b.Input), " "); summary != "" {
		runes := []rune(summary)
		if len(runes) > 60 {
			summary = string(runes[:60]) + "…"
		}
		parts = append(parts, summary)
	}
	return strings.Join(parts, " ")
}
