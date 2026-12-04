package main

import (
	"context"
	"errors"
	"strings"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
)

// Appearance applies the workbench's language and theme to native controls.
// Only the desktop's trusted local page can call this bound service.
type Appearance struct{}

func (*Appearance) SetLanguage(language string) error {
	if language != "zh-CN" && language != "en-US" {
		return errors.New("unsupported language")
	}
	mygo.App.SetLocale(language)
	return nil
}

func (*Appearance) SetWindowButtonsTheme(ctx context.Context, dark bool) {
	if window := mygo.CallerWindow(ctx); window != nil {
		theme := mygo.ThemeLight
		if dark {
			theme = mygo.ThemeDark
		}
		window.SetWindowButtonsTheme(theme)
	}
}

func isChineseLocale() bool {
	return strings.HasPrefix(mygo.App.Locale(), "zh")
}

type desktopText struct {
	startError          string
	chooseDirectory     string
	checkForUpdates     string
	trayOpenLever       string
	trayQuickPanel      string
	trayKeepAwake       string
	trayUpdateAvailable string
	trayRestartToUpdate string
	traySettings        string
	trayQuit            string
}

func nativeText() desktopText {
	if isChineseLocale() {
		return desktopText{
			startError:          "无法启动 Lever",
			chooseDirectory:     "选择工作目录",
			checkForUpdates:     "检查更新…",
			trayOpenLever:       "打开 Lever",
			trayQuickPanel:      "快速面板",
			trayKeepAwake:       "保持电脑唤醒",
			trayUpdateAvailable: "发现新版本 %s…",
			trayRestartToUpdate: "重启并更新至 %s",
			traySettings:        "设置…",
			trayQuit:            "退出 Lever",
		}
	}
	return desktopText{
		startError:          "Unable to start Lever",
		chooseDirectory:     "Choose working directory",
		checkForUpdates:     "Check for Updates…",
		trayOpenLever:       "Open Lever",
		trayQuickPanel:      "Quick Panel",
		trayKeepAwake:       "Keep Mac Awake",
		trayUpdateAvailable: "Update Available (%s)…",
		trayRestartToUpdate: "Restart to Update (%s)",
		traySettings:        "Settings…",
		trayQuit:            "Quit Lever",
	}
}

func notificationTitleForKind(kind string) string {
	if isChineseLocale() {
		switch kind {
		case "approval":
			return "Agent 等待审批"
		case "input":
			return "Agent 等待你的回复"
		case "failed":
			return "Agent 运行失败"
		case "unknown":
			return "Agent 状态需要确认"
		default:
			return "Agent 已完成回复"
		}
	}
	switch kind {
	case "approval":
		return "Agent awaiting approval"
	case "input":
		return "Agent waiting for your input"
	case "failed":
		return "Agent run failed"
	case "unknown":
		return "Agent status needs review"
	default:
		return "Agent finished replying"
	}
}
