package browseruse

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	maxConsoleLogs     = 40
	maxNetworkEntries  = 40
	maxDownloadEntries = 20
)

type cdpReply struct {
	result json.RawMessage
	errMsg string
}

type childFrameSession struct {
	targetID string
	url      string
}

type dialogPolicy struct {
	accept bool
	text   string
}

type inflightRequest struct {
	frameID      string
	method       string
	url          string
	resourceType string
	startedAt    time.Time
}

type cdpClient struct {
	conn     *websocket.Conn
	writeMu  sync.Mutex
	seq      atomic.Int64
	pendingM sync.Mutex
	pending  map[int64]chan cdpReply
	done     chan struct{}
	closeSeq sync.Once

	downloadDir string

	childMu       sync.Mutex
	childSessions map[string]childFrameSession

	vpMu     sync.Mutex
	viewport ViewportSize

	refMu    sync.Mutex
	refEpoch uint64
	refs     map[string]refTarget

	dialogMu       sync.Mutex
	armedDialog    *dialogPolicy
	openDialog     bool
	openDialogInfo string

	logMu       sync.Mutex
	console     []string
	consoleLogs []string
	dialog      string

	netMu         sync.Mutex
	inflight      map[string]inflightRequest
	network       []NetworkEntry
	lastNetChange time.Time

	dlMu      sync.Mutex
	downloads []DownloadEntry
}

func dialCDPClient(ctx context.Context, wsURL, downloadDir string) (*cdpClient, error) {
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(32 << 20)
	c := &cdpClient{
		conn:          conn,
		downloadDir:   downloadDir,
		pending:       map[int64]chan cdpReply{},
		done:          make(chan struct{}),
		childSessions: map[string]childFrameSession{},
		viewport:      ViewportSize{Width: defaultViewportW, Height: defaultViewportH},
		inflight:      map[string]inflightRequest{},
		lastNetChange: time.Now(),
	}
	go c.readLoop()
	return c, nil
}

func (c *cdpClient) alive() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

func (c *cdpClient) close() {
	c.closeSeq.Do(func() {
		_ = c.conn.CloseNow()
	})
}

func (c *cdpClient) snapshotChildSessions() map[string]childFrameSession {
	c.childMu.Lock()
	defer c.childMu.Unlock()
	out := make(map[string]childFrameSession, len(c.childSessions))
	for k, v := range c.childSessions {
		out[k] = v
	}
	return out
}

func (c *cdpClient) viewportSnapshot() ViewportSize {
	c.vpMu.Lock()
	defer c.vpMu.Unlock()
	return c.viewport
}

func (c *cdpClient) setViewport(ctx context.Context, vp ViewportSize) error {
	if vp.Width < 240 || vp.Width > 2560 {
		return fmt.Errorf("viewport width %d out of range (240..2560)", vp.Width)
	}
	if vp.Height < 240 || vp.Height > 2560 {
		return fmt.Errorf("viewport height %d out of range (240..2560)", vp.Height)
	}
	scale := 1.0
	if vp.Mobile {
		scale = 2.0
	}
	if _, err := c.call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width":             vp.Width,
		"height":            vp.Height,
		"deviceScaleFactor": scale,
		"mobile":            vp.Mobile,
	}); err != nil {
		return err
	}
	c.vpMu.Lock()
	c.viewport = vp
	c.vpMu.Unlock()
	return nil
}

func (c *cdpClient) storeRefs(epoch uint64, refs map[string]refTarget) {
	c.refMu.Lock()
	c.refEpoch = epoch
	c.refs = refs
	c.refMu.Unlock()
}

func (c *cdpClient) lookupRef(epoch uint64, ref string) (refTarget, error) {
	c.refMu.Lock()
	defer c.refMu.Unlock()
	if c.refs == nil || c.refEpoch != epoch {
		return refTarget{}, errors.New("stale ref; call browser_look again")
	}
	rt, ok := c.refs[ref]
	if !ok || rt.epoch != epoch {
		return refTarget{}, fmt.Errorf("unknown or stale ref %q; call browser_look again", ref)
	}
	return rt, nil
}

