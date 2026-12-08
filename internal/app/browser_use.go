package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/coder/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"lever/internal/browseruse"
	"lever/internal/model"
	"lever/internal/provider"
	"lever/internal/store"
)

const browserUseSettingsKey = "browser_use_settings"

func normalizeAgentScope(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", nil
	case model.AgentScopeAll:
		return model.AgentScopeAll, nil
	case model.AgentScopeSelected:
		return model.AgentScopeSelected, nil
	default:
		return "", invalid("agentScope must be 'all' or 'selected'")
	}
}

func (a *App) anyAgentHasBrowserUse(ctx context.Context) bool {
	var exists int
	err := a.Store.ReadDB().QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM agents WHERE json_extract(data,'$.profile.browserUse')=1)").Scan(&exists)
	return err == nil && exists == 1
}

func (a *App) BrowserUseSettings(ctx context.Context) (model.BrowserUseSettings, error) {
	var raw string
	err := a.Store.ReadDB().QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", browserUseSettingsKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		scope := model.AgentScopeAll
		if a.anyAgentHasBrowserUse(ctx) {
			scope = model.AgentScopeSelected
		}
		return model.BrowserUseSettings{Enabled: false, AgentScope: scope}, nil
	}
	if err != nil {
		return model.BrowserUseSettings{}, err
	}
	var cfg model.BrowserUseSettings
	if json.Unmarshal([]byte(raw), &cfg) != nil {
		return model.BrowserUseSettings{Enabled: false, AgentScope: model.AgentScopeAll}, nil
	}
	scope, err := normalizeAgentScope(cfg.AgentScope)
	if err != nil || scope == "" {
		// Preserve opt-in isolation for legacy configs that were already enabled
		// or had explicit per-Agent opt-ins before agentScope existed.
		if cfg.Enabled || a.anyAgentHasBrowserUse(ctx) {
			scope = model.AgentScopeSelected
		} else {
			scope = model.AgentScopeAll
		}
	}
	cfg.AgentScope = scope
	return cfg, nil
}

func (a *App) isBrowserUseEnabled(ctx context.Context) bool {
	cfg, err := a.BrowserUseSettings(ctx)
	return err == nil && cfg.Enabled
}

// BrowserUseReady reports whether the host's built-in shared browser is both
// enabled in settings and backed by a detected Chrome/Chromium binary.
func (a *App) BrowserUseReady(ctx context.Context) bool {
	if a.BrowserUse == nil || !a.isBrowserUseEnabled(ctx) {
		return false
	}
	return a.BrowserUse.HasBinary()
}

func (a *App) isBrowserUseEnabledForProfile(ctx context.Context, profile model.Profile) bool {
	cfg, err := a.BrowserUseSettings(ctx)
	if err != nil || !cfg.Enabled {
		return false
	}
	return cfg.AgentScope == model.AgentScopeAll || profile.BrowserUse
}

func (a *App) emitBrowserUseEvent(ctx context.Context) {
	_ = a.Store.Write(ctx, func(tx *sql.Tx) error {
		return store.Event(tx, model.Event{Type: "browser-use"})
	})
}

func (a *App) browserUseStatusWithConfig(ctx context.Context, cfg model.BrowserUseSettings) model.BrowserUseStatus {
	st := a.BrowserUse.Status(ctx, cfg.Enabled)
	st.AgentScope = cfg.AgentScope
	return st
}

func (a *App) BrowserUseStatus(ctx context.Context) (model.BrowserUseStatus, error) {
	cfg, err := a.BrowserUseSettings(ctx)
	if err != nil {
		return model.BrowserUseStatus{}, err
	}
	return a.browserUseStatusWithConfig(ctx, cfg), nil
}

