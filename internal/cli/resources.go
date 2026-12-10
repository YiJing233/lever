package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"lever/internal/app"
	"lever/internal/model"
)

func runAgent(args []string, dataDir string, in io.Reader, out, errOut io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(out, "Usage: lever agent list [--full] [--archived] [flags]")
		fmt.Fprintln(out, "       lever agent get --id <id> [flags]")
		fmt.Fprintln(out, "       lever agent create --name <name> --provider <id> --root <dir> [--root <dir2>...] [--model <m>] [--permission <p>] [--instructions <text>] [flags]")
		fmt.Fprintln(out, "       lever agent update --id <id> [--name <name>] [--provider <id>] [--model <m>] [--permission <p>] [--instructions <text>] [--archive=true|false] [flags]")
		return nil
	}
	token := strings.TrimSpace(os.Getenv(executionTokenEnv))
	switch args[0] {
	case "list":
		flags := flag.NewFlagSet("lever agent list", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var full, archived bool
		flags.BoolVar(&full, "full", false, "Return full Agent profiles")
		flags.BoolVar(&archived, "archived", false, "Include archived Agents (requires --full)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		query := url.Values{}
		if full {
			query.Set("full", "true")
		}
		if archived {
			query.Set("full", "true")
			query.Set("archived", "true")
		}
		path := "/agents"
		if encoded := query.Encode(); encoded != "" {
			path += "?" + encoded
		}
		return request(dataDir, http.MethodGet, path, token, nil, out)
	case "get":
		flags := flag.NewFlagSet("lever agent get", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var id string
		flags.StringVar(&id, "id", "", "Agent ID (required)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		id = strings.TrimSpace(id)
		if id == "" {
			return errors.New("--id is required")
		}
		return request(dataDir, http.MethodGet, "/agents/"+url.PathEscape(id), token, nil, out)
	case "create":
		flags := flag.NewFlagSet("lever agent create", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var jsonRaw, name, providerID, modelID, permission, instructions, requestKey string
		var roots stringList
		flags.StringVar(&jsonRaw, "json", "", "Full model.Agent JSON payload, or '-' to read stdin")
		flags.StringVar(&name, "name", "", "Agent name (required without --json)")
		flags.StringVar(&providerID, "provider", "", "Provider ID, e.g. codex, claude, pi, antigravity (required outside an active Lever execution)")
		flags.Var(&roots, "root", "Scope directory path (repeatable; at least one required outside an active Lever execution)")
		flags.StringVar(&modelID, "model", "", "Default model ID")
		flags.StringVar(&permission, "permission", "", "Agent policy: ask, auto, full_access, or empty to follow global")
		flags.StringVar(&instructions, "instructions", "", "Agent instructions")
		flags.StringVar(&requestKey, "request-key", "", "Stable idempotency key (required inside an active Lever execution)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		hasOperatorFlags := strings.TrimSpace(jsonRaw) != "" || strings.TrimSpace(providerID) != "" || len(roots) > 0 || strings.TrimSpace(modelID) != "" || strings.TrimSpace(permission) != ""
		if token != "" && !hasOperatorFlags {
			if strings.TrimSpace(name) == "" || strings.TrimSpace(requestKey) == "" {
				return errors.New("--name and --request-key are required (or pass --provider and --root to create a custom Agent)")
			}
			return request(dataDir, http.MethodPost, "/agents", token, app.AgentCreateInput{
				Name:         strings.TrimSpace(name),
				Instructions: instructions,
				RequestKey:   strings.TrimSpace(requestKey),
			}, out)
		}
		var agent model.Agent
		if strings.TrimSpace(jsonRaw) != "" {
			if err := readJSONArg(jsonRaw, in, 2<<20, &agent); err != nil {
				return err
			}
		} else {
			if strings.TrimSpace(name) == "" || strings.TrimSpace(providerID) == "" || len(roots) == 0 {
				return errors.New("--name, --provider, and at least one --root are required")
			}
			scopeRoots := make([]model.Root, 0, len(roots))
			for _, dir := range roots {
				scopeRoots = append(scopeRoots, model.Root{Path: dir})
			}
			agent = model.Agent{
				Name: strings.TrimSpace(name),
				Profile: model.Profile{
					Scope:        model.Scope{Roots: scopeRoots},
					Provider:     strings.TrimSpace(providerID),
					Model:        strings.TrimSpace(modelID),
					Permission:   model.AgentPermissionPolicy(strings.TrimSpace(permission)),
					Instructions: instructions,
					Skills:       []string{},
					Delegations:  []model.DelegationRule{},
				},
			}
		}
		return request(dataDir, http.MethodPost, "/agents", token, agent, out)
	case "update":
		flags := flag.NewFlagSet("lever agent update", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var id, jsonRaw, name, providerID, modelID, permission, instructions string
		var roots stringList
		var archive optionalBool
		flags.StringVar(&id, "id", "", "Agent ID (required)")
		flags.StringVar(&jsonRaw, "json", "", "Full model.Agent JSON payload, or '-' to read stdin")
		flags.StringVar(&name, "name", "", "Updated Agent name")
		flags.StringVar(&providerID, "provider", "", "Updated provider ID")
		flags.StringVar(&modelID, "model", "", "Updated default model ID")
		flags.StringVar(&permission, "permission", "", "Agent policy: ask, auto, full_access, or empty to follow global")
		flags.StringVar(&instructions, "instructions", "", "Updated instructions")
		flags.Var(&roots, "root", "Replace scope roots (repeatable)")
		flags.Var(&archive, "archive", "Archive or unarchive Agent (true/false)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		id = strings.TrimSpace(id)
		if id == "" {
			return errors.New("--id is required")
		}
		var agent model.Agent
		if strings.TrimSpace(jsonRaw) != "" {
			if err := readJSONArg(jsonRaw, in, 2<<20, &agent); err != nil {
				return err
			}
			if agent.UpdatedAt == "" {
				var current model.Agent
				if err := requestDecode(context.Background(), dataDir, http.MethodGet, "/agents/"+url.PathEscape(id), token, nil, nil, 10*time.Second, &current); err != nil {
					return err
				}
				agent.UpdatedAt = current.UpdatedAt
			}
		} else {
			if err := requestDecode(context.Background(), dataDir, http.MethodGet, "/agents/"+url.PathEscape(id), token, nil, nil, 10*time.Second, &agent); err != nil {
				return err
			}
			setFlags := map[string]bool{}
			flags.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
			if setFlags["name"] {
				agent.Name = strings.TrimSpace(name)
			}
			if setFlags["provider"] {
				agent.Profile.Provider = strings.TrimSpace(providerID)
			}
			if setFlags["model"] {
				agent.Profile.Model = strings.TrimSpace(modelID)
			}
			if setFlags["permission"] {
				agent.Profile.Permission = model.AgentPermissionPolicy(strings.TrimSpace(permission))
			}
			if setFlags["instructions"] {
				agent.Profile.Instructions = instructions
			}
			if len(roots) > 0 {
				nextRoots := make([]model.Root, 0, len(roots))
				for _, dir := range roots {
					nextRoots = append(nextRoots, model.Root{Path: dir})
				}
				agent.Profile.Roots = nextRoots
				agent.Profile.PrimaryRootID = ""
			}
			if archive.set {
				agent.Archived = archive.value
			}
		}
		return request(dataDir, http.MethodPut, "/agents/"+url.PathEscape(id), token, agent, out)
	default:
		return fmt.Errorf("unknown agent command %q", args[0])
	}
}

func runProviders(args []string, dataDir string, out, errOut io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(out, "Usage: lever providers list [--login] [flags]")
		fmt.Fprintln(out, "       lever providers models --provider <id> [--cwd <dir>] [--refresh] [flags]")
		return nil
	}
	token := strings.TrimSpace(os.Getenv(executionTokenEnv))
	switch args[0] {
	case "list":
		flags := flag.NewFlagSet("lever providers list", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var checkLogin bool
		flags.BoolVar(&checkLogin, "login", false, "Probe login status for available providers")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		path := "/providers"
		if checkLogin {
			path += "?login=true"
		}
		return requestWithTimeout(dataDir, http.MethodGet, path, token, nil, nil, 30*time.Second, out)
	case "models":
		flags := flag.NewFlagSet("lever providers models", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var providerID, cwd string
		var refresh bool
		flags.StringVar(&providerID, "provider", "", "Provider ID (required)")
		flags.StringVar(&cwd, "cwd", "", "Working directory context for model discovery")
		flags.BoolVar(&refresh, "refresh", false, "Bypass cached model catalog")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		providerID = strings.TrimSpace(providerID)
		if providerID == "" {
			return errors.New("--provider is required")
		}
		query := url.Values{}
		if strings.TrimSpace(cwd) != "" {
			query.Set("cwd", strings.TrimSpace(cwd))
		}
		if refresh {
			query.Set("refresh", "true")
		}
		path := "/providers/" + url.PathEscape(providerID) + "/models"
		if encoded := query.Encode(); encoded != "" {
			path += "?" + encoded
		}
		return requestWithTimeout(dataDir, http.MethodGet, path, token, nil, nil, 30*time.Second, out)
	default:
		return fmt.Errorf("unknown providers command %q", args[0])
	}
}

func runIssues(args []string, dataDir string, out, errOut io.Writer, legacyAlias bool) error {
	cmdName := "issues"
	if legacyAlias {
		cmdName = "work-items"
	}
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintf(out, "Usage: lever %s list [--source-kind manual|external|note|automation] [--status <status>] [--agent <id>] [--done=true|false] [--archived=true|false] [flags]\n", cmdName)
		fmt.Fprintf(out, "       lever %s get --id <id> [flags]\n", cmdName)
		fmt.Fprintf(out, "       lever %s create [--agent <id>] --title <title> [--body <text>] [--local-note <text>] [--project <name>] [--priority urgent|high|medium|low] [--request-key <key>] [flags]\n", cmdName)
		fmt.Fprintf(out, "       lever %s update --id <id> [--title ...] [--body ...] [--local-note ...] [--project ...] [--priority ...] [--assignee ...] [--status ...] [--done=true|false] [--archived=true|false] [flags]\n", cmdName)
		fmt.Fprintf(out, "       lever %s delete --id <id> [flags]\n", cmdName)
		fmt.Fprintf(out, "       lever %s dispatch --id <id> --agent <id> [--note <text>] [--mode execute|plan|clarify] [--immediate] [--working-copy <id>] [--provider ...] [--model ...] [--effort ...] [--permission ...] [flags]\n", cmdName)
		return nil
	}
	token := strings.TrimSpace(os.Getenv(executionTokenEnv))
	switch args[0] {
	case "list":
		flags := flag.NewFlagSet("lever "+cmdName+" list", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var agentID, sourceKind, status, boardStatus string
		var done, archived optionalBool
		flags.StringVar(&agentID, "agent", "", "Filter by Agent ID")
		flags.StringVar(&sourceKind, "source-kind", "", "Filter by source kind (manual, external, note, automation)")
		flags.StringVar(&status, "status", "", "Filter by issue status (triage, todo, in_progress, in_review, done, cancelled)")
		flags.StringVar(&boardStatus, "board-status", "", "Filter by board status (triage, todo, queued, running, attention, review, done, archived)")
		flags.Var(&done, "done", "Filter by completion status (true/false)")
		flags.Var(&archived, "archived", "Filter by archived state (true/false)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		query := url.Values{}
		if strings.TrimSpace(agentID) != "" {
			query.Set("agent", strings.TrimSpace(agentID))
		}
		if strings.TrimSpace(sourceKind) != "" {
			query.Set("source_kind", strings.TrimSpace(sourceKind))
		} else if legacyAlias {
			query.Set("source_kind", "manual")
		}
		if strings.TrimSpace(status) != "" {
			query.Set("status", strings.TrimSpace(status))
		}
		if strings.TrimSpace(boardStatus) != "" {
			query.Set("board_status", strings.TrimSpace(boardStatus))
		}
		if done.set {
			query.Set("done", done.String())
		}
		if archived.set {
			query.Set("archived", archived.String())
		}
		path := "/issues"
		if encoded := query.Encode(); encoded != "" {
			path += "?" + encoded
		}
		return request(dataDir, http.MethodGet, path, token, nil, out)
	case "get":
		flags := flag.NewFlagSet("lever "+cmdName+" get", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var id string
		flags.StringVar(&id, "id", "", "Issue ID (required)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		id = strings.TrimSpace(id)
		if id == "" {
			return errors.New("--id is required")
		}
		return request(dataDir, http.MethodGet, "/issues/"+url.PathEscape(id), token, nil, out)
	case "create":
		flags := flag.NewFlagSet("lever "+cmdName+" create", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var item model.WorkItemInput
		var agentID, project, priority, localNote string
		flags.StringVar(&agentID, "agent", "", "Agent ID from lever agent list")
		flags.StringVar(&item.Title, "title", "", "Issue title (required)")
		flags.StringVar(&item.Body, "body", "", "Description for the issue")
		flags.StringVar(&localNote, "local-note", "", "Optional local annotation")
		flags.StringVar(&project, "project", "", "Optional project label")
		flags.StringVar(&priority, "priority", "", "Optional priority (urgent, high, medium, low)")
		flags.StringVar(&item.RequestKey, "request-key", "", "Stable key to reuse when retrying a creation")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		agentID = strings.TrimSpace(agentID)
		if strings.TrimSpace(item.Title) == "" {
			return errors.New("--title is required")
		}
		if token != "" && agentID == "" {
			if strings.TrimSpace(item.RequestKey) == "" {
				return errors.New("--request-key is required inside an active Lever execution (or pass --agent <id>)")
			}
			return request(dataDir, http.MethodPost, "/issues/propose", token, item, out)
		}
		if legacyAlias {
			if agentID == "" {
				return errors.New("--agent and --title are required")
			}
			return request(dataDir, http.MethodPost, "/agents/"+url.PathEscape(agentID)+"/issues", token, item, out)
		}
		if agentID != "" && project == "" && priority == "" && localNote == "" {
			return request(dataDir, http.MethodPost, "/agents/"+url.PathEscape(agentID)+"/issues", token, item, out)
		}
		createInput := model.IssueCreate{
			Title:           item.Title,
			Body:            item.Body,
			LocalNote:       localNote,
			Project:         project,
			Priority:        model.WorkItemPriority(strings.TrimSpace(priority)),
			AssigneeAgentID: agentID,
			RequestKey:      item.RequestKey,
		}
		return request(dataDir, http.MethodPost, "/issues", token, createInput, out)
	case "update":
		flags := flag.NewFlagSet("lever "+cmdName+" update", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var id, title, body, localNote, project, priority, assignee, status, action string
		var done, archived optionalBool
		flags.StringVar(&id, "id", "", "Issue ID (required)")
		flags.StringVar(&title, "title", "", "Updated title")
		flags.StringVar(&body, "body", "", "Updated body")
		flags.StringVar(&localNote, "local-note", "", "Updated local note")
		flags.StringVar(&project, "project", "", "Updated project")
		flags.StringVar(&priority, "priority", "", "Updated priority (urgent, high, medium, low, or empty)")
		flags.StringVar(&assignee, "assignee", "", "Updated assignee Agent ID")
		flags.StringVar(&status, "status", "", "Updated status (triage, todo, in_progress, in_review, done, cancelled)")
		flags.StringVar(&action, "action", "", "Optional workflow action (accept, unaccept, withdraw, return_to_todo)")
		flags.Var(&done, "done", "Completion state (true/false)")
		flags.Var(&archived, "archived", "Archived state (true/false)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		id = strings.TrimSpace(id)
		if id == "" {
			return errors.New("--id is required")
		}
		setFlags := map[string]bool{}
		flags.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
		var update model.IssueUpdate
		if setFlags["title"] {
			update.Title = &title
		}
		if setFlags["body"] {
			update.Body = &body
		}
		if setFlags["local-note"] {
			update.LocalNote = &localNote
		}
		if setFlags["project"] {
			update.Project = &project
		}
		if setFlags["priority"] {
			p := model.WorkItemPriority(strings.TrimSpace(priority))
			update.Priority = &p
		}
		if setFlags["assignee"] {
			update.AssigneeAgentID = &assignee
		}
		if setFlags["status"] {
			st := model.IssueStatus(strings.TrimSpace(status))
			update.Status = &st
		}
		if setFlags["action"] {
			update.Action = strings.TrimSpace(action)
		}
		if done.set {
			v := done.value
			update.Done = &v
		}
		if archived.set {
			v := archived.value
			update.Archived = &v
		}
		return request(dataDir, http.MethodPatch, "/issues/"+url.PathEscape(id), token, update, out)
	case "delete":
		flags := flag.NewFlagSet("lever "+cmdName+" delete", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var id string
		flags.StringVar(&id, "id", "", "Issue ID (required)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		id = strings.TrimSpace(id)
		if id == "" {
			return errors.New("--id is required")
		}
		return request(dataDir, http.MethodDelete, "/issues/"+url.PathEscape(id), token, nil, out)
	case "dispatch":
		flags := flag.NewFlagSet("lever "+cmdName+" dispatch", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var id, agentID, workingCopyID, note, commandID, mode string
		var immediate bool
		var sel selectionFlags
		flags.StringVar(&id, "id", "", "Issue ID (required)")
		flags.StringVar(&agentID, "agent", "", "Target Agent ID (required)")
		flags.StringVar(&workingCopyID, "working-copy", "", "Optional working copy ID")
		flags.StringVar(&note, "note", "", "Optional dispatch note")
		flags.StringVar(&mode, "mode", "", "Optional dispatch mode (execute, plan, clarify)")
		flags.BoolVar(&immediate, "immediate", false, "Start immediately instead of queuing")
		flags.StringVar(&commandID, "command-id", "", "Optional idempotency command ID")
		sel.register(flags)
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		id = strings.TrimSpace(id)
		agentID = strings.TrimSpace(agentID)
		if id == "" || agentID == "" {
			return errors.New("--id and --agent are required")
		}
		if strings.TrimSpace(commandID) == "" {
			commandID = app.ID()
		}
		if legacyAlias && !immediate {
			// Legacy `lever work-items dispatch` historically dispatched immediately.
			immediate = true
		}
		input := model.IssueDispatchInput{
			CommandID:     strings.TrimSpace(commandID),
			AgentID:       agentID,
			WorkingCopyID: strings.TrimSpace(workingCopyID),
			Selection:     sel.toSelection(),
			Note:          note,
			Mode:          model.TaskDispatchMode(strings.TrimSpace(mode)),
			Immediate:     immediate,
		}
		return request(dataDir, http.MethodPost, "/issues/"+url.PathEscape(id)+"/dispatch", token, input, out)
	default:
		return fmt.Errorf("unknown %s command %q", cmdName, args[0])
	}
}

func runNotes(args []string, dataDir string, in io.Reader, out, errOut io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(out, "Usage: lever notes list [flags]")
		fmt.Fprintln(out, "       lever notes get --id <id> [flags]")
		fmt.Fprintln(out, "       lever notes create --title <title> [--text <markdown|->] [--directory <dir>] [flags]")
		fmt.Fprintln(out, "       lever notes update --id <id> [--title <title>] [--project <name>] [--text <text|->] [flags]")
		fmt.Fprintln(out, "       lever notes append --id <id> --text <text|-> [flags]")
		return nil
	}
	token := strings.TrimSpace(os.Getenv(executionTokenEnv))
	switch args[0] {
	case "list":
		flags := flag.NewFlagSet("lever notes list", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		return request(dataDir, http.MethodGet, "/notes", token, nil, out)
	case "get":
		flags := flag.NewFlagSet("lever notes get", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var id string
		flags.StringVar(&id, "id", "", "Note ID (required)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		id = strings.TrimSpace(id)
		if id == "" {
			return errors.New("--id is required")
		}
		return request(dataDir, http.MethodGet, "/notes/"+url.PathEscape(id), token, nil, out)
	case "create":
		flags := flag.NewFlagSet("lever notes create", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var id, title, text, dir string
		flags.StringVar(&id, "id", "", "Optional note ID")
		flags.StringVar(&title, "title", "", "Note title (required)")
		flags.StringVar(&text, "text", "", "Optional initial note text (or '-' to read stdin)")
		flags.StringVar(&dir, "directory", "", "Optional note directory")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		title = strings.TrimSpace(title)
		if title == "" {
			return errors.New("--title is required")
		}
		body, err := readTextArg(text, in, 1<<20)
		if err != nil {
			return err
		}
		if strings.TrimSpace(id) == "" {
			id = app.ID()
		}
		note := model.TaskNote{
			ID:        strings.TrimSpace(id),
			Title:     title,
			Directory: strings.TrimSpace(dir),
			Markdown:  body,
		}
		return request(dataDir, http.MethodPost, "/notes", token, note, out)
	case "update":
		flags := flag.NewFlagSet("lever notes update", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var id, title, project, text string
		flags.StringVar(&id, "id", "", "Note ID (required)")
		flags.StringVar(&title, "title", "", "Updated title")
		flags.StringVar(&project, "project", "", "Updated project")
		flags.StringVar(&text, "text", "", "Replace body text (or '-' to read stdin)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		id = strings.TrimSpace(id)
		if id == "" {
			return errors.New("--id is required")
		}
		setFlags := map[string]bool{}
		flags.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
		patch := map[string]any{}
		if setFlags["title"] {
			patch["title"] = title
		}
		if setFlags["project"] {
			patch["project"] = project
		}
		if setFlags["text"] {
			body, err := readTextArg(text, in, 1<<20)
			if err != nil {
				return err
			}
			patch["text"] = body
		}
		if len(patch) == 0 {
			return errors.New("specify at least one of --title, --project, or --text")
		}
		return request(dataDir, http.MethodPatch, "/notes/"+url.PathEscape(id), token, patch, out)
	case "append":
		flags := flag.NewFlagSet("lever notes append", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var id, text string
		flags.StringVar(&id, "id", "", "Note ID (required)")
		flags.StringVar(&text, "text", "", "Text to append (or '-' to read stdin, required)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		id = strings.TrimSpace(id)
		if id == "" {
			return errors.New("--id is required")
		}
		setFlags := map[string]bool{}
		flags.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
		if !setFlags["text"] {
			return errors.New("--text is required")
		}
		body, err := readTextArg(text, in, 1<<20)
		if err != nil {
			return err
		}
		return request(dataDir, http.MethodPatch, "/notes/"+url.PathEscape(id), token, map[string]any{"appendText": body}, out)
	default:
		return fmt.Errorf("unknown notes command %q", args[0])
	}
}