func (c *cdpClient) readLoop() {
	defer func() {
		close(c.done)
		c.pendingM.Lock()
		for id, ch := range c.pending {
			select {
			case ch <- cdpReply{errMsg: "browser tab connection closed"}:
			default:
			}
			delete(c.pending, id)
		}
		c.pendingM.Unlock()
	}()
	for {
		_, raw, err := c.conn.Read(context.Background())
		if err != nil {
			return
		}
		var env struct {
			ID        int64           `json:"id"`
			SessionID string          `json:"sessionId"`
			Method    string          `json:"method"`
			Params    json.RawMessage `json:"params"`
			Result    json.RawMessage `json:"result"`
			Error     *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &env) != nil {
			continue
		}
		if env.ID > 0 {
			c.pendingM.Lock()
			ch := c.pending[env.ID]
			c.pendingM.Unlock()
			if ch != nil {
				rep := cdpReply{result: env.Result}
				if env.Error != nil {
					rep.errMsg = env.Error.Message
				}
				select {
				case ch <- rep:
				default:
				}
			}
			continue
		}
		switch env.Method {
		case "Target.attachedToTarget":
			var evt struct {
				SessionID  string `json:"sessionId"`
				TargetInfo struct {
					TargetID string `json:"targetId"`
					Type     string `json:"type"`
					URL      string `json:"url"`
				} `json:"targetInfo"`
			}
			if json.Unmarshal(env.Params, &evt) == nil && evt.SessionID != "" && evt.TargetInfo.Type == "iframe" {
				c.childMu.Lock()
				c.childSessions[evt.SessionID] = childFrameSession{
					targetID: evt.TargetInfo.TargetID,
					url:      evt.TargetInfo.URL,
				}
				c.childMu.Unlock()
				// Navigation transfer to an OOPIF leaves the parent target's
				// Document request without a loadingFinished event; prune it.
				c.netMu.Lock()
				for reqID, req := range c.inflight {
					if req.frameID == evt.TargetInfo.TargetID || (evt.TargetInfo.URL != "" && req.url == clipText(evt.TargetInfo.URL, 240)) {
						delete(c.inflight, reqID)
						c.lastNetChange = time.Now()
					}
				}
				c.netMu.Unlock()
			}
		case "Target.detachedFromTarget":
			var evt struct {
				SessionID string `json:"sessionId"`
			}
			if json.Unmarshal(env.Params, &evt) == nil && evt.SessionID != "" {
				c.childMu.Lock()
				delete(c.childSessions, evt.SessionID)
				c.childMu.Unlock()
			}
		case "Page.javascriptDialogOpening":
			var d struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			}
			if json.Unmarshal(env.Params, &d) == nil {
				info := fmt.Sprintf("[%s] %s", d.Type, d.Message)
				c.dialogMu.Lock()
				policy := c.armedDialog
				c.armedDialog = nil
				c.dialogMu.Unlock()

				accept := false
				promptText := ""
				actionDesc := "auto-dismissed; call browser_act action=dialog accept=true before triggering to accept"
				if policy != nil {
					accept = policy.accept
					promptText = policy.text
					if accept {
						actionDesc = "accepted"
						if promptText != "" {
							actionDesc = fmt.Sprintf("accepted with text %q", clipText(promptText, 60))
						}
					} else {
						actionDesc = "dismissed"
					}
				}
				c.logMu.Lock()
				c.dialog = fmt.Sprintf("%s (%s)", info, actionDesc)
				c.logMu.Unlock()

				go func(acc bool, txt string) {
					ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
					defer cancel()
					params := map[string]any{"accept": acc}
					if acc && txt != "" {
						params["promptText"] = txt
					}
					_, _ = c.call(ctx, "Page.handleJavaScriptDialog", params)
				}(accept, promptText)
			}
		case "Runtime.consoleAPICalled":
			var evt struct {
				Type string `json:"type"`
				Args []struct {
					Value       any    `json:"value"`
					Description string `json:"description"`
				} `json:"args"`
			}
			if json.Unmarshal(env.Params, &evt) == nil {
				parts := make([]string, 0, len(evt.Args))
				for _, arg := range evt.Args {
					if arg.Description != "" {
						parts = append(parts, arg.Description)
					} else if arg.Value != nil {
						parts = append(parts, fmt.Sprint(arg.Value))
					}
				}
				if line := strings.TrimSpace(strings.Join(parts, " ")); line != "" {
					if len(line) > 300 {
						line = line[:300] + "…"
					}
					entry := evt.Type + ": " + line
					if evt.Type == "error" || evt.Type == "warning" {
						c.recordConsole(entry)
					}
					c.recordConsoleLog(entry)
				}
			}
		case "Runtime.exceptionThrown":
			var evt struct {
				ExceptionDetails struct {
					Text      string `json:"text"`
					Exception *struct {
						Description string `json:"description"`
					} `json:"exception"`
				} `json:"exceptionDetails"`
			}
			if json.Unmarshal(env.Params, &evt) == nil {
				msg := evt.ExceptionDetails.Text
				if evt.ExceptionDetails.Exception != nil && evt.ExceptionDetails.Exception.Description != "" {
					msg = evt.ExceptionDetails.Exception.Description
				}
				if len(msg) > 300 {
					msg = msg[:300] + "…"
				}
				if msg != "" {
					c.recordConsole("exception: " + msg)
					c.recordConsoleLog("exception: " + msg)
				}
			}
		case "Page.frameStoppedLoading":
			var evt struct {
				FrameID string `json:"frameId"`
			}
			if json.Unmarshal(env.Params, &evt) == nil && evt.FrameID != "" {
				c.netMu.Lock()
				for reqID, req := range c.inflight {
					if req.frameID == evt.FrameID && req.resourceType == "Document" {
						delete(c.inflight, reqID)
						c.lastNetChange = time.Now()
					}
				}
				c.netMu.Unlock()
			}
		case "Network.requestWillBeSent":
			var evt struct {
				RequestID string `json:"requestId"`
				FrameID   string `json:"frameId"`
				Type      string `json:"type"`
				Request   struct {
					URL    string `json:"url"`
					Method string `json:"method"`
				} `json:"request"`
			}
			if json.Unmarshal(env.Params, &evt) == nil && evt.RequestID != "" {
				if strings.HasPrefix(evt.Request.URL, "data:") || strings.HasPrefix(evt.Request.URL, "blob:") {
					continue
				}
				c.netMu.Lock()
				if len(c.inflight) > 200 {
					clear(c.inflight)
				}
				c.inflight[evt.RequestID] = inflightRequest{
					frameID:      evt.FrameID,
					method:       evt.Request.Method,
					url:          clipText(evt.Request.URL, 240),
					resourceType: evt.Type,
					startedAt:    time.Now(),
				}
				c.lastNetChange = time.Now()
				c.netMu.Unlock()
			}
		case "Network.responseReceived":
			var evt struct {
				RequestID string `json:"requestId"`
				Type      string `json:"type"`
				Response  struct {
					URL        string `json:"url"`
					Status     int    `json:"status"`
					StatusText string `json:"statusText"`
				} `json:"response"`
			}
			if json.Unmarshal(env.Params, &evt) == nil && evt.RequestID != "" {
				c.netMu.Lock()
				req, ok := c.inflight[evt.RequestID]
				method := "GET"
				resType := evt.Type
				dur := int64(0)
				reqURL := clipText(evt.Response.URL, 240)
				if ok {
					method = req.method
					if resType == "" {
						resType = req.resourceType
					}
					dur = time.Since(req.startedAt).Milliseconds()
					if reqURL == "" {
						reqURL = req.url
					}
				}
				if !strings.HasPrefix(reqURL, "data:") && !strings.HasPrefix(reqURL, "blob:") {
					c.appendNetworkLocked(NetworkEntry{
						Method:       method,
						URL:          reqURL,
						Status:       evt.Response.Status,
						StatusText:   evt.Response.StatusText,
						ResourceType: resType,
						Failed:       evt.Response.Status >= 400,
						DurationMs:   dur,
					})
				}
				c.lastNetChange = time.Now()
				c.netMu.Unlock()
			}
		case "Network.loadingFinished":
			var evt struct {
				RequestID string `json:"requestId"`
			}
			if json.Unmarshal(env.Params, &evt) == nil && evt.RequestID != "" {
				c.netMu.Lock()
				delete(c.inflight, evt.RequestID)
				c.lastNetChange = time.Now()
				c.netMu.Unlock()
			}
		case "Network.loadingFailed":
			var evt struct {
				RequestID string `json:"requestId"`
				Type      string `json:"type"`
				ErrorText string `json:"errorText"`
				Canceled  bool   `json:"canceled"`
			}
			if json.Unmarshal(env.Params, &evt) == nil && evt.RequestID != "" {
				c.netMu.Lock()
				req, ok := c.inflight[evt.RequestID]
				delete(c.inflight, evt.RequestID)
				if ok && !evt.Canceled {
					c.appendNetworkLocked(NetworkEntry{
						Method:       req.method,
						URL:          req.url,
						ResourceType: firstNonEmpty(evt.Type, req.resourceType),
						Failed:       true,
						ErrorText:    clipText(evt.ErrorText, 160),
						DurationMs:   time.Since(req.startedAt).Milliseconds(),
					})
				}
				c.lastNetChange = time.Now()
				c.netMu.Unlock()
			}
		case "Browser.downloadWillBegin", "Page.downloadWillBegin":
			var evt struct {
				GUID              string `json:"guid"`
				URL               string `json:"url"`
				SuggestedFilename string `json:"suggestedFilename"`
			}
			if json.Unmarshal(env.Params, &evt) == nil && evt.GUID != "" {
				c.recordDownloadStart(evt.GUID, evt.SuggestedFilename, evt.URL)
			}
		case "Browser.downloadProgress", "Page.downloadProgress":
			var evt struct {
				GUID          string  `json:"guid"`
				TotalBytes    float64 `json:"totalBytes"`
				ReceivedBytes float64 `json:"receivedBytes"`
				State         string  `json:"state"`
			}
			if json.Unmarshal(env.Params, &evt) == nil && evt.GUID != "" {
				c.recordDownloadProgress(evt.GUID, evt.State, int64(evt.ReceivedBytes), int64(evt.TotalBytes))
			}
		}
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func (c *cdpClient) appendNetworkLocked(entry NetworkEntry) {
	if len(c.network) >= maxNetworkEntries {
		c.network = append(c.network[1:], entry)
		return
	}
	c.network = append(c.network, entry)
}

func (c *cdpClient) recentNetwork(all bool) (errorsOnly []NetworkEntry, recent []NetworkEntry) {
	c.netMu.Lock()
	defer c.netMu.Unlock()
	if len(c.network) == 0 {
		return nil, nil
	}
	for _, e := range c.network {
		if e.Failed {
			errorsOnly = append(errorsOnly, e)
		}
	}
	if len(errorsOnly) > 15 {
		errorsOnly = errorsOnly[len(errorsOnly)-15:]
	}
	if all {
		recent = make([]NetworkEntry, len(c.network))
		copy(recent, c.network)
	}
	return errorsOnly, recent
}

func (c *cdpClient) recordDownloadStart(guid, filename, rawURL string) {
	c.dlMu.Lock()
	defer c.dlMu.Unlock()
	safeName := filepath.Base(strings.TrimSpace(filename))
	if safeName == "" || safeName == "." || safeName == string(filepath.Separator) {
		safeName = guid
	}
	fullPath := ""
	if c.downloadDir != "" {
		fullPath = filepath.Join(c.downloadDir, safeName)
	}
	entry := DownloadEntry{
		GUID:     guid,
		Filename: safeName,
		Path:     fullPath,
		URL:      clipText(rawURL, 200),
		State:    "inProgress",
	}
	for i := range c.downloads {
		if c.downloads[i].GUID == guid {
			c.downloads[i] = entry
			return
		}
	}
	if len(c.downloads) >= maxDownloadEntries {
		c.downloads = append(c.downloads[1:], entry)
		return
	}
	c.downloads = append(c.downloads, entry)
}

func (c *cdpClient) recordDownloadProgress(guid, state string, received, total int64) {
	c.dlMu.Lock()
	defer c.dlMu.Unlock()
	for i := range c.downloads {
		if c.downloads[i].GUID == guid {
			if state != "" {
				c.downloads[i].State = state
			}
			c.downloads[i].ReceivedBytes = received
			c.downloads[i].TotalBytes = total
			// When Chrome uses allowAndName, the saved file may be named by guid or filename.
			if state == "completed" && c.downloadDir != "" {
				byName := filepath.Join(c.downloadDir, c.downloads[i].Filename)
				byGUID := filepath.Join(c.downloadDir, guid)
				if _, err := os.Stat(byName); err == nil {
					c.downloads[i].Path = byName
				} else if _, err := os.Stat(byGUID); err == nil {
					c.downloads[i].Path = byGUID
				}
			}
			return
		}
	}
}

func (c *cdpClient) recentDownloads() []DownloadEntry {
	c.dlMu.Lock()
	defer c.dlMu.Unlock()
	if len(c.downloads) == 0 {
		return nil
	}
	out := make([]DownloadEntry, len(c.downloads))
	copy(out, c.downloads)
	return out
}

func (c *cdpClient) armDialog(accept bool, text string) {
	c.dialogMu.Lock()
	c.armedDialog = &dialogPolicy{accept: accept, text: text}
	c.dialogMu.Unlock()
}

func (c *cdpClient) armedDialogDescription() string {
	c.dialogMu.Lock()
	defer c.dialogMu.Unlock()
	if c.armedDialog == nil {
		return ""
	}
	if c.armedDialog.accept {
		if c.armedDialog.text != "" {
			return fmt.Sprintf("armed accept with prompt text %q", clipText(c.armedDialog.text, 60))
		}
		return "armed accept for next dialog"
	}
	return "armed dismiss for next dialog"
}

func (c *cdpClient) recordConsole(line string) {
	c.logMu.Lock()
	defer c.logMu.Unlock()
	if len(c.console) >= maxConsoleErrors {
		c.console = append(c.console[1:], line)
		return
	}
	c.console = append(c.console, line)
}

func (c *cdpClient) recordConsoleLog(line string) {
	c.logMu.Lock()
	defer c.logMu.Unlock()
	if len(c.consoleLogs) >= maxConsoleLogs {
		c.consoleLogs = append(c.consoleLogs[1:], line)
		return
	}
	c.consoleLogs = append(c.consoleLogs, line)
}

func (c *cdpClient) recentConsoleErrors() []string {
	c.logMu.Lock()
	defer c.logMu.Unlock()
	if len(c.console) == 0 {
		return nil
	}
	out := make([]string, len(c.console))
	copy(out, c.console)
	return out
}

func (c *cdpClient) recentConsoleLogs() []string {
	c.logMu.Lock()
	defer c.logMu.Unlock()
	if len(c.consoleLogs) == 0 {
		return nil
	}
	out := make([]string, len(c.consoleLogs))
	copy(out, c.consoleLogs)
	return out
}

func (c *cdpClient) lastDialog() string {
	c.logMu.Lock()
	defer c.logMu.Unlock()
	return c.dialog
}

func (c *cdpClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return c.callSession(ctx, "", method, params)
}

func (c *cdpClient) callSession(ctx context.Context, sessionID, method string, params any) (json.RawMessage, error) {
	id := c.seq.Add(1)
	ch := make(chan cdpReply, 1)
	c.pendingM.Lock()
	c.pending[id] = ch
	c.pendingM.Unlock()
	defer func() {
		c.pendingM.Lock()
		delete(c.pending, id)
		c.pendingM.Unlock()
	}()

	payload := map[string]any{"id": id, "method": method}
	if sessionID != "" {
		payload["sessionId"] = sessionID
	}
	if params != nil {
		payload["params"] = params
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	c.writeMu.Lock()
	err = c.conn.Write(ctx, websocket.MessageText, raw)
	c.writeMu.Unlock()
	if err != nil {
		return nil, err
	}

	cCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	select {
	case rep := <-ch:
		if rep.errMsg != "" {
			return nil, errors.New(rep.errMsg)
		}
		return rep.result, nil
	case <-c.done:
		return nil, errors.New("browser tab closed")
	case <-cCtx.Done():
		return nil, cCtx.Err()
	}
}

func (c *cdpClient) evalJSON(ctx context.Context, expr string) (string, error) {
	return c.evalJSONSession(ctx, "", expr)
}

func (c *cdpClient) evalJSONSession(ctx context.Context, sessionID, expr string) (string, error) {
	raw, err := c.callSession(ctx, sessionID, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
		"awaitPromise":  true,
	})
	if err != nil {
		return "", err
	}
	return decodeEvalResult(raw)
}

func decodeEvalResult(raw json.RawMessage) (string, error) {
	var env struct {
		Result struct {
			Type        string `json:"type"`
			Value       any    `json:"value"`
			Description string `json:"description"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception *struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return "", err
	}
	if env.ExceptionDetails != nil {
		msg := env.ExceptionDetails.Text
		if env.ExceptionDetails.Exception != nil && env.ExceptionDetails.Exception.Description != "" {
			msg = env.ExceptionDetails.Exception.Description
		}
		return "", errors.New(msg)
	}
	if s, ok := env.Result.Value.(string); ok {
		return s, nil
	}
	if env.Result.Value == nil {
		return "", nil
	}
	b, _ := json.Marshal(env.Result.Value)
	return string(b), nil
}

func (c *cdpClient) callFunctionOnNode(ctx context.Context, sessionID string, backendNodeID int64, fnDecl string, args ...any) (string, error) {
	resRaw, err := c.callSession(ctx, sessionID, "DOM.resolveNode", map[string]any{
		"backendNodeId": backendNodeID,
	})
	if err != nil {
		return "", errors.New("stale ref; element is no longer on the page — call browser_look again")
	}
	var resolved struct {
		Object struct {
			ObjectID string `json:"objectId"`
		} `json:"object"`
	}
	if json.Unmarshal(resRaw, &resolved) != nil || resolved.Object.ObjectID == "" {
		return "", errors.New("stale ref; element is no longer on the page — call browser_look again")
	}
	callArgs := make([]map[string]any, 0, len(args))
	for _, a := range args {
		callArgs = append(callArgs, map[string]any{"value": a})
	}
	raw, err := c.callSession(ctx, sessionID, "Runtime.callFunctionOn", map[string]any{
		"objectId":            resolved.Object.ObjectID,
		"functionDeclaration": fnDecl,
		"arguments":           callArgs,
		"returnByValue":       true,
		"awaitPromise":        true,
	})
	if err != nil {
		return "", err
	}
	return decodeEvalResult(raw)
}

func (c *cdpClient) evalValue(ctx context.Context, expr string) (string, error) {
	wrapped := fmt.Sprintf(`(async () => { const v = await (%s); return typeof v === "string" ? v : JSON.stringify(v ?? null); })()`, expr)
	return c.evalJSON(ctx, wrapped)
}

func (c *cdpClient) navigateAndWait(ctx context.Context, dest string) error {
	raw, err := c.call(ctx, "Page.navigate", map[string]any{"url": dest})
	if err != nil {
		return err
	}
	var res struct {
		ErrorText string `json:"errorText"`
	}
	if json.Unmarshal(raw, &res) == nil && res.ErrorText != "" {
		return fmt.Errorf("navigation failed: %s", res.ErrorText)
	}
	return c.waitReadyState(ctx, 10*time.Second)
}

func (c *cdpClient) waitReadyState(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		state, err := c.evalJSON(ctx, `document.readyState`)
		if err == nil && state == "complete" {
			return nil
		}
		sleepCtx(ctx, 150*time.Millisecond)
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

type domTextResult struct {
	URL     string `json:"url"`
	Title   string `json:"title"`
	Matched bool   `json:"matched"`
	Text    string `json:"text"`
	Error   string `json:"error,omitempty"`
}

func (c *cdpClient) readText(ctx context.Context, selector string, maxChars int) (domTextResult, error) {
	if maxChars <= 0 {
		maxChars = 32768
	}
	selJSON, _ := json.Marshal(strings.TrimSpace(selector))
	expr := fmt.Sprintf(`(() => {
  const sel = %s;
  const maxChars = %d;
  const url = String(location.href || "");
  const title = String(document.title || "");
  let matched = false;
  let text = "";
  if (sel) {
    let nodes;
    try {
      nodes = document.querySelectorAll(sel);
    } catch (e) {
      return JSON.stringify({url, title, matched: false, text: "", error: "invalid CSS selector: " + (e && e.message ? e.message : String(e))});
    }
    matched = nodes.length > 0;
    const parts = [];
    const limit = Math.min(nodes.length, 200);
    let total = 0;
    for (let i = 0; i < limit && total < maxChars; i++) {
      const t = String(nodes[i].innerText || "").trim();
      if (!t) continue;
      parts.push(t);
      total += t.length + 1;
    }
    text = parts.join("\n");
  } else if (document.body) {
    matched = true;
    text = String(document.body.innerText || "");
  }
  if (text.length > maxChars) text = text.slice(0, maxChars);
  return JSON.stringify({url, title, matched, text});
})()`, selJSON, maxChars)
	raw, err := c.evalJSON(ctx, expr)
	if err != nil {
		return domTextResult{}, err
	}
	var out domTextResult
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return domTextResult{}, err
	}
	if out.Error != "" {
		return domTextResult{}, errors.New(out.Error)
	}
	return out, nil
}

func (c *cdpClient) location(ctx context.Context) (string, string) {
	raw, err := c.evalJSON(ctx, `JSON.stringify({url: location.href || "", title: document.title || ""})`)
	if err != nil || raw == "" {
		return "", ""
	}
	var loc struct {
		URL   string `json:"url"`
		Title string `json:"title"`
	}
	if json.Unmarshal([]byte(raw), &loc) != nil {
		return "", ""
	}
	return loc.URL, loc.Title
}

type pageSnapshot struct {
	URL       string        `json:"url"`
	Title     string        `json:"title"`
	Elements  []LookElement `json:"elements"`
	Truncated bool          `json:"truncated"`
	Text      string        `json:"text"`
}

func (c *cdpClient) legacyJSSnapshot(ctx context.Context, epoch uint64, maxElements int, includeText bool) (pageSnapshot, error) {
	script := fmt.Sprintf(legacySnapshotJS, epoch, maxElements, includeText)
	raw, err := c.evalJSON(ctx, script)
	if err != nil {
		return pageSnapshot{}, err
	}
	var out pageSnapshot
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return pageSnapshot{}, err
	}
	if out.Elements == nil {
		out.Elements = []LookElement{}
	}
	refs := make(map[string]refTarget, len(out.Elements))
	for _, el := range out.Elements {
		refs[el.Ref] = refTarget{epoch: epoch, jsFallbackRef: el.Ref}
	}
	c.storeRefs(epoch, refs)
	return out, nil
}

type point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

func (c *cdpClient) resolveRefCenter(ctx context.Context, epoch uint64, ref string) (point, error) {
	rt, err := c.lookupRef(epoch, ref)
	if err != nil {
		return point{}, err
	}
	if rt.backendNodeID > 0 {
		// Resolve inside the element's own window so same-origin iframes accumulate frameElement offsets cleanly.
		raw, err := c.callFunctionOnNode(ctx, rt.sessionID, rt.backendNodeID, `function() {
  if (!this.isConnected) return JSON.stringify({error: "stale ref; element is no longer on the page — call browser_look again"});
  this.scrollIntoView({block: "center", inline: "center", behavior: "instant"});
  const r = this.getBoundingClientRect();
  if (r.width <= 0 || r.height <= 0) return JSON.stringify({error: "element has zero visible size"});
  let x = r.left + r.width / 2;
  let y = r.top + r.height / 2;
  let crossOrigin = false;
  let win = this.ownerDocument && this.ownerDocument.defaultView;
  while (win && win !== win.top) {
    try {
      const fe = win.frameElement;
      if (!fe) {
        crossOrigin = true;
        break;
      }
      const fr = fe.getBoundingClientRect();
      x += fr.left;
      y += fr.top;
      win = win.parent;
    } catch {
      crossOrigin = true;
      break;
    }
  }
  return JSON.stringify({x, y, crossOrigin});
}`)
		if err != nil {
			// Fallback to CDP DOM box model if Runtime.callFunctionOn fails.
			_, _ = c.callSession(ctx, rt.sessionID, "DOM.scrollIntoViewIfNeeded", map[string]any{"backendNodeId": rt.backendNodeID})
			box, bErr := c.boxCenterForBackendNode(ctx, rt.sessionID, rt.backendNodeID)
			if bErr != nil {
				return point{}, err
			}
			pt := point{X: box.X + box.W/2, Y: box.Y + box.H/2}
			if rt.frameID != "" && (rt.sessionID != "" || rt.offsetX != 0 || rt.offsetY != 0) {
				ox, oy := c.liveFrameViewportOffset(ctx, rt.frameID)
				if ox != 0 || oy != 0 {
					pt.X += ox
					pt.Y += oy
				} else {
					pt.X += rt.offsetX
					pt.Y += rt.offsetY
				}
			}
			return pt, nil
		}
		var res struct {
			X           float64 `json:"x"`
			Y           float64 `json:"y"`
			CrossOrigin bool    `json:"crossOrigin"`
			Error       string  `json:"error"`
		}
		if err := json.Unmarshal([]byte(raw), &res); err != nil {
			return point{}, err
		}
		if res.Error != "" {
			return point{}, errors.New(res.Error)
		}
		if res.CrossOrigin || rt.sessionID != "" {
			// Cross-origin iframe (in-process or OOPIF): add the iframe element's live viewport offset.
			ox, oy := c.liveFrameViewportOffset(ctx, rt.frameID)
			if ox == 0 && oy == 0 {
				ox, oy = rt.offsetX, rt.offsetY
			}
			res.X += ox
			res.Y += oy
		}
		return point{X: res.X, Y: res.Y}, nil
	}

	// Fallback for DOM-only JS refs.
	refKey := rt.jsFallbackRef
	if refKey == "" {
		refKey = ref
	}
	refJSON, _ := json.Marshal(refKey)
	expr := fmt.Sprintf(`(() => {
  const store = window[Symbol.for("lever.browser.refs")];
  if (!store || store.epoch !== %d) return JSON.stringify({error: "stale ref; call browser_look again"});
  const el = store.map.get(%s);
  if (!el || !el.isConnected) return JSON.stringify({error: "stale ref; element is no longer on the page — call browser_look again"});
  el.scrollIntoView({block: "center", inline: "center", behavior: "instant"});
  const r = el.getBoundingClientRect();
  if (r.width <= 0 || r.height <= 0) return JSON.stringify({error: "element has zero visible size"});
  return JSON.stringify({x: r.left + r.width / 2, y: r.top + r.height / 2});
})()`, epoch, refJSON)
	raw, err := c.evalJSON(ctx, expr)
	if err != nil {
		return point{}, err
	}
	var res struct {
		X     float64 `json:"x"`
		Y     float64 `json:"y"`
		Error string  `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		return point{}, err
	}
	if res.Error != "" {
		return point{}, errors.New(res.Error)
	}
	return point{X: res.X, Y: res.Y}, nil
}

func (c *cdpClient) liveFrameViewportOffset(ctx context.Context, frameID string) (float64, float64) {
	if frameID == "" {
		return 0, 0
	}
	raw, err := c.call(ctx, "DOM.getFrameOwner", map[string]any{"frameId": frameID})
	if err != nil {
		return 0, 0
	}
	var owner struct {
		BackendNodeID int64 `json:"backendNodeId"`
	}
	if json.Unmarshal(raw, &owner) != nil || owner.BackendNodeID <= 0 {
		return 0, 0
	}
	rectRaw, err := c.callFunctionOnNode(ctx, "", owner.BackendNodeID, `function() {
  this.scrollIntoView({block: "nearest", inline: "nearest", behavior: "instant"});
  const r = this.getBoundingClientRect();
  const s = window.getComputedStyle(this);
  const bl = parseFloat(s.borderLeftWidth) || 0;
  const bt = parseFloat(s.borderTopWidth) || 0;
  const pl = parseFloat(s.paddingLeft) || 0;
  const pt = parseFloat(s.paddingTop) || 0;
  return JSON.stringify({x: r.left + bl + pl, y: r.top + bt + pt});
}`)
	if err != nil {
		return 0, 0
	}
	var pt point
	if json.Unmarshal([]byte(rectRaw), &pt) != nil {
		return 0, 0
	}
	return pt.X, pt.Y
}

func (c *cdpClient) focusAndClearRef(ctx context.Context, epoch uint64, ref string) (string, error) {
	rt, err := c.lookupRef(epoch, ref)
	if err != nil {
		return "", err
	}
	if rt.backendNodeID > 0 {
		msg, err := c.callFunctionOnNode(ctx, rt.sessionID, rt.backendNodeID, `function() {
  if (!this.isConnected) return "stale ref; element is no longer on the page — call browser_look again";
  this.scrollIntoView({block: "center", inline: "center", behavior: "instant"});
  this.focus();
  if ("value" in this && (this.tagName === "INPUT" || this.tagName === "TEXTAREA")) {
    const win = this.ownerDocument.defaultView || window;
    const proto = this.tagName === "TEXTAREA" ? win.HTMLTextAreaElement.prototype : win.HTMLInputElement.prototype;
    const setter = Object.getOwnPropertyDescriptor(proto, "value")?.set;
    if (setter) setter.call(this, "");
    else this.value = "";
    this.dispatchEvent(new Event("input", {bubbles: true}));
  } else if (this.isContentEditable) {
    const doc = this.ownerDocument || document;
    const win = doc.defaultView || window;
    const sel = win.getSelection();
    const range = doc.createRange();
    range.selectNodeContents(this);
    sel.removeAllRanges();
    sel.addRange(range);
    doc.execCommand("delete");
  }
  return "";
}`)
		if err != nil {
			return "", err
		}
		if msg != "" {
			return "", errors.New(msg)
		}
		return rt.sessionID, nil
	}

	refKey := rt.jsFallbackRef
	if refKey == "" {
		refKey = ref
	}
	refJSON, _ := json.Marshal(refKey)
	expr := fmt.Sprintf(`(() => {
  const store = window[Symbol.for("lever.browser.refs")];
  if (!store || store.epoch !== %d) return "stale ref; call browser_look again";
  const el = store.map.get(%s);
  if (!el || !el.isConnected) return "stale ref; element is no longer on the page — call browser_look again";
  el.scrollIntoView({block: "center", inline: "center", behavior: "instant"});
  el.focus();
  if ("value" in el && (el.tagName === "INPUT" || el.tagName === "TEXTAREA")) {
    const proto = el.tagName === "TEXTAREA" ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
    const setter = Object.getOwnPropertyDescriptor(proto, "value")?.set;
    if (setter) setter.call(el, "");
    else el.value = "";
    el.dispatchEvent(new Event("input", {bubbles: true}));
  } else if (el.isContentEditable) {
    const sel = window.getSelection();
    const range = document.createRange();
    range.selectNodeContents(el);
    sel.removeAllRanges();
    sel.addRange(range);
    document.execCommand("delete");
  }
  return "";
})()`, epoch, refJSON)
	msg, err := c.evalJSON(ctx, expr)
	if err != nil {
		return "", err
	}
	if msg != "" {
		return "", errors.New(msg)
	}
	return "", nil
}

func (c *cdpClient) selectOption(ctx context.Context, epoch uint64, ref, value string) error {
	rt, err := c.lookupRef(epoch, ref)
	if err != nil {
		return err
	}
	if rt.backendNodeID > 0 {
		msg, err := c.callFunctionOnNode(ctx, rt.sessionID, rt.backendNodeID, `function(target) {
  if (!this.isConnected || this.tagName !== "SELECT") return "target is not a <select> element";
  const opt = Array.from(this.options).find(o => o.value === target || o.text.trim() === target);
  if (!opt) return "option not found: " + target;
  this.value = opt.value;
  this.dispatchEvent(new Event("input", {bubbles: true}));
  this.dispatchEvent(new Event("change", {bubbles: true}));
  return "";
}`, value)
		if err != nil {
			return err
		}
		if msg != "" {
			return errors.New(msg)
		}
		return nil
	}

	refKey := rt.jsFallbackRef
	if refKey == "" {
		refKey = ref
	}
	refJSON, _ := json.Marshal(refKey)
	valJSON, _ := json.Marshal(value)
	expr := fmt.Sprintf(`(() => {
  const store = window[Symbol.for("lever.browser.refs")];
  if (!store || store.epoch !== %d) return "stale ref; call browser_look again";
  const el = store.map.get(%s);
  if (!el || !el.isConnected || el.tagName !== "SELECT") return "target is not a <select> element";
  const target = %s;
  const opt = Array.from(el.options).find(o => o.value === target || o.text.trim() === target);
  if (!opt) return "option not found: " + target;
  el.value = opt.value;
  el.dispatchEvent(new Event("input", {bubbles: true}));
  el.dispatchEvent(new Event("change", {bubbles: true}));
  return "";
})()`, epoch, refJSON, valJSON)
	msg, err := c.evalJSON(ctx, expr)
	if err != nil {
		return err
	}
	if msg != "" {
		return errors.New(msg)
	}
	return nil
}

func (c *cdpClient) uploadFiles(ctx context.Context, epoch uint64, ref string, files []string) error {
	if len(files) == 0 {
		return errors.New("upload requires at least one file path")
	}
	cleaned := make([]string, 0, len(files))
	for _, raw := range files {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return fmt.Errorf("invalid file path %q: %w", raw, err)
		}
		info, err := os.Stat(abs)
		if err != nil {
			return fmt.Errorf("file %q not accessible: %w", raw, err)
		}
		if info.IsDir() {
			return fmt.Errorf("cannot upload directory %q", raw)
		}
		cleaned = append(cleaned, abs)
	}
	if len(cleaned) == 0 {
		return errors.New("upload requires at least one valid file path")
	}

	rt, err := c.lookupRef(epoch, ref)
	if err != nil {
		return err
	}
	if rt.backendNodeID <= 0 {
		return errors.New("upload target must be a file input element from browser_look")
	}
	// Verify it's actually an <input type="file"> (or contains one).
	isFile, err := c.callFunctionOnNode(ctx, rt.sessionID, rt.backendNodeID, `function() {
  if (!this.isConnected) return "stale";
  if (this.tagName === "INPUT" && (this.type || "").toLowerCase() === "file") return "ok";
  return "not-file:" + this.tagName;
}`)
	if err != nil {
		return err
	}
	if isFile == "stale" {
		return errors.New("stale ref; element is no longer on the page — call browser_look again")
	}
	if isFile != "ok" {
		return fmt.Errorf("ref %s is not an <input type=\"file\"> element (%s)", ref, isFile)
	}
	_, err = c.callSession(ctx, rt.sessionID, "DOM.setFileInputFiles", map[string]any{
		"backendNodeId": rt.backendNodeID,
		"files":         cleaned,
	})
	return err
}

func (c *cdpClient) hoverAt(ctx context.Context, x, y float64) error {
	_, err := c.call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseMoved", "x": x, "y": y, "button": "none",
	})
	return err
}