func (a *App) SaveBrowserUseSettings(ctx context.Context, cfg model.BrowserUseSettings) (model.BrowserUseStatus, error) {
	scope, err := normalizeAgentScope(cfg.AgentScope)
	if err != nil {
		return model.BrowserUseStatus{}, err
	}
	if scope == "" {
		prior, err := a.BrowserUseSettings(ctx)
		if err != nil {
			return model.BrowserUseStatus{}, err
		}
		scope = prior.AgentScope
	}
	cfg.AgentScope = scope
	encoded, err := json.Marshal(cfg)
	if err != nil {
		return model.BrowserUseStatus{}, err
	}
	if err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value`, browserUseSettingsKey, string(encoded)); err != nil {
			return err
		}
		return store.Event(tx, model.Event{Type: "browser-use"})
	}); err != nil {
		return model.BrowserUseStatus{}, err
	}
	if !cfg.Enabled {
		a.BrowserUse.Stop()
	}
	a.evictRuntimeSessions(provider.EvictFilter{All: true})
	return a.browserUseStatusWithConfig(ctx, cfg), nil
}

func (a *App) StartBrowserUse(ctx context.Context) (model.BrowserUseStatus, error) {
	cfg, err := a.BrowserUseSettings(ctx)
	if err != nil {
		return model.BrowserUseStatus{}, err
	}
	if !cfg.Enabled {
		return model.BrowserUseStatus{}, invalid("Shared host browser is disabled")
	}
	if err := a.BrowserUse.EnsureStarted(ctx); err != nil {
		return model.BrowserUseStatus{}, err
	}
	a.emitBrowserUseEvent(ctx)
	return a.browserUseStatusWithConfig(ctx, cfg), nil
}

func (a *App) StopBrowserUse(ctx context.Context) (model.BrowserUseStatus, error) {
	a.BrowserUse.Stop()
	a.emitBrowserUseEvent(ctx)
	return a.BrowserUseStatus(ctx)
}

func (a *App) SetBrowserUseOwner(ctx context.Context, tabID, owner string) (model.BrowserUseStatus, error) {
	if _, _, err := a.BrowserUse.SetTabOwner(tabID, owner); err != nil {
		return model.BrowserUseStatus{}, invalid(err.Error())
	}
	a.emitBrowserUseEvent(ctx)
	return a.BrowserUseStatus(ctx)
}

func (a *App) CreateBrowserUseTab(ctx context.Context, rawURL string) (model.BrowserUseTab, error) {
	if !a.isBrowserUseEnabled(ctx) {
		return model.BrowserUseTab{}, invalid("Shared host browser is disabled")
	}
	tab, err := a.BrowserUse.CreateTab(ctx, rawURL)
	if err != nil {
		return model.BrowserUseTab{}, invalid(err.Error())
	}
	a.emitBrowserUseEvent(ctx)
	return tab, nil
}

func (a *App) CloseBrowserUseTab(ctx context.Context, tabID string) error {
	if err := a.BrowserUse.CloseTab(ctx, tabID); err != nil {
		return invalid(err.Error())
	}
	a.emitBrowserUseEvent(ctx)
	return nil
}

func (a *App) ServeBrowserUseStream(ctx context.Context, ws *websocket.Conn, tabID string, width, height int) error {
	if !a.isBrowserUseEnabled(ctx) {
		return invalid("Shared host browser is disabled")
	}
	return a.BrowserUse.ServeStream(ctx, ws, tabID, width, height)
}

// --- Built-in Lever MCP tools: browser_look and browser_act ---

type browserLookInput struct {
	TabID          string `json:"tabId,omitempty" jsonschema:"Optional tab ID from a previous browser_look or tabs call. Defaults to this conversation's dedicated tab in the shared host browser."`
	Screenshot     bool   `json:"screenshot,omitempty" jsonschema:"When true, also attach a JPEG screenshot of the current viewport."`
	Annotate       bool   `json:"annotate,omitempty" jsonschema:"When true, attach a JPEG screenshot annotated with e1/e2/... ref badges over visible interactive elements."`
	MaxElements    int    `json:"maxElements,omitempty" jsonschema:"Maximum interactive elements to list (default 120, max 250)."`
	IncludeText    *bool  `json:"includeText,omitempty" jsonschema:"Whether to include a visible page text excerpt (default true)."`
	IncludeNetwork bool   `json:"includeNetwork,omitempty" jsonschema:"When true, include recent network requests (failed 4xx/5xx and transport errors are always included by default)."`
	IncludeConsole bool   `json:"includeConsole,omitempty" jsonschema:"When true, include recent console.log/info messages in addition to errors and warnings."`
}

type browserActInput struct {
	Action      string   `json:"action" jsonschema:"One of: open, navigate, back, forward, reload, hover, click, dblclick, right_click, drag, upload, fill, type, press, select, scroll, resize, dialog, wait, eval, new_tab, close_tab, tabs."`
	TabID       string   `json:"tabId,omitempty" jsonschema:"Optional target tab ID. Defaults to this conversation's dedicated tab."`
	URL         string   `json:"url,omitempty" jsonschema:"Target http(s) URL for open, navigate, or new_tab; or URL substring to wait for when action is wait."`
	Ref         string   `json:"ref,omitempty" jsonschema:"Element ref from browser_look (e.g. e1) for hover, click, dblclick, right_click, drag source, upload, fill, type, select, or targeted scroll."`
	X           *float64 `json:"x,omitempty" jsonschema:"Viewport X coordinate for hover/click/dblclick/right_click/drag source/scroll when ref is omitted."`
	Y           *float64 `json:"y,omitempty" jsonschema:"Viewport Y coordinate for hover/click/dblclick/right_click/drag source/scroll when ref is omitted."`
	TargetRef   string   `json:"targetRef,omitempty" jsonschema:"Destination element ref for drag."`
	TargetX     *float64 `json:"targetX,omitempty" jsonschema:"Destination viewport X coordinate for drag when targetRef is omitted."`
	TargetY     *float64 `json:"targetY,omitempty" jsonschema:"Destination viewport Y coordinate for drag when targetRef is omitted."`
	Text        string   `json:"text,omitempty" jsonschema:"Text to fill/type, prompt input for dialog, or text to wait for when action is wait."`
	Key         string   `json:"key,omitempty" jsonschema:"Key or shortcut chord for press (e.g. Enter, Tab, Escape, Control+a, Meta+k, Shift+Enter)."`
	Value       string   `json:"value,omitempty" jsonschema:"Option value or label for select."`
	Files       []string `json:"files,omitempty" jsonschema:"Local file paths to attach when action is upload on a file input ref."`
	DeltaX      *float64 `json:"deltaX,omitempty" jsonschema:"Horizontal scroll delta in pixels for scroll (positive scrolls right)."`
	DeltaY      *float64 `json:"deltaY,omitempty" jsonschema:"Vertical scroll delta in pixels for scroll (positive scrolls down, default 600)."`
	Script      string   `json:"script,omitempty" jsonschema:"JavaScript expression to evaluate when action is eval (result capped at 16 KiB)."`
	WaitMs      int      `json:"waitMs,omitempty" jsonschema:"Wait duration or timeout in milliseconds for wait (max 15000)."`
	Selector    string   `json:"selector,omitempty" jsonschema:"CSS selector to wait for when action is wait."`
	NetworkIdle bool     `json:"networkIdle,omitempty" jsonschema:"Wait for inflight network requests to settle when action is wait."`
	Width       int      `json:"width,omitempty" jsonschema:"Viewport width (240..2560) for resize."`
	Height      int      `json:"height,omitempty" jsonschema:"Viewport height (240..2560) for resize."`
	Mobile      *bool    `json:"mobile,omitempty" jsonschema:"Emulate mobile viewport metrics for resize."`
	Preset      string   `json:"preset,omitempty" jsonschema:"Viewport preset for resize: desktop (1280x800), tablet (768x1024), or mobile (390x844)."`
	Accept      *bool    `json:"accept,omitempty" jsonschema:"Whether to accept (true) or dismiss (false) the next JavaScript alert/confirm/prompt when action is dialog."`
}

func (a *App) addBrowserUseTools(server *mcp.Server, owner *execution) {
	if a.BrowserUse == nil || owner == nil || !a.isBrowserUseEnabledForProfile(owner.ctx, owner.profile) {
		return
	}

	mcp.AddTool(server, &mcp.Tool{
		Name:        "browser_look",
		Description: "Inspect the current page in Lever's shared persistent host browser (logins persist across turns and runtimes; each conversation uses its own tab). Uses Chromium's Accessibility Tree across main document, shadow DOM, and iframes, returning hierarchical interactive elements with refs (e1, e2, …; password inputs masked), failed network requests, console errors, downloads, visible text excerpt, and an optional or ref-annotated JPEG screenshot.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input browserLookInput) (*mcp.CallToolResult, any, error) {
		if !a.isBrowserUseEnabledForProfile(ctx, owner.profile) {
			return nil, nil, errors.New("shared host browser is disabled for this agent")
		}
		owner.mu.Lock()
		writeDisabled := owner.run.DisableWriteTools
		owner.mu.Unlock()
		if writeDisabled {
			return nil, nil, errors.New("shared host browser tools are disabled for this turn")
		}
		res, err := a.BrowserUse.Look(ctx, browseruse.LookOptions{
			SessionID:      owner.session.ID,
			TabID:          input.TabID,
			Screenshot:     input.Screenshot,
			Annotate:       input.Annotate,
			MaxElements:    input.MaxElements,
			IncludeText:    input.IncludeText,
			IncludeNetwork: input.IncludeNetwork,
			IncludeConsole: input.IncludeConsole,
		})
		if err != nil {
			return nil, nil, err
		}
		summary := formatBrowserLookText(res)
		content := []mcp.Content{&mcp.TextContent{Text: summary}}
		if len(res.ScreenshotJPEG) > 0 {
			content = append(content, &mcp.ImageContent{
				Data:     res.ScreenshotJPEG,
				MIMEType: "image/jpeg",
			})
		}
		return &mcp.CallToolResult{Content: content}, nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "browser_act",
		Description: "Perform an action in Lever's shared persistent host browser (open/navigate, back, forward, reload, hover, click, dblclick, right_click, drag, upload, fill, type, press with modifiers, select, scroll, resize, dialog, wait for text/selector/url/networkIdle, eval, new_tab, close_tab, tabs). Use refs returned by browser_look (e.g. e1). Fails cleanly if the user has taken manual control (e.g. to sign in or pass 2FA/captcha) — pause and ask the user to hand control back.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input browserActInput) (*mcp.CallToolResult, any, error) {
		if !a.isBrowserUseEnabledForProfile(ctx, owner.profile) {
			return nil, nil, errors.New("shared host browser is disabled for this agent")
		}
		owner.mu.Lock()
		writeDisabled := owner.run.DisableWriteTools
		owner.mu.Unlock()
		if writeDisabled {
			return nil, nil, errors.New("shared host browser tools are disabled for this turn")
		}
		action := strings.ToLower(strings.TrimSpace(input.Action))
		if action != "tabs" {
			owner.mu.Lock()
			ro := a.isReadOnlyExecutionLocked(ctx, owner)
			owner.mu.Unlock()
			if ro {
				return nil, nil, errors.New("browser_act mutations are disabled in read-only mode (use browser_look or action=tabs)")
			}
		}
		res, err := a.BrowserUse.Act(ctx, browseruse.ActOptions{
			SessionID:   owner.session.ID,
			TabID:       input.TabID,
			Action:      input.Action,
			URL:         input.URL,
			Ref:         input.Ref,
			X:           input.X,
			Y:           input.Y,
			TargetRef:   input.TargetRef,
			TargetX:     input.TargetX,
			TargetY:     input.TargetY,
			Text:        input.Text,
			Key:         input.Key,
			Value:       input.Value,
			Files:       input.Files,
			DeltaX:      input.DeltaX,
			DeltaY:      input.DeltaY,
			Script:      input.Script,
			WaitMs:      input.WaitMs,
			Selector:    input.Selector,
			NetworkIdle: input.NetworkIdle,
			Width:       input.Width,
			Height:      input.Height,
			Mobile:      input.Mobile,
			Preset:      input.Preset,
			Accept:      input.Accept,
		})
		if err != nil {
			return nil, nil, err
		}
		raw, _ := json.MarshalIndent(res, "", "  ")
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}},
		}, nil, nil
	})
}

func formatBrowserLookText(res browseruse.LookResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "tabId: %s\nurl: %s\ntitle: %s\nowner: %s (epoch %d)\n", res.TabID, res.URL, res.Title, res.Owner, res.Epoch)
	if res.Viewport.Width > 0 && res.Viewport.Height > 0 {
		if res.Viewport.Mobile {
			fmt.Fprintf(&b, "viewport: %dx%d (mobile)\n", res.Viewport.Width, res.Viewport.Height)
		} else {
			fmt.Fprintf(&b, "viewport: %dx%d\n", res.Viewport.Width, res.Viewport.Height)
		}
	}
	if res.Owner == browseruse.OwnerHuman {
		b.WriteString("notice: The user currently holds manual control of the browser. Wait until they hand control back before calling browser_act.\n")
	}
	if len(res.Tabs) > 1 {
		b.WriteString("\ntabs:\n")
		for _, t := range res.Tabs {
			mark := " "
			if t.ID == res.TabID {
				mark = "*"
			}
			fmt.Fprintf(&b, "%s [%s] %s (%s)\n", mark, t.ID, t.Title, t.URL)
		}
	}
	if res.PendingDialog != "" {
		fmt.Fprintf(&b, "\npendingDialog: %s\n", res.PendingDialog)
	}
	if res.LastDialog != "" {
		fmt.Fprintf(&b, "\nlastDialog: %s\n", res.LastDialog)
	}
	if len(res.Downloads) > 0 {
		b.WriteString("\ndownloads:\n")
		for _, d := range res.Downloads {
			fmt.Fprintf(&b, "- %s [%s]", d.Filename, d.State)
			if d.Path != "" {
				fmt.Fprintf(&b, " path=%q", d.Path)
			}
			if d.ReceivedBytes > 0 {
				fmt.Fprintf(&b, " bytes=%d", d.ReceivedBytes)
			}
			b.WriteByte('\n')
		}
	}
	if len(res.NetworkErrors) > 0 {
		b.WriteString("\nnetworkErrors:\n")
		for _, n := range res.NetworkErrors {
			if n.Status > 0 {
				fmt.Fprintf(&b, "- %s %d %s (%s, %dms)\n", n.Method, n.Status, n.URL, n.ResourceType, n.DurationMs)
			} else {
				fmt.Fprintf(&b, "- %s FAILED %s (%s: %s)\n", n.Method, n.URL, n.ResourceType, n.ErrorText)
			}
		}
	}
	if len(res.NetworkRequests) > 0 {
		b.WriteString("\nnetwork:\n")
		for _, n := range res.NetworkRequests {
			if n.Status > 0 {
				fmt.Fprintf(&b, "- %s %d %s (%s, %dms)\n", n.Method, n.Status, n.URL, n.ResourceType, n.DurationMs)
			} else {
				fmt.Fprintf(&b, "- %s FAILED %s (%s: %s)\n", n.Method, n.URL, n.ResourceType, n.ErrorText)
			}
		}
	}
	if len(res.ConsoleErrors) > 0 {
		b.WriteString("\nconsoleErrors:\n")
		for _, line := range res.ConsoleErrors {
			fmt.Fprintf(&b, "- %s\n", line)
		}
	}
	if len(res.ConsoleLogs) > 0 {
		b.WriteString("\nconsoleLogs:\n")
		for _, line := range res.ConsoleLogs {
			fmt.Fprintf(&b, "- %s\n", line)
		}
	}
	b.WriteString("\nelements:\n")
	if len(res.Elements) == 0 {
		b.WriteString("(none)\n")
	}
	lastCtx := ""
	for _, el := range res.Elements {
		if el.Context != "" && el.Context != lastCtx {
			fmt.Fprintf(&b, "@ %s\n", el.Context)
			lastCtx = el.Context
		} else if el.Context == "" {
			lastCtx = ""
		}
		if el.Depth > 0 {
			b.WriteString(strings.Repeat("  ", min(el.Depth, 4)))
		}
		fmt.Fprintf(&b, "- %s [%s]", el.Ref, el.Role)
		if el.Type != "" {
			fmt.Fprintf(&b, " type=%s", el.Type)
		}
		if el.Name != "" {
			fmt.Fprintf(&b, " %q", el.Name)
		}
		if el.Value != "" {
			fmt.Fprintf(&b, " value=%q", el.Value)
		}
		if el.Placeholder != "" && el.Value == "" {
			fmt.Fprintf(&b, " placeholder=%q", el.Placeholder)
		}
		if el.Checked != nil {
			fmt.Fprintf(&b, " checked=%t", *el.Checked)
		}
		if el.Expanded != nil {
			fmt.Fprintf(&b, " expanded=%t", *el.Expanded)
		}
		if el.Selected != nil && *el.Selected {
			b.WriteString(" selected")
		}
		if el.Disabled {
			b.WriteString(" disabled")
		}
		if el.Href != "" {
			fmt.Fprintf(&b, " href=%q", el.Href)
		}
		if len(el.Options) > 0 {
			fmt.Fprintf(&b, " options=%q", strings.Join(el.Options, " | "))
		}
		if el.Frame != "" {
			fmt.Fprintf(&b, " [iframe:%s]", el.Frame)
		}
		if !el.InViewport {
			b.WriteString(" (offscreen)")
		}
		b.WriteByte('\n')
	}
	if res.Truncated {
		b.WriteString("(element list truncated; pass a higher maxElements or scroll)\n")
	}
	if res.TextExcerpt != "" {
		b.WriteString("\ntext:\n")
		b.WriteString(res.TextExcerpt)
		b.WriteByte('\n')
	}
	return b.String()
}
