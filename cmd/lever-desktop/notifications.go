package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"

	"github.com/egoist/mygo"
)

type NotificationTarget struct {
	Kind    string `json:"kind,omitempty"`
	ChatID  string `json:"chatId,omitempty"`
	TopicID string `json:"topicId,omitempty"`
	RunID   string `json:"runId,omitempty"`
	TaskID  string `json:"taskId,omitempty"`
	Section string `json:"section,omitempty"`
}

// Notifications delivers Agent and task notifications and holds a click until
// the page can navigate, including a click that launched or restored the app on macOS.
type Notifications struct {
	mu         sync.Mutex
	clicked    *NotificationTarget
	seen       map[string]struct{}
	mainWindow func() *mygo.Window
	showMain   func()
}

var agentNotificationClicked = mygo.NewEvent[struct{}]("lever:agent-notification-clicked")

const (
	agentNotificationPrefix = "lever-agent/"
	taskNotificationPrefix  = "lever-task/"
)

func (n *Notifications) setWindowHooks(mainWindow func() *mygo.Window, showMain func()) {
	n.mu.Lock()
	n.mainWindow = mainWindow
	n.showMain = showMain
	n.mu.Unlock()
}

func (n *Notifications) markSeen(id string) bool {
	if id == "" {
		return false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.seen == nil {
		n.seen = make(map[string]struct{})
	}
	if _, ok := n.seen[id]; ok {
		return true
	}
	if len(n.seen) > 2000 {
		clear(n.seen)
	}
	n.seen[id] = struct{}{}
	return false
}

func (*Notifications) Supported() bool { return mygo.NotificationsSupported() }

func (n *Notifications) Show(ctx context.Context, id string, target NotificationTarget, title, body string) error {
	window := mygo.CallerWindow(ctx)
	if window == nil || (window.IsVisible() && window.IsFocused() && mygo.App.IsActive()) || !mygo.NotificationsSupported() {
		return nil
	}
	if n.markSeen(id) {
		return nil
	}
	return n.deliver(ctx, id, target, title, body)
}

// showBackground delivers an OS notification from the Go tray monitor when the
// main window is hidden, unfocused, or has not yet been created (--background).
func (n *Notifications) showBackground(id string, target NotificationTarget, title, body string) {
	if !mygo.NotificationsSupported() {
		return
	}
	n.mu.Lock()
	getMain := n.mainWindow
	n.mu.Unlock()
	if getMain != nil {
		if win := getMain(); win != nil && !win.IsDestroyed() && win.IsVisible() && win.IsFocused() && mygo.App.IsActive() {
			return
		}
	}
	if n.markSeen(id) {
		return
	}
	_ = n.deliver(context.Background(), id, target, title, body)
}

func (n *Notifications) deliver(ctx context.Context, id string, target NotificationTarget, title, body string) error {
	// Keep the destination in the ID so clicks can survive a desktop restart.
	notificationID := agentNotificationPrefix + strings.Join([]string{target.ChatID, target.TopicID, target.RunID, id}, "/")
	if target.Kind == "task" && target.TaskID != "" {
		notificationID = taskNotificationPrefix + strings.Join([]string{target.TaskID, id}, "/")
	}
	notification := mygo.NewNotification(mygo.NotificationOptions{
		ID:    notificationID,
		Title: title,
		Body:  body,
	})
	err := notification.ShowContext(ctx)
	if errors.Is(err, mygo.ErrNotificationsDenied) {
		return nil
	}
	if err != nil && ctx.Err() == nil {
		slog.Warn("show notification", "error", err)
	}
	return err
}

func (n *Notifications) queueTarget(target NotificationTarget) {
	n.mu.Lock()
	cp := target
	n.clicked = &cp
	n.mu.Unlock()
}

func (n *Notifications) TakeClick() *NotificationTarget {
	n.mu.Lock()
	defer n.mu.Unlock()
	target := n.clicked
	n.clicked = nil
	return target
}

func (n *Notifications) open(id string) {
	var target *NotificationTarget
	if value, ok := strings.CutPrefix(id, taskNotificationPrefix); ok {
		parts := strings.SplitN(value, "/", 2)
		if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
			target = &NotificationTarget{Kind: "task", TaskID: parts[0]}
		}
	} else if value, ok := strings.CutPrefix(id, agentNotificationPrefix); ok {
		parts := strings.Split(value, "/")
		if len(parts) == 4 && parts[0] != "" && parts[2] != "" && parts[3] != "" {
			target = &NotificationTarget{Kind: "chat", ChatID: parts[0], TopicID: parts[1], RunID: parts[2]}
		}
	}
	if target == nil {
		return
	}
	n.queueTarget(*target)

	mygo.NewNotification(mygo.NotificationOptions{ID: id}).Close()

	n.mu.Lock()
	getMain := n.mainWindow
	showMain := n.showMain
	n.mu.Unlock()

	if showMain != nil {
		showMain()
	}
	mygo.RunOnMain(func() {
		var window *mygo.Window
		if getMain != nil {
			window = getMain()
		}
		if window == nil {
			if windows := mygo.Windows(); len(windows) > 0 {
				window = windows[0]
			}
		}
		if window != nil && !window.IsDestroyed() {
			if window.IsMinimized() {
				window.Restore()
			}
			window.Show()
			window.Focus()
			_ = agentNotificationClicked.Emit(window, struct{}{})
		}
	})
}
