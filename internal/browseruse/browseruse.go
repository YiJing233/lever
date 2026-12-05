package browseruse

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"lever/internal/device"
	"lever/internal/model"
	"lever/internal/workspace"
)

const (
	OwnerAgent = "agent"
	OwnerHuman = "human"

	maxOpenTabs        = 16
	defaultViewportW   = 1280
	defaultViewportH   = 800
	defaultIdleTimeout = 30 * time.Minute
	maxEvalResultBytes = 16 * 1024
	maxConsoleErrors   = 20
	maxWaitDuration    = 15 * time.Second
)

// ErrHumanControl indicates the user currently owns the shared browser for
// manual interaction (e.g. signing in, 2FA, or solving a challenge).
var ErrHumanControl = errors.New("human control is active; pause and ask the user to hand back browser control before acting")

// LookOptions controls a browser_look observation.
type LookOptions struct {
	SessionID   string
	TabID       string
	Screenshot  bool
	MaxElements int
	IncludeText *bool
}

// LookElement is one interactive element discovered in the current page snapshot.
type LookElement struct {
	Ref         string   `json:"ref"`
	Role        string   `json:"role"`
	Name        string   `json:"name,omitempty"`
	Value       string   `json:"value,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	Href        string   `json:"href,omitempty"`
	Type        string   `json:"type,omitempty"`
	Checked     *bool    `json:"checked,omitempty"`
	Disabled    bool     `json:"disabled,omitempty"`
	InViewport  bool     `json:"inViewport,omitempty"`
	Options     []string `json:"options,omitempty"`
}

// LookResult is returned by Manager.Look.
type LookResult struct {
	TabID          string                `json:"tabId"`
	URL            string                `json:"url"`
	Title          string                `json:"title"`
	Owner          string                `json:"owner"`
	Epoch          uint64                `json:"epoch"`
	Tabs           []model.BrowserUseTab `json:"tabs"`
	Elements       []LookElement         `json:"elements"`
	Truncated      bool                  `json:"truncated,omitempty"`
	TextExcerpt    string                `json:"textExcerpt,omitempty"`
	ConsoleErrors  []string              `json:"consoleErrors,omitempty"`
	LastDialog     string                `json:"lastDialog,omitempty"`
	ScreenshotJPEG []byte                `json:"-"`
}

// ActOptions controls a browser_act operation.
type ActOptions struct {
	SessionID string
	TabID     string
	Action    string
	URL       string
	Ref       string
	X         *float64
	Y         *float64
	Text      string
	Key       string
	Value     string
	DeltaY    *float64
	Script    string
	WaitMs    int
}

// ActResult is returned by Manager.Act.
type ActResult struct {
	OK      bool                  `json:"ok"`
	Action  string                `json:"action"`
	TabID   string                `json:"tabId,omitempty"`
	URL     string                `json:"url,omitempty"`
	Title   string                `json:"title,omitempty"`
	Owner   string                `json:"owner"`
	Epoch   uint64                `json:"epoch"`
	Message string                `json:"message,omitempty"`
	Value   string                `json:"value,omitempty"`
	Tabs    []model.BrowserUseTab `json:"tabs,omitempty"`
}

// Manager owns a single shared persistent Chromium process for a Lever host.
// All Agents share the persistent profile (cookies & logins) while each Lever
// session gets its own dedicated page tab by default.
type Manager struct {
	profileDir   string
	blockedPorts func() []int
	findBinary   func() string
	idleTimeout  time.Duration

	mu           sync.Mutex
	closed       bool
	cmd          *exec.Cmd
	browserWS    string
	exited       chan struct{}
	devtoolsHost string
	devtoolsPort int
	owner        string
	epoch        uint64
	sessionTabs  map[string]string
	tabConns     map[string]*cdpClient
	streams      int
	lastUsed     time.Time
	idleTimer    *time.Timer
	onChange     func()
}

// New creates a shared host browser manager storing its Chromium user-data-dir at profileDir.
func New(profileDir string, blockedPorts func() []int, onChange func()) *Manager {
	return &Manager{
		profileDir:   profileDir,
		blockedPorts: blockedPorts,
		findBinary:   workspace.FindHeadlessBrowser,
		idleTimeout:  defaultIdleTimeout,
		owner:        OwnerAgent,
		epoch:        1,
		sessionTabs:  map[string]string{},
		tabConns:     map[string]*cdpClient{},
		onChange:     onChange,
	}
}

func (m *Manager) notifyChange() {
	if m.onChange != nil {
		m.onChange()
	}
}

func (m *Manager) allBlockedPortsLocked() []int {
	var out []int
	if m.blockedPorts != nil {
		out = append(out, m.blockedPorts()...)
	}
	if m.devtoolsPort > 0 {
		out = append(out, m.devtoolsPort)
	}
	return out
}

// ValidateURL verifies that raw is an http(s) URL (or optional about:blank)
// without embedded credentials and not targeting any blocked loopback port.
func ValidateURL(raw string, allowBlank bool, blockedPorts ...int) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "about:blank" {
		if allowBlank {
			return "about:blank", nil
		}
		return "", errors.New("URL is required")
	}
	if len(trimmed) > 8192 || strings.ContainsAny(trimmed, "\x00\r\n") {
		return "", errors.New("invalid URL")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", errors.New("invalid URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("unsupported URL scheme %q (only http and https are allowed)", u.Scheme)
	}
	if u.Hostname() == "" || u.User != nil {
		return "", errors.New("URL must include a host without embedded credentials")
	}
	if isLoopbackHost(u.Hostname()) {
		port, _ := strconv.Atoi(u.Port())
		if port == 0 {
			if scheme == "https" {
				port = 443
			} else {
				port = 80
			}
		}
		for _, bp := range blockedPorts {
			if bp > 0 && port == bp {
				return "", fmt.Errorf("navigation to internal loopback port %d is blocked", port)
			}
		}
	}
	return u.String(), nil
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// Status reports current availability, running state, ownership, and open tabs.
func (m *Manager) Status(ctx context.Context, enabled bool) model.BrowserUseStatus {
	bin := m.findBinary()
	m.mu.Lock()
	running := m.cmd != nil && m.devtoolsHost != ""
	host := m.devtoolsHost
	owner := m.owner
	epoch := m.epoch
	m.mu.Unlock()

	tabs := []model.BrowserUseTab{}
	if running {
		if listed, err := fetchPageTargets(ctx, host); err == nil {
			for _, t := range listed {
				tabs = append(tabs, model.BrowserUseTab{ID: t.ID, URL: t.URL, Title: t.Title})
			}
		}
	}
	return model.BrowserUseStatus{
		Enabled:     enabled,
		Available:   bin != "",
		BrowserPath: bin,
		Running:     running,
		Owner:       owner,
		Epoch:       epoch,
		Tabs:        tabs,
	}
}

// SetOwner switches cooperative control between "agent" and "human", bumping
// the epoch to invalidate stale element refs.
func (m *Manager) SetOwner(owner string) (string, uint64, error) {
	owner = strings.ToLower(strings.TrimSpace(owner))
	if owner != OwnerAgent && owner != OwnerHuman {
		return "", 0, errors.New(`owner must be "agent" or "human"`)
	}
	m.mu.Lock()
	changed := m.owner != owner
	if changed {
		m.owner = owner
		m.epoch++
	}
	outOwner, outEpoch := m.owner, m.epoch
	m.mu.Unlock()
	if changed {
		m.notifyChange()
	}
	return outOwner, outEpoch, nil
}

// OwnerSnapshot returns the current owner and epoch.
func (m *Manager) OwnerSnapshot() (string, uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.owner, m.epoch
}

// EnsureStarted starts the shared headless Chromium process if not already running.
func (m *Manager) EnsureStarted(ctx context.Context) error {
	_, _, err := m.ensureBrowser(ctx)
	return err
}

func (m *Manager) ensureBrowser(ctx context.Context) (string, []int, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return "", nil, errors.New("browser manager is closed")
	}
	if m.cmd != nil && m.devtoolsHost != "" {
		m.touchLocked()
		host := m.devtoolsHost
		blocked := m.allBlockedPortsLocked()
		m.mu.Unlock()
		return host, blocked, nil
	}
	m.mu.Unlock()

	bin := m.findBinary()
	if bin == "" {
		return "", nil, errors.New("no Chrome/Chromium binary found on host (install Chrome or set LEVER_BROWSER_BIN)")
	}
	if err := os.MkdirAll(m.profileDir, 0o700); err != nil {
		return "", nil, fmt.Errorf("create browser profile dir: %w", err)
	}
	_ = os.Chmod(m.profileDir, 0o700)

	args := []string{
		"--headless=new",
		"--remote-debugging-port=0",
		"--remote-debugging-address=127.0.0.1",
		"--user-data-dir=" + m.profileDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-networking",
		"--disable-sync",
		"--disable-translate",
		"--metrics-recording-only",
		"--disable-blink-features=AutomationControlled",
		"--disable-features=FedCm",
		"--mute-audio",
		fmt.Sprintf("--window-size=%d,%d", defaultViewportW, defaultViewportH),
		"about:blank",
	}
	if runtime.GOOS == "linux" && os.Geteuid() == 0 {
		args = append(args, "--no-sandbox")
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return "", nil, errors.New("browser manager is closed")
	}
	if m.cmd != nil && m.devtoolsHost != "" {
		m.touchLocked()
		host := m.devtoolsHost
		blocked := m.allBlockedPortsLocked()
		m.mu.Unlock()
		return host, blocked, nil
	}
	cmd := device.Command(bin, args...)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		m.mu.Unlock()
		return "", nil, err
	}
	if err := cmd.Start(); err != nil {
		m.mu.Unlock()
		return "", nil, fmt.Errorf("start headless browser: %w", err)
	}
	wsURL, port, err := waitDevToolsURL(ctx, stderr)
	if err != nil {
		device.TerminateCommand(cmd)
		_ = cmd.Wait()
		m.mu.Unlock()
		return "", nil, fmt.Errorf("wait for browser DevTools: %w", err)
	}
	parsed, err := url.Parse(wsURL)
	if err != nil {
		device.TerminateCommand(cmd)
		_ = cmd.Wait()
		m.mu.Unlock()
		return "", nil, err
	}
	exited := make(chan struct{})
	m.cmd = cmd
	m.browserWS = wsURL
	m.exited = exited
	m.devtoolsHost = parsed.Host
	m.devtoolsPort = port
	m.touchLocked()
	blocked := m.allBlockedPortsLocked()
	m.mu.Unlock()

	go func(started *exec.Cmd, done chan struct{}) {
		_ = started.Wait()
		close(done)
		m.handleExit(started)
	}(cmd, exited)

	m.notifyChange()
	return parsed.Host, blocked, nil
}

func (m *Manager) handleExit(exited *exec.Cmd) {
	m.mu.Lock()
	if m.cmd != exited {
		m.mu.Unlock()
		return
	}
	conns := m.clearRunningLocked()
	m.mu.Unlock()
	for _, c := range conns {
		c.close()
	}
	m.notifyChange()
}

func (m *Manager) clearRunningLocked() []*cdpClient {
	if m.idleTimer != nil {
		m.idleTimer.Stop()
		m.idleTimer = nil
	}
	conns := make([]*cdpClient, 0, len(m.tabConns))
	for _, c := range m.tabConns {
		conns = append(conns, c)
	}
	m.cmd = nil
	m.browserWS = ""
	m.exited = nil
	m.devtoolsHost = ""
	m.devtoolsPort = 0
	m.owner = OwnerAgent
	m.epoch++
	clear(m.sessionTabs)
	clear(m.tabConns)
	return conns
}

func (m *Manager) touchLocked() {
	m.lastUsed = time.Now()
	if m.idleTimeout <= 0 || m.cmd == nil {
		return
	}
	if m.idleTimer != nil {
		m.idleTimer.Stop()
	}
	d := m.idleTimeout
	m.idleTimer = time.AfterFunc(d, func() {
		m.mu.Lock()
		if m.cmd == nil || m.streams > 0 || time.Since(m.lastUsed) < d {
			m.mu.Unlock()
			return
		}
		m.mu.Unlock()
		m.Stop()
	})
}

// Stop gracefully closes the running Chromium process so persistent cookies
// and storage flush to disk before terminating, keeping the profile directory.
func (m *Manager) Stop() {
	m.mu.Lock()
	cmd := m.cmd
	if cmd == nil {
		m.mu.Unlock()
		return
	}
	browserWS := m.browserWS
	exited := m.exited
	conns := m.clearRunningLocked()
	m.mu.Unlock()

	for _, c := range conns {
		c.close()
	}
	gracefulStopProcess(cmd, browserWS, exited)
	m.notifyChange()
}

// Close shuts down the manager permanently (called from App.Shutdown).
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	cmd := m.cmd
	browserWS := m.browserWS
	exited := m.exited
	conns := m.clearRunningLocked()
	m.mu.Unlock()
	for _, c := range conns {
		c.close()
	}
	if cmd != nil {
		gracefulStopProcess(cmd, browserWS, exited)
	}
}

func gracefulStopProcess(cmd *exec.Cmd, browserWS string, exited <-chan struct{}) {
	if browserWS != "" {
		cCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if ws, _, err := websocket.Dial(cCtx, browserWS, nil); err == nil {
			_ = ws.Write(cCtx, websocket.MessageText, []byte(`{"id":1,"method":"Browser.close"}`))
			_, _, _ = ws.Read(cCtx)
			_ = ws.Close(websocket.StatusNormalClosure, "")
		}
		cancel()
	}
	if exited != nil {
		select {
		case <-exited:
			return
		case <-time.After(3 * time.Second):
		}
	}
	device.TerminateCommand(cmd)
	if exited != nil {
		select {
		case <-exited:
		case <-time.After(2 * time.Second):
		}
	}
}

// CreateTab opens a new page tab inside the shared host browser.
func (m *Manager) CreateTab(ctx context.Context, rawURL string) (model.BrowserUseTab, error) {
	host, blocked, err := m.ensureBrowser(ctx)
	if err != nil {
		return model.BrowserUseTab{}, err
	}
	targetURL, err := ValidateURL(rawURL, true, blocked...)
	if err != nil {
		return model.BrowserUseTab{}, err
	}
	existing, err := fetchPageTargets(ctx, host)
	if err != nil {
		return model.BrowserUseTab{}, err
	}
	if len(existing) >= maxOpenTabs {
		return model.BrowserUseTab{}, fmt.Errorf("too many open browser tabs (limit %d); close unused tabs first", maxOpenTabs)
	}
	created, err := openPageTarget(ctx, host, targetURL)
	if err != nil {
		return model.BrowserUseTab{}, err
	}
	m.notifyChange()
	return model.BrowserUseTab{ID: created.ID, URL: created.URL, Title: created.Title}, nil
}

// CloseTab closes a specific page tab by target ID.
func (m *Manager) CloseTab(ctx context.Context, tabID string) error {
	tabID = strings.TrimSpace(tabID)
	if tabID == "" {
		return errors.New("tab ID is required")
	}
	m.mu.Lock()
	host := m.devtoolsHost
	conn := m.tabConns[tabID]
	delete(m.tabConns, tabID)
	for sid, tid := range m.sessionTabs {
		if tid == tabID {
			delete(m.sessionTabs, sid)
		}
	}
	m.mu.Unlock()
	if conn != nil {
		conn.close()
	}
	if host == "" {
		return nil
	}
	if err := closePageTarget(ctx, host, tabID); err != nil {
		return err
	}
	m.notifyChange()
	return nil
}

func (m *Manager) resolveTab(ctx context.Context, host, sessionID, requestedTabID string) (pageTarget, []model.BrowserUseTab, error) {
	targets, err := fetchPageTargets(ctx, host)
	if err != nil {
		return pageTarget{}, nil, err
	}
	toModel := func(list []pageTarget) []model.BrowserUseTab {
		out := make([]model.BrowserUseTab, 0, len(list))
		for _, t := range list {
			out = append(out, model.BrowserUseTab{ID: t.ID, URL: t.URL, Title: t.Title})
		}
		return out
	}
	byID := make(map[string]pageTarget, len(targets))
	for _, t := range targets {
		byID[t.ID] = t
	}
	if id := strings.TrimSpace(requestedTabID); id != "" {
		t, ok := byID[id]
		if !ok {
			return pageTarget{}, toModel(targets), fmt.Errorf("browser tab %q not found", id)
		}
		if sessionID != "" {
			m.mu.Lock()
			m.sessionTabs[sessionID] = t.ID
			m.mu.Unlock()
		}
		return t, toModel(targets), nil
	}
	if sessionID != "" {
		m.mu.Lock()
		existingID := m.sessionTabs[sessionID]
		claimed := map[string]bool{}
		for sid, tid := range m.sessionTabs {
			if sid != sessionID {
				claimed[tid] = true
			}
		}
		m.mu.Unlock()
		if existingID != "" {
			if t, ok := byID[existingID]; ok {
				return t, toModel(targets), nil
			}
		}
		// Reuse an unclaimed tab (preferring about:blank) so the initial tab isn't wasted.
		for _, t := range targets {
			if !claimed[t.ID] && (t.URL == "" || t.URL == "about:blank") {
				m.mu.Lock()
				m.sessionTabs[sessionID] = t.ID
				m.mu.Unlock()
				return t, toModel(targets), nil
			}
		}
		if len(targets) >= maxOpenTabs {
			return pageTarget{}, toModel(targets), fmt.Errorf("too many open browser tabs (limit %d); close unused tabs first", maxOpenTabs)
		}
		created, err := openPageTarget(ctx, host, "about:blank")
		if err != nil {
			return pageTarget{}, toModel(targets), err
		}
		m.mu.Lock()
		m.sessionTabs[sessionID] = created.ID
		m.mu.Unlock()
		targets = append(targets, created)
		m.notifyChange()
		return created, toModel(targets), nil
	}
	if len(targets) > 0 {
		return targets[0], toModel(targets), nil
	}
	created, err := openPageTarget(ctx, host, "about:blank")
	if err != nil {
		return pageTarget{}, nil, err
	}
	return created, []model.BrowserUseTab{{ID: created.ID, URL: created.URL, Title: created.Title}}, nil
}

func (m *Manager) tabClient(ctx context.Context, target pageTarget) (*cdpClient, error) {
	m.mu.Lock()
	if existing := m.tabConns[target.ID]; existing != nil && existing.alive() {
		m.touchLocked()
		m.mu.Unlock()
		return existing, nil
	}
	m.mu.Unlock()

	client, err := dialCDPClient(ctx, target.WebSocketDebuggerURL)
	if err != nil {
		return nil, err
	}
	_, _ = client.call(ctx, "Page.enable", nil)
	_, _ = client.call(ctx, "Runtime.enable", nil)
	_, _ = client.call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width":             defaultViewportW,
		"height":            defaultViewportH,
		"deviceScaleFactor": 1,
		"mobile":            false,
	})

	m.mu.Lock()
	if prev := m.tabConns[target.ID]; prev != nil && prev.alive() {
		m.mu.Unlock()
		client.close()
		return prev, nil
	}
	m.tabConns[target.ID] = client
	m.touchLocked()
	m.mu.Unlock()
	return client, nil
}

// Look observes the active tab's interactive snapshot, console errors, and optional screenshot.
func (m *Manager) Look(ctx context.Context, opts LookOptions) (LookResult, error) {
	host, _, err := m.ensureBrowser(ctx)
	if err != nil {
		return LookResult{}, err
	}
	target, tabs, err := m.resolveTab(ctx, host, opts.SessionID, opts.TabID)
	if err != nil {
		return LookResult{}, err
	}
	client, err := m.tabClient(ctx, target)
	if err != nil {
		return LookResult{}, err
	}
	owner, epoch := m.OwnerSnapshot()
	maxEl := opts.MaxElements
	if maxEl <= 0 {
		maxEl = 120
	} else if maxEl > 250 {
		maxEl = 250
	}
	includeText := true
	if opts.IncludeText != nil {
		includeText = *opts.IncludeText
	}
	snap, err := client.snapshot(ctx, epoch, maxEl, includeText)
	if err != nil {
		return LookResult{}, err
	}
	res := LookResult{
		TabID:         target.ID,
		URL:           snap.URL,
		Title:         snap.Title,
		Owner:         owner,
		Epoch:         epoch,
		Tabs:          tabs,
		Elements:      snap.Elements,
		Truncated:     snap.Truncated,
		TextExcerpt:   snap.Text,
		ConsoleErrors: client.recentConsoleErrors(),
		LastDialog:    client.lastDialog(),
	}
	if res.URL == "" {
		res.URL = target.URL
	}
	if res.Title == "" {
		res.Title = target.Title
	}
	if opts.Screenshot {
		raw, err := client.call(ctx, "Page.captureScreenshot", map[string]any{
			"format":  "jpeg",
			"quality": 68,
		})
		if err == nil {
			var shot struct {
				Data string `json:"data"`
			}
			if json.Unmarshal(raw, &shot) == nil && shot.Data != "" {
				if jpg, decErr := base64.StdEncoding.DecodeString(shot.Data); decErr == nil {
					res.ScreenshotJPEG = jpg
				}
			}
		}
	}
	return res, nil
}

// Act performs one interaction against the shared host browser unless human control is active.
func (m *Manager) Act(ctx context.Context, opts ActOptions) (ActResult, error) {
	action := strings.ToLower(strings.TrimSpace(opts.Action))
	owner, epoch := m.OwnerSnapshot()
	if action == "tabs" {
		status := m.Status(ctx, true)
		return ActResult{OK: true, Action: action, Owner: status.Owner, Epoch: status.Epoch, Tabs: status.Tabs}, nil
	}
	if owner == OwnerHuman {
		return ActResult{OK: false, Action: action, Owner: owner, Epoch: epoch}, ErrHumanControl
	}
	host, blocked, err := m.ensureBrowser(ctx)
	if err != nil {
		return ActResult{}, err
	}

	switch action {
	case "new_tab":
		tab, err := m.CreateTab(ctx, opts.URL)
		if err != nil {
			return ActResult{}, err
		}
		if opts.SessionID != "" {
			m.mu.Lock()
			m.sessionTabs[opts.SessionID] = tab.ID
			m.mu.Unlock()
		}
		if tab.URL != "" && tab.URL != "about:blank" {
			time.Sleep(350 * time.Millisecond)
		}
		tabs := m.Status(ctx, true).Tabs
		return ActResult{OK: true, Action: action, TabID: tab.ID, URL: tab.URL, Title: tab.Title, Owner: owner, Epoch: epoch, Tabs: tabs}, nil

	case "close_tab":
		tabID := strings.TrimSpace(opts.TabID)
		if tabID == "" && opts.SessionID != "" {
			m.mu.Lock()
			tabID = m.sessionTabs[opts.SessionID]
			m.mu.Unlock()
		}
		if tabID == "" {
			return ActResult{}, errors.New("tabId is required to close a tab")
		}
		if err := m.CloseTab(ctx, tabID); err != nil {
			return ActResult{}, err
		}
		tabs := m.Status(ctx, true).Tabs
		return ActResult{OK: true, Action: action, TabID: tabID, Owner: owner, Epoch: epoch, Tabs: tabs, Message: "tab closed"}, nil
	}

	target, _, err := m.resolveTab(ctx, host, opts.SessionID, opts.TabID)
	if err != nil {
		return ActResult{}, err
	}
	client, err := m.tabClient(ctx, target)
	if err != nil {
		return ActResult{}, err
	}

	// Re-check ownership right before executing a mutating action.
	owner, epoch = m.OwnerSnapshot()
	if owner == OwnerHuman {
		return ActResult{OK: false, Action: action, TabID: target.ID, Owner: owner, Epoch: epoch}, ErrHumanControl
	}

	var value, message string
	switch action {
	case "open", "navigate":
		dest, err := ValidateURL(opts.URL, false, blocked...)
		if err != nil {
			return ActResult{}, err
		}
		if err := client.navigateAndWait(ctx, dest); err != nil {
			return ActResult{}, err
		}
		m.notifyChange()

	case "back":
		if _, err := client.evalJSON(ctx, `history.back()`); err != nil {
			return ActResult{}, err
		}
		sleepCtx(ctx, 250*time.Millisecond)

	case "forward":
		if _, err := client.evalJSON(ctx, `history.forward()`); err != nil {
			return ActResult{}, err
		}
		sleepCtx(ctx, 250*time.Millisecond)

	case "reload":
		if _, err := client.call(ctx, "Page.reload", nil); err != nil {
			return ActResult{}, err
		}
		sleepCtx(ctx, 350*time.Millisecond)

	case "click":
		var x, y float64
		if ref := normalizeRef(opts.Ref); ref != "" {
			pt, err := client.resolveRefCenter(ctx, epoch, ref)
			if err != nil {
				return ActResult{}, err
			}
			x, y = pt.X, pt.Y
		} else if opts.X != nil && opts.Y != nil {
			x, y = *opts.X, *opts.Y
		} else {
			return ActResult{}, errors.New("click requires ref (e.g. e1) or x and y coordinates")
		}
		if err := client.clickAt(ctx, x, y); err != nil {
			return ActResult{}, err
		}
		sleepCtx(ctx, 180*time.Millisecond)

	case "fill":
		ref := normalizeRef(opts.Ref)
		if ref == "" {
			return ActResult{}, errors.New("fill requires ref (e.g. e2)")
		}
		if err := client.focusAndClearRef(ctx, epoch, ref); err != nil {
			return ActResult{}, err
		}
		if opts.Text != "" {
			if _, err := client.call(ctx, "Input.insertText", map[string]any{"text": opts.Text}); err != nil {
				return ActResult{}, err
			}
		}

	case "type":
		if ref := normalizeRef(opts.Ref); ref != "" {
			pt, err := client.resolveRefCenter(ctx, epoch, ref)
			if err != nil {
				return ActResult{}, err
			}
			if err := client.clickAt(ctx, pt.X, pt.Y); err != nil {
				return ActResult{}, err
			}
		}
		if _, err := client.call(ctx, "Input.insertText", map[string]any{"text": opts.Text}); err != nil {
			return ActResult{}, err
		}

	case "press":
		if strings.TrimSpace(opts.Key) == "" {
			return ActResult{}, errors.New("press requires key (e.g. Enter, Tab, Escape)")
		}
		if err := client.pressKey(ctx, opts.Key); err != nil {
			return ActResult{}, err
		}
		sleepCtx(ctx, 150*time.Millisecond)

	case "select":
		ref := normalizeRef(opts.Ref)
		if ref == "" {
			return ActResult{}, errors.New("select requires ref (e.g. e3)")
		}
		selVal := opts.Value
		if selVal == "" {
			selVal = opts.Text
		}
		if err := client.selectOption(ctx, epoch, ref, selVal); err != nil {
			return ActResult{}, err
		}

	case "scroll":
		dy := 600.0
		if opts.DeltaY != nil {
			dy = *opts.DeltaY
		}
		if _, err := client.call(ctx, "Input.dispatchMouseEvent", map[string]any{
			"type":   "mouseWheel",
			"x":      float64(defaultViewportW) / 2,
			"y":      float64(defaultViewportH) / 2,
			"deltaX": 0,
			"deltaY": dy,
		}); err != nil {
			return ActResult{}, err
		}
		sleepCtx(ctx, 120*time.Millisecond)

	case "wait":
		dur := time.Duration(opts.WaitMs) * time.Millisecond
		if dur <= 0 {
			if opts.Text != "" {
				dur = 5 * time.Second
			} else {
				dur = time.Second
			}
		}
		if dur > maxWaitDuration {
			dur = maxWaitDuration
		}
		if opts.Text != "" {
			if err := client.waitForText(ctx, opts.Text, dur); err != nil {
				return ActResult{}, err
			}
			message = fmt.Sprintf("matched text %q", opts.Text)
		} else {
			sleepCtx(ctx, dur)
		}

	case "eval":
		expr := strings.TrimSpace(opts.Script)
		if expr == "" {
			return ActResult{}, errors.New("eval requires script")
		}
		if len(expr) > 32*1024 {
			return ActResult{}, errors.New("script exceeds 32 KiB limit")
		}
		out, err := client.evalValue(ctx, expr)
		if err != nil {
			return ActResult{}, err
		}
		if len(out) > maxEvalResultBytes {
			out = out[:maxEvalResultBytes] + "…(truncated)"
		}
		value = out

	default:
		return ActResult{}, fmt.Errorf("unsupported browser action %q", opts.Action)
	}

	curURL, curTitle := client.location(ctx)
	if curURL == "" {
		curURL = target.URL
	}
	// Block post-click/redirect navigation to internal Lever/DevTools loopback ports.
	if curURL != "" && curURL != "about:blank" {
		if _, vErr := ValidateURL(curURL, true, blocked...); vErr != nil {
			_, _ = client.call(ctx, "Page.stopLoading", nil)
			_, _ = client.call(ctx, "Page.navigate", map[string]any{"url": "about:blank"})
			return ActResult{}, vErr
		}
	}
	return ActResult{
		OK:      true,
		Action:  action,
		TabID:   target.ID,
		URL:     curURL,
		Title:   curTitle,
		Owner:   owner,
		Epoch:   epoch,
		Message: message,
		Value:   value,
	}, nil
}

func normalizeRef(raw string) string {
	return strings.TrimPrefix(strings.TrimSpace(raw), "@")
}

func sleepCtx(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

type pageTarget struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	URL                  string `json:"url"`
	Title                string `json:"title"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

func waitDevToolsURL(ctx context.Context, stderr io.Reader) (string, int, error) {
	ch := make(chan string, 1)
	go func() {
		r := bufio.NewReader(stderr)
		found := false
		for {
			line, err := r.ReadString('\n')
			if !found && strings.Contains(line, "ws://127.0.0.1:") {
				idx := strings.Index(line, "ws://127.0.0.1:")
				wsURL := strings.Fields(line[idx:])[0]
				found = true
				select {
				case ch <- wsURL:
				default:
				}
				_, _ = io.Copy(io.Discard, r)
				return
			}
			if err != nil {
				return
			}
		}
	}()
	timer := time.NewTimer(12 * time.Second)
	defer timer.Stop()
	select {
	case wsURL := <-ch:
		u, err := url.Parse(wsURL)
		if err != nil {
			return "", 0, err
		}
		port, _ := strconv.Atoi(u.Port())
		return wsURL, port, nil
	case <-timer.C:
		return "", 0, errors.New("timed out waiting for DevTools URL")
	case <-ctx.Done():
		return "", 0, ctx.Err()
	}
}

func fetchPageTargets(ctx context.Context, host string) ([]pageTarget, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+host+"/json/list", nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 4 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var all []pageTarget
	if err := json.NewDecoder(resp.Body).Decode(&all); err != nil {
		return nil, err
	}
	pages := make([]pageTarget, 0, len(all))
	for _, t := range all {
		if t.Type == "page" && t.ID != "" && t.WebSocketDebuggerURL != "" {
			pages = append(pages, t)
		}
	}
	return pages, nil
}

func openPageTarget(ctx context.Context, host, targetURL string) (pageTarget, error) {
	endpoint := "http://" + host + "/json/new?" + url.QueryEscape(targetURL)
	client := &http.Client{Timeout: 5 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, nil)
	if err != nil {
		return pageTarget{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return pageTarget{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusMethodNotAllowed {
		req2, _ := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		resp2, err := client.Do(req2)
		if err != nil {
			return pageTarget{}, err
		}
		defer resp2.Body.Close()
		resp = resp2
	}
	if resp.StatusCode >= 400 {
		return pageTarget{}, fmt.Errorf("create browser tab failed: HTTP %d", resp.StatusCode)
	}
	var out pageTarget
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return pageTarget{}, err
	}
	return out, nil
}

func closePageTarget(ctx context.Context, host, tabID string) error {
	endpoint := "http://" + host + "/json/close/" + url.PathEscape(tabID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 4 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// ServeStream attaches an independent CDP screencast WebSocket to the selected
// tab so Web, Desktop, and paired mobile/remote clients can watch live and
// interact when human takeover is active.
func (m *Manager) ServeStream(ctx context.Context, clientWS *websocket.Conn, tabID string, width, height int) error {
	host, blocked, err := m.ensureBrowser(ctx)
	if err != nil {
		_ = writeStreamJSON(ctx, clientWS, streamServerMsg{Type: "error", Error: err.Error()})
		return err
	}
	if width < 320 || width > 2560 {
		width = defaultViewportW
	}
	if height < 240 || height > 2560 {
		height = defaultViewportH
	}
	target, _, err := m.resolveTab(ctx, host, "", tabID)
	if err != nil {
		_ = writeStreamJSON(ctx, clientWS, streamServerMsg{Type: "error", Error: err.Error()})
		return err
	}

	m.mu.Lock()
	m.streams++
	m.touchLocked()
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.streams--
		m.touchLocked()
		m.mu.Unlock()
	}()

	cdpConn, _, err := websocket.Dial(ctx, target.WebSocketDebuggerURL, nil)
	if err != nil {
		_ = writeStreamJSON(ctx, clientWS, streamServerMsg{Type: "error", Error: err.Error()})
		return err
	}
	defer cdpConn.CloseNow()
	cdpConn.SetReadLimit(32 << 20)
	clientWS.SetReadLimit(4 << 20)

	s := &streamSession{
		mgr:     m,
		cdp:     cdpConn,
		client:  clientWS,
		tabID:   target.ID,
		blocked: blocked,
		pending: map[int64]chan cdpReply{},
		width:   width,
		height:  height,
	}

	readErr := make(chan error, 1)
	go func() {
		readErr <- s.readCDPLoop(ctx)
	}()

	_, _ = s.call(ctx, "Page.enable", nil)
	_, _ = s.call(ctx, "Page.startScreencast", map[string]any{
		"format":        "jpeg",
		"quality":       70,
		"maxWidth":      width,
		"maxHeight":     height,
		"everyNthFrame": 1,
	})
	owner, epoch := m.OwnerSnapshot()
	s.sendJSON(ctx, streamServerMsg{
		Type:   "ready",
		TabID:  target.ID,
		URL:    target.URL,
		Title:  target.Title,
		Width:  defaultViewportW,
		Height: defaultViewportH,
		Owner:  owner,
		Epoch:  epoch,
	})
	// Push one immediate still frame so idle pages appear right away.
	go s.pushStillFrame(ctx)

	clientErr := make(chan error, 1)
	go func() {
		for {
			_, raw, err := clientWS.Read(ctx)
			if err != nil {
				clientErr <- err
				return
			}
			var msg streamClientMsg
			if json.Unmarshal(raw, &msg) != nil {
				continue
			}
			s.handleClientMsg(ctx, msg)
		}
	}()

	select {
	case err := <-clientErr:
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	case err := <-readErr:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
