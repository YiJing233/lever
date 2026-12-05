package provider

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"lever/internal/model"
)

const (
	elicitOptAccept        = "accept"
	elicitOptAcceptSession = "accept_session"
	elicitOptAcceptAlways  = "accept_always"
	elicitOptDecline       = "decline"
	elicitOptCancel        = "cancel"

	permOptTurn    = "turn"
	permOptSession = "session"
	permOptDecline = "decline"
)

var elicitAllowAppRe = regexp.MustCompile(`(?i)^Allow (?:ChatGPT|Codex) to use (.+?)\?$`)

type mcpElicitationState struct {
	form           *elicitationForm
	hasPersistence bool
}

func isFormElicitationMode(mode string) bool {
	switch strings.TrimSpace(mode) {
	case "form", "openai/form", "openaiForm":
		return true
	default:
		return false
	}
}

func elicitationPersistScopes(meta object) (allowSession, allowAlways bool) {
	check := func(raw string) {
		lower := strings.ToLower(strings.TrimSpace(raw))
		switch {
		case strings.Contains(lower, "session"):
			allowSession = true
		case strings.Contains(lower, "always"),
			strings.Contains(lower, "permanent"),
			strings.Contains(lower, "forever"),
			strings.Contains(lower, "persistent"):
			allowAlways = true
		}
	}
	switch v := meta["persist"].(type) {
	case string:
		check(v)
	case []any:
		for _, entry := range v {
			if s, ok := entry.(string); ok {
				check(s)
			}
		}
	case []string:
		for _, s := range v {
			check(s)
		}
	}
	if meta["allowPersistentApproval"] == true {
		allowAlways = true
	}
	return allowSession, allowAlways
}

func elicitationDisplayTitle(meta object, message, serverName, formTitle, fallback string) string {
	if formTitle != "" {
		return formTitle
	}
	for _, entry := range arr(meta["tool_params_display"]) {
		row := obj(entry)
		if strings.EqualFold(str(row["name"]), "app") {
			if v := strings.TrimSpace(str(row["value"])); v != "" {
				return v
			}
		}
	}
	target := obj(meta["target"])
	toolParams := obj(meta["tool_params"])
	if title := strings.TrimSpace(cmp.Or(
		str(meta["app_name"]),
		str(meta["appName"]),
		str(meta["app"]),
		str(target["app"]),
		str(target["name"]),
		str(toolParams["app_name"]),
		str(toolParams["app"]),
	)); title != "" {
		return title
	}
	if m := elicitAllowAppRe.FindStringSubmatch(strings.TrimSpace(message)); len(m) == 2 {
		if name := strings.TrimSpace(m[1]); name != "" {
			return name
		}
	}
	return cmp.Or(
		strings.TrimSpace(str(meta["connector_name"])),
		strings.TrimSpace(str(meta["connectorName"])),
		strings.TrimSpace(serverName),
		fallback,
	)
}

func isUnanswerableBrowserAuth(meta object, form *elicitationForm) bool {
	if form == nil || form.empty || str(meta["codex_approval_kind"]) != "browser_auth" {
		return false
	}
	return form.required["credential_id"]
}

// buildMCPElicitationRequest parses an MCP elicitation request (supporting
// standard "form" and Codex "openai/form" envelopes, plus _meta.persist scopes).
// Unsupported requests (such as mode="url" or browser_auth credential_id prompts)
// return ok=false so the caller replies with action="cancel" rather than
// "decline" (Codex's browser plugin saves "decline" as a thread-wide site denial).
func buildMCPElicitationRequest(mode, message, serverName, explicitTitle string, schemaVal any, meta object, subagentID string, autoAccept bool) (req model.Request, state *mcpElicitationState, immediate object, ok bool) {
	if !isFormElicitationMode(mode) {
		return req, nil, nil, false
	}
	if schemaVal == nil {
		if str(meta["codex_approval_kind"]) != "mcp_tool_call" {
			return req, nil, nil, false
		}
		schemaVal = object{"type": "object", "properties": object{}}
	}
	rawSchema, err := json.Marshal(schemaVal)
	if err != nil {
		return req, nil, nil, false
	}
	form, parsed := parseElicitationForm(rawSchema, message, elicitationOptions{})
	if !parsed || isUnanswerableBrowserAuth(meta, form) {
		return req, nil, nil, false
	}
	allowSession, allowAlways := elicitationPersistScopes(meta)
	detail := strings.TrimSpace(message)
	if sub := strings.TrimSpace(str(meta["subtitle"])); sub != "" && !strings.Contains(detail, sub) {
		if detail != "" {
			detail += "\n" + sub
		} else {
			detail = sub
		}
	}
	if form.empty {
		if autoAccept && serverName != "lever" && meta["codex_requires_user_input"] != true {
			return req, nil, object{"action": "accept", "content": object{}}, true
		}
		title := elicitationDisplayTitle(meta, message, serverName, cmp.Or(form.title, strings.TrimSpace(explicitTitle)), "MCP confirmation")
		req = model.Request{
			Kind:       "approval",
			Title:      title,
			Detail:     detail,
			Questions:  []model.Question{},
			SubagentID: subagentID,
			AllowOnce:  &model.Answer{Allow: true, OptionID: elicitOptAccept, Answers: map[string][]string{}},
		}
		hasPersistence := allowSession || allowAlways
		if hasPersistence {
			options := []model.RequestOption{
				{ID: elicitOptAccept, Name: "Allow once", Allow: true},
			}
			if allowSession {
				options = append(options, model.RequestOption{ID: elicitOptAcceptSession, Name: "Allow this session", Allow: true})
			}
			if allowAlways {
				options = append(options, model.RequestOption{ID: elicitOptAcceptAlways, Name: "Always allow", Allow: true})
			}
			options = append(options,
				model.RequestOption{ID: elicitOptDecline, Name: "Decline", Allow: false},
				model.RequestOption{ID: elicitOptCancel, Name: "Cancel", Allow: false},
			)
			req.Options = options
		}
		return req, &mcpElicitationState{form: form, hasPersistence: hasPersistence}, nil, true
	}
	title := cmp.Or(form.title, strings.TrimSpace(explicitTitle), "Agent needs your input")
	req = model.Request{
		Kind:       "question",
		Title:      title,
		Detail:     detail,
		Questions:  form.questions,
		SubagentID: subagentID,
	}
	return req, &mcpElicitationState{form: form, hasPersistence: allowSession || allowAlways}, nil, true
}