func (c *cdpClient) clickAt(ctx context.Context, x, y float64) error {
	if _, err := c.call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseMoved", "x": x, "y": y, "button": "none",
	}); err != nil {
		return err
	}
	if _, err := c.call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mousePressed", "x": x, "y": y, "button": "left", "clickCount": 1,
	}); err != nil {
		return err
	}
	_, err := c.call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseReleased", "x": x, "y": y, "button": "left", "clickCount": 1,
	})
	return err
}

func (c *cdpClient) doubleClickAt(ctx context.Context, x, y float64) error {
	if _, err := c.call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseMoved", "x": x, "y": y, "button": "none",
	}); err != nil {
		return err
	}
	for _, cnt := range []int{1, 2} {
		if _, err := c.call(ctx, "Input.dispatchMouseEvent", map[string]any{
			"type": "mousePressed", "x": x, "y": y, "button": "left", "clickCount": cnt,
		}); err != nil {
			return err
		}
		if _, err := c.call(ctx, "Input.dispatchMouseEvent", map[string]any{
			"type": "mouseReleased", "x": x, "y": y, "button": "left", "clickCount": cnt,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (c *cdpClient) rightClickAt(ctx context.Context, x, y float64) error {
	if _, err := c.call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseMoved", "x": x, "y": y, "button": "none",
	}); err != nil {
		return err
	}
	if _, err := c.call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mousePressed", "x": x, "y": y, "button": "right", "clickCount": 1,
	}); err != nil {
		return err
	}
	_, err := c.call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseReleased", "x": x, "y": y, "button": "right", "clickCount": 1,
	})
	return err
}

