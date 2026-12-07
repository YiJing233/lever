package browseruse

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

type cdpReply struct {
	result json.RawMessage
	errMsg string
}

type cdpClient struct {
	conn     *websocket.Conn
	writeMu  sync.Mutex
	seq      atomic.Int64
	pendingM sync.Mutex
	pending  map[int64]chan cdpReply
	done     chan struct{}
	closeSeq sync.Once

	logMu   sync.Mutex
	console []string
	dialog  string
}

func dialCDPClient(ctx context.Context, wsURL string) (*cdpClient, error) {
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(32 << 20)
	c := &cdpClient{
		conn:    conn,
		pending: map[int64]chan cdpReply{},
		done:    make(chan struct{}),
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
		case "Page.javascriptDialogOpening":
			var d struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			}
			if json.Unmarshal(env.Params, &d) == nil {
				c.logMu.Lock()
				c.dialog = fmt.Sprintf("[%s] %s", d.Type, d.Message)
				c.logMu.Unlock()
			}
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				_, _ = c.call(ctx, "Page.handleJavaScriptDialog", map[string]any{"accept": false})
			}()
		case "Runtime.consoleAPICalled":
			var evt struct {
				Type string `json:"type"`
				Args []struct {
					Value       any    `json:"value"`
					Description string `json:"description"`
				} `json:"args"`
			}
			if json.Unmarshal(env.Params, &evt) == nil && (evt.Type == "error" || evt.Type == "warning") {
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
					c.recordConsole(evt.Type + ": " + line)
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
				}
			}
		}
	}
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

func (c *cdpClient) lastDialog() string {
	c.logMu.Lock()
	defer c.logMu.Unlock()
	return c.dialog
}

func (c *cdpClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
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
	raw, err := c.call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
		"awaitPromise":  true,
	})
	if err != nil {
		return "", err
	}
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

func (c *cdpClient) snapshot(ctx context.Context, epoch uint64, maxElements int, includeText bool) (pageSnapshot, error) {
	script := fmt.Sprintf(snapshotJS, epoch, maxElements, includeText)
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
	return out, nil
}

type point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

func (c *cdpClient) resolveRefCenter(ctx context.Context, epoch uint64, ref string) (point, error) {
	refJSON, _ := json.Marshal(ref)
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

func (c *cdpClient) focusAndClearRef(ctx context.Context, epoch uint64, ref string) error {
	refJSON, _ := json.Marshal(ref)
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
		return err
	}
	if msg != "" {
		return errors.New(msg)
	}
	return nil
}

func (c *cdpClient) selectOption(ctx context.Context, epoch uint64, ref, value string) error {
	refJSON, _ := json.Marshal(ref)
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

func (c *cdpClient) pressKey(ctx context.Context, key string) error {
	key = strings.TrimSpace(key)
	code, keyCode, text := keyMeta(key)
	down := map[string]any{
		"type": "keyDown", "key": key, "code": code,
		"windowsVirtualKeyCode": keyCode, "nativeVirtualKeyCode": keyCode,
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
			return "", int(key[0]), key
		}
		return key, 0, ""
	}
}

// snapshotJS walks document & open shadow roots without mutating the DOM,
// masks password inputs before serialization, and records element references
// under Symbol.for("lever.browser.refs") scoped to the current takeover epoch.
const snapshotJS = `(() => {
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
}

type streamServerMsg struct {
	Type   string `json:"type"`
	TabID  string `json:"tabId,omitempty"`
	URL    string `json:"url,omitempty"`
	Title  string `json:"title,omitempty"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
	Owner  string `json:"owner,omitempty"`
	Epoch  uint64 `json:"epoch,omitempty"`
	Error  string `json:"error,omitempty"`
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
	width    int
	height   int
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
	owner, epoch := s.mgr.TabOwnerSnapshot(s.tabID)
	s.sendJSON(ctx, streamServerMsg{
		Type:  "location",
		TabID: s.tabID,
		URL:   loc.URL,
		Title: loc.Title,
		Owner: owner,
		Epoch: epoch,
	})
}

func (s *streamSession) handleClientMsg(ctx context.Context, msg streamClientMsg) {
	if msg.Type == "refresh" {
		go s.pushStillFrame(ctx)
		return
	}
	owner, _ := s.mgr.TabOwnerSnapshot(s.tabID)
	if owner != OwnerHuman {
		return
	}
	s.mgr.touchTab(s.tabID)
	switch msg.Type {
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