// claudeElicitationGrantKey builds a scoped cache key for empty, non-Lever
// consent elicitations on Claude Code. Returns ("", false) when the request
// must not be cached across calls.
func claudeElicitationGrantKey(serverName, message string, meta object, state *mcpElicitationState) (string, bool) {
	server := strings.TrimSpace(serverName)
	msg := strings.TrimSpace(message)
	if state == nil || state.form == nil || !state.form.empty {
		return "", false
	}
	if server == "" || strings.EqualFold(server, "lever") || msg == "" {
		return "", false
	}
	if meta["codex_requires_user_input"] == true {
		return "", false
	}
	return server + "\x00" + msg, true
}

// ensureElicitationSessionOption ensures an approval-style elicitation offers
// "Allow this session" even when the CLI/server omits _meta.persist (Claude CLI
// drops _meta.persist in replies, so Lever remembers session grants per resident).
func ensureElicitationSessionOption(req *model.Request) {
	if req == nil || req.Kind != "approval" {
		return
	}
	if len(req.Options) == 0 {
		req.Options = []model.RequestOption{
			{ID: elicitOptAccept, Name: "Allow once", Allow: true},
			{ID: elicitOptAcceptSession, Name: "Allow this session", Allow: true},
			{ID: elicitOptDecline, Name: "Decline", Allow: false},
			{ID: elicitOptCancel, Name: "Cancel", Allow: false},
		}
		return
	}
	if slices.ContainsFunc(req.Options, func(opt model.RequestOption) bool { return opt.ID == elicitOptAcceptSession }) {
		return
	}
	insertAt := 1
	if idx := slices.IndexFunc(req.Options, func(opt model.RequestOption) bool { return opt.ID == elicitOptAccept }); idx >= 0 {
		insertAt = idx + 1
	} else {
		insertAt = 0
	}
	req.Options = slices.Insert(req.Options, insertAt, model.RequestOption{
		ID: elicitOptAcceptSession, Name: "Allow this session", Allow: true,
	})
}

func (s *mcpElicitationState) response(answer model.Answer) object {
	if s == nil || s.form == nil {
		return object{"action": "cancel"}
	}
	if s.form.empty {
		switch answer.OptionID {
		case elicitOptCancel:
			return object{"action": "cancel"}
		case elicitOptDecline:
			return object{"action": "decline"}
		case elicitOptAcceptSession:
			return object{"action": "accept", "content": object{}, "_meta": object{"persist": "session"}}
		case elicitOptAcceptAlways:
			return object{"action": "accept", "content": object{}, "_meta": object{"persist": "always"}}
		}
		if answer.Allow {
			return object{"action": "accept", "content": object{}}
		}
		return object{"action": "decline"}
	}
	if !answer.Allow {
		return object{"action": "cancel"}
	}
	content, ok := s.form.content(answer.Answers)
	if !ok {
		return object{"action": "cancel"}
	}
	return object{"action": "accept", "content": content}
}