func (c *cdpClient) dragBetween(ctx context.Context, from, to point) error {
	if _, err := c.call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseMoved", "x": from.X, "y": from.Y, "button": "none",
	}); err != nil {
		return err
	}
	if _, err := c.call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mousePressed", "x": from.X, "y": from.Y, "button": "left", "buttons": 1, "clickCount": 1,
	}); err != nil {
		return err
	}
	const steps = 8
	for i := 1; i <= steps; i++ {
		t := float64(i) / float64(steps)
		nx := from.X + (to.X-from.X)*t
		ny := from.Y + (to.Y-from.Y)*t
		if _, err := c.call(ctx, "Input.dispatchMouseEvent", map[string]any{
			"type": "mouseMoved", "x": nx, "y": ny, "button": "left", "buttons": 1,
		}); err != nil {
			return err
		}
		sleepCtx(ctx, 18*time.Millisecond)
	}
	_, err := c.call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseReleased", "x": to.X, "y": to.Y, "button": "left", "buttons": 0, "clickCount": 1,
	})
	return err
}

// parseKeyChord parses optional modifier prefixes (e.g. "Control+a", "Cmd+Shift+P",
// "Shift+Enter") into a CDP modifiers bitmask (Alt=1, Control=2, Meta=4, Shift=8)
// and the base key name.
func parseKeyChord(raw string) (baseKey string, modifiers int) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", 0
	}
	if trimmed == "+" {
		return "+", 0
	}
	parts := strings.Split(trimmed, "+")
	if len(parts) == 1 {
		return trimmed, 0
	}
	baseKey = strings.TrimSpace(parts[len(parts)-1])
	for _, mod := range parts[:len(parts)-1] {
		switch strings.ToLower(strings.TrimSpace(mod)) {
		case "alt", "option":
			modifiers |= 1
		case "ctrl", "control":
			modifiers |= 2
		case "meta", "cmd", "command", "super":
			modifiers |= 4
		case "shift":
			modifiers |= 8
		}
	}
	if baseKey == "" {
		baseKey = "+"
	}
	return baseKey, modifiers
}

