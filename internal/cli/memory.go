package cli

import (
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
)

func readTextOrStdin(raw string, in io.Reader, limit int64) (string, error) {
	if raw != "-" {
		return raw, nil
	}
	if in == nil {
		return "", errors.New("stdin is unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(in, limit+1))
	if err != nil {
		return "", err
	}
	if int64(len(data)) > limit {
		return "", fmt.Errorf("input exceeds %d bytes", limit)
	}
	return string(data), nil
}

func runMemory(args []string, dataDir string, in io.Reader, out, errOut io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(out, "Usage: lever memory read [--scope agent|automation] [--agent <id> | --automation <id>] [flags]")
		fmt.Fprintln(out, "       lever memory append --text <text|-> [--scope agent|automation] [--agent <id> | --automation <id>] [flags]")
		fmt.Fprintln(out, "       lever memory replace --old <text|-> [--new <text|->] [--scope agent|automation] [--agent <id> | --automation <id>] [flags]")
		fmt.Fprintln(out, "       lever memory utterances [--cursor <seq>] [--limit <n>] [flags]")
		fmt.Fprintln(out, "       lever memory suggest [--action add|replace] [--text <text>] [--old <text>] [--reason <text>] [--session <id>] [--run <id>] [flags]")
		return nil
	}
	token := strings.TrimSpace(os.Getenv(executionTokenEnv))
	switch args[0] {
	case "read":
		flags := flag.NewFlagSet("lever memory read", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var scope, agentID, automationID string
		flags.StringVar(&scope, "scope", "", "Memory scope: agent (default) or automation")
		flags.StringVar(&agentID, "agent", "", "Agent ID (required outside an active Lever execution for agent scope)")
		flags.StringVar(&automationID, "automation", "", "Automation ID (required outside an active Lever execution for automation scope)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		scope = strings.TrimSpace(scope)
		agentID = strings.TrimSpace(agentID)
		automationID = strings.TrimSpace(automationID)
		if token == "" && agentID == "" && automationID == "" {
			if strings.EqualFold(scope, "automation") {
				return errors.New("--automation is required outside an active Lever execution")
			}
			return errors.New("--agent or --automation is required outside an active Lever execution")
		}
		path := "/memory"
		query := url.Values{}
		if scope != "" {
			query.Set("scope", scope)
		}
		if agentID != "" {
			query.Set("agent", agentID)
		}
		if automationID != "" {
			query.Set("automation", automationID)
		}
		if encoded := query.Encode(); encoded != "" {
			path += "?" + encoded
		}
		return request(dataDir, http.MethodGet, path, token, nil, out)
	case "append":
		flags := flag.NewFlagSet("lever memory append", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var scope, agentID, automationID, text string
		flags.StringVar(&scope, "scope", "", "Memory scope: agent (default) or automation")
		flags.StringVar(&agentID, "agent", "", "Agent ID (required outside an active Lever execution for agent scope)")
		flags.StringVar(&automationID, "automation", "", "Automation ID (required outside an active Lever execution for automation scope)")
		flags.StringVar(&text, "text", "", "Markdown line or note to append, or '-' to read stdin (required)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		scope = strings.TrimSpace(scope)
		agentID = strings.TrimSpace(agentID)
		automationID = strings.TrimSpace(automationID)
		if token == "" && agentID == "" && automationID == "" {
			if strings.EqualFold(scope, "automation") {
				return errors.New("--automation is required outside an active Lever execution")
			}
			return errors.New("--agent or --automation is required outside an active Lever execution")
		}
		resolved, err := readTextOrStdin(text, in, 64<<10)
		if err != nil {
			return err
		}
		if strings.TrimSpace(resolved) == "" {
			return errors.New("--text is required")
		}
		return request(dataDir, http.MethodPost, "/memory/write", token, app.MemoryWriteInput{
			Scope:        scope,
			AgentID:      agentID,
			AutomationID: automationID,
			Action:       "append",
			Text:         resolved,
		}, out)
	case "replace":
		flags := flag.NewFlagSet("lever memory replace", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var scope, agentID, automationID, oldText, newText string
		flags.StringVar(&scope, "scope", "", "Memory scope: agent (default) or automation")
		flags.StringVar(&agentID, "agent", "", "Agent ID (required outside an active Lever execution for agent scope)")
		flags.StringVar(&automationID, "automation", "", "Automation ID (required outside an active Lever execution for automation scope)")
		flags.StringVar(&oldText, "old", "", "Exact unique substring in MEMORY.md to replace, or '-' for stdin (required)")
		flags.StringVar(&newText, "new", "", "Replacement text (empty removes --old), or '-' for stdin")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		scope = strings.TrimSpace(scope)
		agentID = strings.TrimSpace(agentID)
		automationID = strings.TrimSpace(automationID)
		if token == "" && agentID == "" && automationID == "" {
			if strings.EqualFold(scope, "automation") {
				return errors.New("--automation is required outside an active Lever execution")
			}
			return errors.New("--agent or --automation is required outside an active Lever execution")
		}
		if oldText == "-" && newText == "-" {
			return errors.New("only one of --old or --new can read from stdin")
		}
		var err error
		if oldText, err = readTextOrStdin(oldText, in, 64<<10); err != nil {
			return err
		}
		if newText, err = readTextOrStdin(newText, in, 64<<10); err != nil {
			return err
		}
		if oldText == "" {
			return errors.New("--old is required")
		}
		return request(dataDir, http.MethodPost, "/memory/write", token, app.MemoryWriteInput{
			Scope:        scope,
			AgentID:      agentID,
			AutomationID: automationID,
			Action:       "replace",
			OldText:      oldText,
			NewText:      newText,
		}, out)
	case "utterances":
		flags := flag.NewFlagSet("lever memory utterances", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var input app.MemoryReviewUtterancesInput
		flags.Int64Var(&input.CursorSeq, "cursor", 0, "Optional sequence cursor returned as nextCursorSeq")
		flags.IntVar(&input.Limit, "limit", 0, "Maximum utterances to return (default 80, max 200)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		return request(dataDir, http.MethodPost, "/memory/review/utterances", token, input, out)
	case "suggest":
		flags := flag.NewFlagSet("lever memory suggest", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var input app.MemorySuggestInput
		flags.StringVar(&input.Action, "action", "add", "Suggestion action: add or replace")
		flags.StringVar(&input.Text, "text", "", "Proposed single-sentence memory entry (empty with --action replace removes --old)")
		flags.StringVar(&input.OldText, "old", "", "Exact unique substring currently in MEMORY.md when --action is replace")
		flags.StringVar(&input.Reason, "reason", "", "Brief note explaining the friction or correction")
		flags.StringVar(&input.SessionID, "session", "", "Optional source Lever session ID")
		flags.StringVar(&input.RunID, "run", "", "Optional source Lever run ID")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		return request(dataDir, http.MethodPost, "/memory/review/suggest", token, input, out)
	default:
		return fmt.Errorf("unknown memory command %q", args[0])
	}
}

func runTask(args []string, dataDir string, out, errOut io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(out, "Usage: lever task complete [flags]")
		return nil
	}
	token := strings.TrimSpace(os.Getenv(executionTokenEnv))
	switch args[0] {
	case "complete":
		flags := flag.NewFlagSet("lever task complete", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		return request(dataDir, http.MethodPost, "/task/complete", token, nil, out)
	default:
		return fmt.Errorf("unknown task command %q", args[0])
	}
}

func runTransfer(args []string, dataDir string, out, errOut io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(out, "Usage: lever transfer list [flags]")
		fmt.Fprintln(out, "       lever transfer send --node <id|name> --src <path> [--dest <path>] [--overwrite] [flags]")
		fmt.Fprintln(out, "       lever transfer fetch --node <id|name> --src <path> [--dest <path>] [--overwrite] [flags]")
		return nil
	}
	token := strings.TrimSpace(os.Getenv(executionTokenEnv))
	switch args[0] {
	case "list":
		flags := flag.NewFlagSet("lever transfer list", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		return request(dataDir, http.MethodGet, "/transfer/nodes", token, nil, out)
	case "send", "fetch":
		action := args[0]
		flags := flag.NewFlagSet("lever transfer "+action, flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var input app.FileTransferInput
		input.Action = action
		flags.StringVar(&input.Node, "node", "", "Target paired device ID or name (required)")
		flags.StringVar(&input.SourcePath, "src", "", "Source file or directory path (required)")
		flags.StringVar(&input.DestPath, "dest", "", "Optional destination path")
		flags.BoolVar(&input.Overwrite, "overwrite", false, "Replace existing file or directory at destination")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		input.Node = strings.TrimSpace(input.Node)
		input.SourcePath = strings.TrimSpace(input.SourcePath)
		if input.Node == "" || input.SourcePath == "" {
			return errors.New("--node and --src are required")
		}
		return requestWithTimeout(dataDir, http.MethodPost, "/transfer", token, nil, input, 10*time.Minute, out)
	default:
		return fmt.Errorf("unknown transfer command %q", args[0])
	}
}