func buildCodexPermissionsRequest(q object) model.Request {
	parts := []string{}
	if reason := strings.TrimSpace(str(q["reason"])); reason != "" {
		parts = append(parts, reason)
	}
	perms := obj(q["permissions"])
	if netPerm := obj(perms["network"]); netPerm["enabled"] == true {
		parts = append(parts, "Network access: enabled")
	}
	if fsPerm := obj(perms["fileSystem"]); len(fsPerm) > 0 {
		parts = append(parts, pretty(fsPerm))
	}
	detail := strings.TrimSpace(strings.Join(parts, "\n\n"))
	if detail == "" {
		detail = pretty(q)
	}
	return model.Request{
		Kind:      "approval",
		Title:     "Allow additional permissions",
		Detail:    clip(detail),
		Questions: []model.Question{},
		Options: []model.RequestOption{
			{ID: permOptTurn, Name: "Allow for turn", Allow: true},
			{ID: permOptSession, Name: "Allow for session", Allow: true},
			{ID: permOptDecline, Name: "Decline", Allow: false},
		},
		AllowOnce: &model.Answer{Allow: true, OptionID: permOptTurn, Answers: map[string][]string{}},
	}
}

func codexPermissionsResponse(requested any, answer model.Answer) object {
	if !answer.Allow || answer.OptionID == permOptDecline {
		return object{"permissions": object{}, "scope": "turn"}
	}
	scope := "turn"
	if answer.OptionID == permOptSession {
		scope = "session"
	}
	granted := requested
	if granted == nil {
		granted = object{}
	}
	return object{"permissions": granted, "scope": scope}
}

// codexToolSurfaceTitle derives a human-readable title for Codex native
// browser-use and computer-use MCP tool calls (node_repl / cua_repl).
func codexToolSurfaceTitle(v object) (string, bool) {
	result := obj(v["result"])
	meta := obj(result["_meta"])
	surface := obj(meta["codex/toolSurface"])
	appCtx := obj(v["appContext"])
	args := obj(v["arguments"])
	switch str(surface["kind"]) {
	case "browserUse":
		name := formatCodexBrowserName(cmp.Or(
			str(appCtx["appName"]),
			str(surface["browserFamily"]),
			str(surface["backend"]),
		))
		page := codexBrowserSurfacePage(surface, obj(meta["browser_use"]))
		if page != "" {
			return fmt.Sprintf("%s · %s", name, page), true
		}
		return name, true
	case "computerUse":
		appName := strings.TrimSpace(cmp.Or(
			str(appCtx["appName"]),
			str(args["appName"]),
			str(args["application"]),
			str(args["app"]),
			codexSurfaceAppName(surface["app"]),
		))
		if appName != "" {
			return "Computer Use · " + appName, true
		}
		return "Computer Use", true
	}
	server := strings.ToLower(strings.TrimSpace(str(v["server"])))
	tool := strings.ToLower(strings.TrimSpace(str(v["tool"])))
	if (server == "node_repl" || server == "cua_repl") && tool == "js" {
		code := str(args["code"])
		switch {
		case strings.Contains(code, "@oai/sky") || strings.Contains(code, "sky."):
			return "Computer Use", true
		case strings.Contains(code, "browser-client") || strings.Contains(code, "setupBrowserRuntime") || strings.Contains(code, "agent.browsers") || strings.Contains(code, "browser_user_"):
			return "Browser", true
		case server == "cua_repl":
			return "Computer Use", true
		}
	}
	return "", false
}

func formatCodexBrowserName(raw string) string {
	s := strings.TrimSpace(raw)
	switch strings.ToLower(s) {
	case "", "iab", "cdp", "extension", "mcpapps":
		return "Browser"
	case "chrome":
		return "Chrome"
	case "edge":
		return "Edge"
	case "brave":
		return "Brave"
	case "arc":
		return "Arc"
	case "vivaldi":
		return "Vivaldi"
	case "opera":
		return "Opera"
	default:
		return s
	}
}

func codexBrowserSurfacePage(surface, browserUse object) string {
	candidates := []string{
		str(obj(surface["screenshot"])["pageUrl"]),
		str(browserUse["url"]),
	}
	tabs := slices.Clone(arr(surface["openTabs"]))
	slices.Reverse(tabs)
	for _, entry := range tabs {
		if u := str(obj(entry)["url"]); u != "" {
			candidates = append(candidates, u)
			break
		}
	}
	for _, raw := range candidates {
		raw = strings.TrimSpace(raw)
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			continue
		}
		display := u.Host
		if u.Path != "" && u.Path != "/" {
			p := u.Path
			if len(p) > 40 {
				p = p[:37] + "..."
			}
			display += p
		}
		return display
	}
	return ""
}

func codexSurfaceAppName(raw any) string {
	switch v := raw.(type) {
	case string:
		return formatCodexAppID(v)
	case map[string]any:
		if name := strings.TrimSpace(cmp.Or(str(v["displayName"]), str(v["name"]))); name != "" {
			return name
		}
		return formatCodexAppID(cmp.Or(str(v["bundleId"]), str(v["appId"]), str(v["id"])))
	default:
		return ""
	}
}

func formatCodexAppID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.Contains(s, ".") && !strings.Contains(s, " ") {
		parts := strings.Split(s, ".")
		if last := strings.TrimSpace(parts[len(parts)-1]); last != "" {
			return last
		}
	}
	return s
}