func (c *cdpClient) pressKey(ctx context.Context, rawKey string) error {
	key, modifiers := parseKeyChord(rawKey)
	if key == "" {
		return errors.New("press requires key (e.g. Enter, Tab, Escape, Control+a)")
	}
	code, keyCode, text := keyMeta(key)
	// Suppress printable text when Ctrl/Meta/Alt shortcuts are held so Chromium treats it as a command chord.
	if modifiers&(1|2|4) != 0 {
		text = ""
	}
	down := map[string]any{
		"type": "keyDown", "key": key, "code": code,
		"windowsVirtualKeyCode": keyCode, "nativeVirtualKeyCode": keyCode,
		"modifiers": modifiers,
	}
	if text != "" {
		down["text"] = text
		down["unmodifiedText"] = text
	}
	if _, err := c.call(ctx, "Input.dispatchKeyEvent", down); err != nil {
		return err
	}
	_, err := c.call(ctx, "Input.dispatchKeyEvent", map[string]any{
		"type": "keyUp", "key": key, "code": code,
		"windowsVirtualKeyCode": keyCode, "nativeVirtualKeyCode": keyCode,
		"modifiers": modifiers,
	})
	return err
}

func (c *cdpClient) waitForText(ctx context.Context, needle string, timeout time.Duration) error {
	needleJSON, _ := json.Marshal(needle)
	deadline := time.Now().Add(timeout)
	for {
		hit, err := c.evalJSON(ctx, fmt.Sprintf(`(document.body?.innerText || "").includes(%s) ? "1" : ""`, needleJSON))
		if err == nil && hit == "1" {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for text %q", needle)
		}
		sleepCtx(ctx, 200*time.Millisecond)
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

func (c *cdpClient) waitForSelector(ctx context.Context, selector string, timeout time.Duration) error {
	selJSON, _ := json.Marshal(strings.TrimSpace(selector))
	deadline := time.Now().Add(timeout)
	for {
		res, err := c.evalJSON(ctx, fmt.Sprintf(`(() => {
  try {
    const el = document.querySelector(%s);
    if (!el) return "";
    const st = window.getComputedStyle(el);
    if (st.display === "none" || st.visibility === "hidden") return "";
    return "1";
  } catch (e) {
    return "err:" + (e && e.message ? e.message : String(e));
  }
})()`, selJSON))
		if err == nil {
			if res == "1" {
				return nil
			}
			if strings.HasPrefix(res, "err:") {
				return fmt.Errorf("invalid CSS selector: %s", strings.TrimPrefix(res, "err:"))
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for selector %q", selector)
		}
		sleepCtx(ctx, 200*time.Millisecond)
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

func (c *cdpClient) waitForURL(ctx context.Context, needle string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		cur, _ := c.location(ctx)
		if cur != "" && strings.Contains(cur, needle) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for URL containing %q (current: %q)", needle, cur)
		}
		sleepCtx(ctx, 200*time.Millisecond)
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

func (c *cdpClient) waitNetworkIdle(ctx context.Context, timeout time.Duration) error {
	const quietWindow = 400 * time.Millisecond
	deadline := time.Now().Add(timeout)
	for {
		c.netMu.Lock()
		inflightCount := len(c.inflight)
		idleFor := time.Since(c.lastNetChange)
		c.netMu.Unlock()
		if inflightCount == 0 && idleFor >= quietWindow {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for network idle (%d inflight)", inflightCount)
		}
		sleepCtx(ctx, 120*time.Millisecond)
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

func keyMeta(key string) (code string, keyCode int, text string) {
	switch key {
	case "Enter":
		return "Enter", 13, "\r"
	case "Tab":
		return "Tab", 9, ""
	case "Escape", "Esc":
		return "Escape", 27, ""
	case "Backspace":
		return "Backspace", 8, ""
	case "Delete":
		return "Delete", 46, ""
	case "ArrowUp":
		return "ArrowUp", 38, ""
	case "ArrowDown":
		return "ArrowDown", 40, ""
	case "ArrowLeft":
		return "ArrowLeft", 37, ""
	case "ArrowRight":
		return "ArrowRight", 39, ""
	case "Space", " ":
		return "Space", 32, " "
	case "Home":
		return "Home", 36, ""
	case "End":
		return "End", 35, ""
	case "PageUp":
		return "PageUp", 33, ""
	case "PageDown":
		return "PageDown", 34, ""
	default:
		if len(key) == 1 {
			ch := key[0]
			if ch >= 'a' && ch <= 'z' {
				upper := ch - 'a' + 'A'
				return "Key" + string(upper), int(upper), key
			}
			if ch >= 'A' && ch <= 'Z' {
				return "Key" + string(ch), int(ch), key
			}
			if ch >= '0' && ch <= '9' {
				return "Digit" + string(ch), int(ch), key
			}
			return "", int(ch), key
		}
		return key, 0, ""
	}
}

// legacySnapshotJS is kept as a resilient fallback if CDP frame discovery is unavailable.
const legacySnapshotJS = `(() => {
  const epoch = %d;
  const maxEl = %d;
  const includeText = %t;
  const sym = Symbol.for("lever.browser.refs");
  const map = new Map();
  window[sym] = { epoch, map };

  const INTERACTIVE_TAGS = new Set(["A", "BUTTON", "INPUT", "SELECT", "TEXTAREA", "SUMMARY"]);
  const INTERACTIVE_ROLES = new Set([
    "button", "link", "textbox", "searchbox", "combobox", "listbox",
    "option", "checkbox", "radio", "switch", "tab", "menuitem", "slider"
  ]);

  const clip = (s, n) => {
    const t = String(s || "").replace(/\s+/g, " ").trim();
    return t.length > n ? t.slice(0, n - 1) + "…" : t;
  };

  const labelFor = (el) => {
    const aria = el.getAttribute("aria-label");
    if (aria) return clip(aria, 120);
    const labelledBy = el.getAttribute("aria-labelledby");
    if (labelledBy) {
      const txt = labelledBy.split(/\s+/).map(id => document.getElementById(id)?.innerText || "").join(" ");
      if (txt.trim()) return clip(txt, 120);
    }
    if (el.id) {
      const lbl = document.querySelector('label[for="' + CSS.escape(el.id) + '"]');
      if (lbl?.innerText) return clip(lbl.innerText, 120);
    }
    const parentLabel = el.closest("label");
    if (parentLabel?.innerText) return clip(parentLabel.innerText, 120);
    if (el.getAttribute("title")) return clip(el.getAttribute("title"), 120);
    if (el.tagName === "INPUT" && (el.type === "submit" || el.type === "button" || el.type === "reset")) {
      return clip(el.value, 120);
    }
    return clip(el.innerText || el.textContent || "", 120);
  };

  const roleOf = (el) => {
    const explicit = el.getAttribute("role");
    if (explicit) return explicit.toLowerCase();
    const tag = el.tagName;
    if (tag === "A") return "link";
    if (tag === "BUTTON" || tag === "SUMMARY") return "button";
    if (tag === "SELECT") return "combobox";
    if (tag === "TEXTAREA") return "textbox";
    if (tag === "INPUT") {
      const tp = (el.type || "text").toLowerCase();
      if (tp === "checkbox") return "checkbox";
      if (tp === "radio") return "radio";
      if (tp === "submit" || tp === "button" || tp === "reset") return "button";
      if (tp === "search") return "searchbox";
      return "textbox";
    }
    if (el.isContentEditable) return "textbox";
    return tag.toLowerCase();
  };

  const isVisible = (el) => {
    const style = window.getComputedStyle(el);
    if (style.display === "none" || style.visibility === "hidden" || style.opacity === "0") return false;
    const r = el.getBoundingClientRect();
    return r.width > 1 && r.height > 1;
  };

  const elements = [];
  let truncated = false;
  let seq = 0;

  const visit = (root) => {
    if (!root) return;
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT);
    let node = walker.nextNode();
    while (node) {
      if (node.shadowRoot) visit(node.shadowRoot);
      const tag = node.tagName;
      const role = (node.getAttribute("role") || "").toLowerCase();
      const hiddenInput = tag === "INPUT" && (node.type || "").toLowerCase() === "hidden";
      const interactive = !hiddenInput && (
        (tag === "A" && node.hasAttribute("href")) ||
        (tag !== "A" && INTERACTIVE_TAGS.has(tag)) ||
        INTERACTIVE_ROLES.has(role) ||
        node.isContentEditable ||
        (node.hasAttribute("tabindex") && node.getAttribute("tabindex") !== "-1")
      );
      if (interactive && isVisible(node)) {
        if (elements.length >= maxEl) {
          truncated = true;
          return;
        }
        seq++;
        const ref = "e" + seq;
        map.set(ref, node);
        const r = node.getBoundingClientRect();
        const inViewport = r.bottom > 0 && r.right > 0 && r.top < window.innerHeight && r.left < window.innerWidth;
        const item = { ref, role: roleOf(node), inViewport };
        const name = labelFor(node);
        if (name) item.name = name;
        if (tag === "A") {
          const href = node.getAttribute("href") || "";
          if (href && !href.startsWith("data:") && !href.startsWith("javascript:")) {
            item.href = clip(node.href || href, 180);
          }
        }
        if (tag === "INPUT") {
          const tp = (node.type || "text").toLowerCase();
          if (tp !== "text") item.type = tp;
          if (tp === "password") {
            if (node.value) item.value = "••••";
          } else if (tp === "checkbox" || tp === "radio") {
            item.checked = !!node.checked;
          } else if (tp !== "submit" && tp !== "button" && tp !== "reset") {
            if (node.value) item.value = clip(node.value, 120);
          }
          if (node.placeholder) item.placeholder = clip(node.placeholder, 80);
        } else if (tag === "TEXTAREA") {
          if (node.value) item.value = clip(node.value, 120);
          if (node.placeholder) item.placeholder = clip(node.placeholder, 80);
        } else if (tag === "SELECT") {
          item.value = clip(node.value, 80);
          item.options = Array.from(node.options).slice(0, 20).map(o => clip(o.text || o.value, 60));
        } else if (role === "checkbox" || role === "switch" || role === "radio") {
          const ariaChecked = node.getAttribute("aria-checked");
          if (ariaChecked === "true" || ariaChecked === "false") item.checked = ariaChecked === "true";
        }
        if (node.disabled || node.getAttribute("aria-disabled") === "true") item.disabled = true;
        elements.push(item);
      }
      node = walker.nextNode();
    }
  };

  visit(document.body || document.documentElement);

  let text = "";
  if (includeText && document.body) {
    text = String(document.body.innerText || "").replace(/\n{3,}/g, "\n\n").trim();
    if (text.length > 6000) text = text.slice(0, 6000) + "…";
  }

  return JSON.stringify({
    url: location.href || "",
    title: document.title || "",
    elements,
    truncated,
    text
  });
})()`

// --- Live CDP screencast stream for viewing & human takeover ---

type streamClientMsg struct {
	Type     string  `json:"type"`
	URL      string  `json:"url,omitempty"`
	Action   string  `json:"action,omitempty"`
	X        float64 `json:"x,omitempty"`
	Y        float64 `json:"y,omitempty"`
	DeltaX   float64 `json:"deltaX,omitempty"`
	DeltaY   float64 `json:"deltaY,omitempty"`
	Button   string  `json:"button,omitempty"`
	ClickCnt int     `json:"clickCount,omitempty"`
	Key      string  `json:"key,omitempty"`
	Code     string  `json:"code,omitempty"`
	Text     string  `json:"text,omitempty"`
	KeyCode  int     `json:"keyCode,omitempty"`
	Width    int     `json:"width,omitempty"`
	Height   int     `json:"height,omitempty"`
	Mobile   bool    `json:"mobile,omitempty"`
}

type streamServerMsg struct {
	Type    string         `json:"type"`
	TabID   string         `json:"tabId,omitempty"`
	URL     string         `json:"url,omitempty"`
	Title   string         `json:"title,omitempty"`
	Width   int            `json:"width,omitempty"`
	Height  int            `json:"height,omitempty"`
	Mobile  bool           `json:"mobile,omitempty"`
	Owner   string         `json:"owner,omitempty"`
	Epoch   uint64         `json:"epoch,omitempty"`
	Error   string         `json:"error,omitempty"`
	DataURL string         `json:"dataUrl,omitempty"`
	Element *PickedElement `json:"element,omitempty"`
}

type streamSession struct {
	mgr      *Manager
	cdp      *websocket.Conn
	client   *websocket.Conn
	tabID    string
	blocked  []int
	writeMu  sync.Mutex
	cdpMu    sync.Mutex
	seq      atomic.Int64
	pendingM sync.Mutex
	pending  map[int64]chan cdpReply
	stateMu  sync.Mutex
	width    int
	height   int
	mobile   bool
	curURL   string
	picking  bool
	moveBusy atomic.Bool
}

func writeStreamJSON(ctx context.Context, ws *websocket.Conn, msg streamServerMsg) error {
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	wCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return ws.Write(wCtx, websocket.MessageText, b)
}

func (s *streamSession) writeClient(ctx context.Context, typ websocket.MessageType, data []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	wCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return s.client.Write(wCtx, typ, data)
}

func (s *streamSession) sendJSON(ctx context.Context, msg streamServerMsg) {
	if b, err := json.Marshal(msg); err == nil {
		_ = s.writeClient(ctx, websocket.MessageText, b)
	}
}

func (s *streamSession) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := s.seq.Add(1)
	ch := make(chan cdpReply, 1)
	s.pendingM.Lock()
	s.pending[id] = ch
	s.pendingM.Unlock()
	defer func() {
		s.pendingM.Lock()
		delete(s.pending, id)
		s.pendingM.Unlock()
	}()
	payload := map[string]any{"id": id, "method": method}
	if params != nil {
		payload["params"] = params
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	s.cdpMu.Lock()
	err = s.cdp.Write(ctx, websocket.MessageText, raw)
	s.cdpMu.Unlock()
	if err != nil {
		return nil, err
	}
	cCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	select {
	case rep := <-ch:
		if rep.errMsg != "" {
			return nil, errors.New(rep.errMsg)
		}
		return rep.result, nil
	case <-cCtx.Done():
		return nil, cCtx.Err()
	}
}

func (s *streamSession) pushStillFrame(ctx context.Context) {
	raw, err := s.call(ctx, "Page.captureScreenshot", map[string]any{
		"format":  "jpeg",
		"quality": 70,
	})
	if err != nil {
		return
	}
	var shot struct {
		Data string `json:"data"`
	}
	if json.Unmarshal(raw, &shot) != nil || shot.Data == "" {
		return
	}
	if jpg, err := base64.StdEncoding.DecodeString(shot.Data); err == nil && len(jpg) > 0 {
		buf := make([]byte, 1+len(jpg))
		buf[0] = 0x01
		copy(buf[1:], jpg)
		_ = s.writeClient(ctx, websocket.MessageBinary, buf)
	}
}

func (s *streamSession) readCDPLoop(ctx context.Context) error {
	for {
		_, raw, err := s.cdp.Read(ctx)
		if err != nil {
			return err
		}
		var env struct {
			ID     int64           `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &env) != nil {
			continue
		}
		if env.ID > 0 {
			s.pendingM.Lock()
			ch := s.pending[env.ID]
			s.pendingM.Unlock()
			if ch != nil {
				rep := cdpReply{result: env.Result}
				if env.Error != nil {
					rep.errMsg = env.Error.Message
				}
				select {
				case ch <- rep:
				default:
				}
			}
			continue
		}
		switch env.Method {
		case "Page.screencastFrame":
			var frame struct {
				Data      string `json:"data"`
				SessionID int64  `json:"sessionId"`
			}
			if json.Unmarshal(env.Params, &frame) == nil {
				go func(sid int64) {
					_, _ = s.call(ctx, "Page.screencastFrameAck", map[string]any{"sessionId": sid})
				}(frame.SessionID)
				if jpg, err := base64.StdEncoding.DecodeString(frame.Data); err == nil && len(jpg) > 0 {
					buf := make([]byte, 1+len(jpg))
					buf[0] = 0x01
					copy(buf[1:], jpg)
					_ = s.writeClient(ctx, websocket.MessageBinary, buf)
				}
			}
		case "Page.frameNavigated", "Page.loadEventFired":
			go s.emitLocation(ctx)
		case "Runtime.bindingCalled":
			var bind struct {
				Name    string `json:"name"`
				Payload string `json:"payload"`
			}
			if json.Unmarshal(env.Params, &bind) == nil && bind.Name == "__leverSharedPickElement" {
				var el PickedElement
				if json.Unmarshal([]byte(bind.Payload), &el) == nil {
					s.stateMu.Lock()
					s.picking = false
					if el.URL == "" {
						el.URL = s.curURL
					}
					s.stateMu.Unlock()
					s.sendJSON(ctx, streamServerMsg{Type: "picked", TabID: s.tabID, Element: &el})
				}
			}
		}
	}
}

func (s *streamSession) emitLocation(ctx context.Context) {
	raw, err := s.call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    `JSON.stringify({url: location.href || "", title: document.title || ""})`,
		"returnByValue": true,
	})
	if err != nil {
		return
	}
	var eval struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if json.Unmarshal(raw, &eval) != nil || eval.Result.Value == "" {
		return
	}
	var loc struct {
		URL   string `json:"url"`
		Title string `json:"title"`
	}
	if json.Unmarshal([]byte(eval.Result.Value), &loc) != nil {
		return
	}
	if strings.HasPrefix(loc.URL, "http://") || strings.HasPrefix(loc.URL, "https://") {
		if _, err := ValidateURL(loc.URL, true, s.blocked...); err != nil {
			_, _ = s.call(ctx, "Page.navigate", map[string]any{"url": "about:blank"})
			s.sendJSON(ctx, streamServerMsg{Type: "error", Error: "blocked navigation: " + err.Error()})
			return
		}
	}
	s.stateMu.Lock()
	s.curURL = loc.URL
	w, h, mob := s.width, s.height, s.mobile
	s.stateMu.Unlock()
	owner, epoch := s.mgr.TabOwnerSnapshot(s.tabID)
	s.sendJSON(ctx, streamServerMsg{
		Type:   "location",
		TabID:  s.tabID,
		URL:    loc.URL,
		Title:  loc.Title,
		Width:  w,
		Height: h,
		Mobile: mob,
		Owner:  owner,
		Epoch:  epoch,
	})
}

func (s *streamSession) handleClientMsg(ctx context.Context, msg streamClientMsg) {
	switch msg.Type {
	case "refresh":
		go s.pushStillFrame(ctx)
		return
	case "screenshot":
		go func() {
			raw, err := s.call(ctx, "Page.captureScreenshot", map[string]any{"format": "png"})
			if err != nil {
				s.sendJSON(ctx, streamServerMsg{Type: "error", Error: "Screenshot failed: " + err.Error()})
				return
			}
			var shot struct {
				Data string `json:"data"`
			}
			if json.Unmarshal(raw, &shot) == nil && shot.Data != "" {
				s.sendJSON(ctx, streamServerMsg{
					Type:    "screenshot",
					TabID:   s.tabID,
					DataURL: "data:image/png;base64," + shot.Data,
				})
			}
		}()
		return
	case "pick":
		s.stateMu.Lock()
		s.picking = true
		s.stateMu.Unlock()
		go func() {
			_, _ = s.call(ctx, "Runtime.evaluate", map[string]any{"expression": sharedPickOverlayScript})
		}()
		return
	case "cancelPick":
		s.stateMu.Lock()
		s.picking = false
		s.stateMu.Unlock()
		go func() {
			_, _ = s.call(ctx, "Runtime.evaluate", map[string]any{"expression": "window.__leverSharedCancelPick && window.__leverSharedCancelPick()"})
		}()
		return
	}

	s.stateMu.Lock()
	isPicking := s.picking
	s.stateMu.Unlock()
	if isPicking && msg.Type == "mouse" {
		// Allow mouse hover/click to reach the read-only element picker overlay even in watch-only mode.
		s.dispatchMouse(ctx, msg)
		return
	}

	owner, _ := s.mgr.TabOwnerSnapshot(s.tabID)
	if owner != OwnerHuman {
		return
	}
	s.mgr.touchTab(s.tabID)
	switch msg.Type {
	case "resize":
		w, h, mobile := msg.Width, msg.Height, msg.Mobile
		if w < 240 || w > 2560 {
			w = defaultViewportW
		}
		if h < 240 || h > 2560 {
			h = defaultViewportH
		}
		s.stateMu.Lock()
		s.width, s.height, s.mobile = w, h, mobile
		s.stateMu.Unlock()
		s.mgr.syncTabViewport(s.tabID, ViewportSize{Width: w, Height: h, Mobile: mobile})
		go func() {
			_, _ = s.call(ctx, "Page.stopScreencast", nil)
			scale := 1.0
			if mobile {
				scale = 2.0
			}
			_, _ = s.call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{
				"width":             w,
				"height":            h,
				"deviceScaleFactor": scale,
				"mobile":            mobile,
			})
			_, _ = s.call(ctx, "Page.startScreencast", map[string]any{
				"format":        "jpeg",
				"quality":       70,
				"maxWidth":      w,
				"maxHeight":     h,
				"everyNthFrame": 1,
			})
			s.pushStillFrame(ctx)
			s.emitLocation(ctx)
		}()
	case "navigate":
		dest, err := ValidateURL(msg.URL, false, s.blocked...)
		if err != nil {
			s.sendJSON(ctx, streamServerMsg{Type: "error", Error: err.Error()})
			return
		}
		go func() {
			_, _ = s.call(ctx, "Page.navigate", map[string]any{"url": dest})
		}()
	case "back":
		go func() {
			_, _ = s.call(ctx, "Runtime.evaluate", map[string]any{"expression": "history.back()"})
		}()
	case "forward":
		go func() {
			_, _ = s.call(ctx, "Runtime.evaluate", map[string]any{"expression": "history.forward()"})
		}()
	case "reload":
		go func() {
			_, _ = s.call(ctx, "Page.reload", nil)
		}()
	case "mouse":
		s.dispatchMouse(ctx, msg)
	case "wheel":
		go func() {
			_, _ = s.call(ctx, "Input.dispatchMouseEvent", map[string]any{
				"type": "mouseWheel", "x": msg.X, "y": msg.Y, "deltaX": msg.DeltaX, "deltaY": msg.DeltaY,
			})
		}()
	case "key":
		if msg.Action == "char" && msg.Text != "" {
			go func() {
				_, _ = s.call(ctx, "Input.insertText", map[string]any{"text": msg.Text})
			}()
			return
		}
		cdpType := "keyDown"
		if msg.Action == "up" {
			cdpType = "keyUp"
		}
		params := map[string]any{
			"type":                  cdpType,
			"key":                   msg.Key,
			"code":                  msg.Code,
			"windowsVirtualKeyCode": msg.KeyCode,
			"nativeVirtualKeyCode":  msg.KeyCode,
		}
		if cdpType == "keyDown" && msg.Text != "" {
			params["text"] = msg.Text
			params["unmodifiedText"] = msg.Text
		}
		go func() {
			_, _ = s.call(ctx, "Input.dispatchKeyEvent", params)
		}()
	}
}

func (s *streamSession) dispatchMouse(ctx context.Context, msg streamClientMsg) {
	if msg.Action == "move" {
		if !s.moveBusy.CompareAndSwap(false, true) {
			return
		}
		go func() {
			defer s.moveBusy.Store(false)
			_, _ = s.call(ctx, "Input.dispatchMouseEvent", map[string]any{
				"type": "mouseMoved", "x": msg.X, "y": msg.Y, "button": "none",
			})
		}()
		return
	}
	cdpType := ""
	switch msg.Action {
	case "down":
		cdpType = "mousePressed"
	case "up":
		cdpType = "mouseReleased"
	default:
		return
	}
	btn := msg.Button
	if btn == "" {
		btn = "left"
	}
	clicks := msg.ClickCnt
	if clicks < 1 {
		clicks = 1
	}
	go func() {
		_, _ = s.call(ctx, "Input.dispatchMouseEvent", map[string]any{
			"type": cdpType, "x": msg.X, "y": msg.Y, "button": btn, "clickCount": clicks,
		})
	}()
}

const sharedPickOverlayScript = `(() => {
  if (window.__leverSharedCancelPick) window.__leverSharedCancelPick();
  const box = document.createElement('div');
  box.style.cssText = 'position:fixed;pointer-events:none;z-index:2147483647;border:2px solid #2563eb;background:rgba(37,99,235,0.12);border-radius:3px;transition:all 40ms ease;';
  document.documentElement.appendChild(box);
  const selectorFor = (el) => {
    if (!el || el.nodeType !== 1) return '';
    if (el.id) return '#' + CSS.escape(el.id);
    const parts = [];
    let cur = el;
    while (cur && cur.nodeType === 1 && parts.length < 4) {
      let s = cur.tagName.toLowerCase();
      if (cur.classList && cur.classList.length) {
        s += '.' + Array.from(cur.classList).slice(0, 2).map(c => CSS.escape(c)).join('.');
      }
      parts.unshift(s);
      cur = cur.parentElement;
    }
    return parts.join(' > ');
  };
  const onMove = (e) => {
    const el = document.elementFromPoint(e.clientX, e.clientY);
    if (!el || el === box) return;
    const r = el.getBoundingClientRect();
    box.style.left = r.left + 'px';
    box.style.top = r.top + 'px';
    box.style.width = r.width + 'px';
    box.style.height = r.height + 'px';
  };
  const cleanup = () => {
    document.removeEventListener('mousemove', onMove, true);
    document.removeEventListener('click', onClick, true);
    box.remove();
    delete window.__leverSharedCancelPick;
  };
  const onClick = (e) => {
    e.preventDefault();
    e.stopPropagation();
    const el = document.elementFromPoint(e.clientX, e.clientY);
    cleanup();
    if (el && typeof window.__leverSharedPickElement === 'function') {
      const isInput = el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT';
      window.__leverSharedPickElement(JSON.stringify({
        url: location.href,
        tag: el.tagName.toLowerCase(),
        text: isInput ? '' : (el.innerText || el.textContent || '').trim().replace(/\s+/g, ' ').slice(0, 120),
        selector: selectorFor(el)
      }));
    }
  };
  window.__leverSharedCancelPick = cleanup;
  document.addEventListener('mousemove', onMove, true);
  document.addEventListener('click', onClick, true);
})()`
