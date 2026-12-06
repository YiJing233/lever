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

	"lever/internal/model"
)

func runEvidence(args []string, dataDir string, out, errOut io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(out, "Usage: lever evidence list [--session <id>] [flags]")
		fmt.Fprintln(out, "       lever evidence set --key <key> [--label <label>] [--url <url>] [--kind check|preview|link|artifact] [--status pending|running|passed|failed|info] [--summary <text>] [--source <src>] [--session <id>] [flags]")
		fmt.Fprintln(out, "       lever evidence remove --key <key> [--session <id>] [flags]")
		return nil
	}
	token := strings.TrimSpace(os.Getenv(executionTokenEnv))
	switch args[0] {
	case "list":
		flags := flag.NewFlagSet("lever evidence list", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var sessionID string
		flags.StringVar(&sessionID, "session", "", "Session ID (required outside an active Lever execution)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		sessionID = strings.TrimSpace(sessionID)
		if token == "" && sessionID == "" {
			return errors.New("--session is required outside an active Lever execution")
		}
		path := "/evidences"
		if sessionID != "" {
			query := url.Values{}
			query.Set("session", sessionID)
			path += "?" + query.Encode()
		}
		return request(dataDir, http.MethodGet, path, token, nil, out)
	case "set":
		flags := flag.NewFlagSet("lever evidence set", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var in model.SessionEvidenceInput
		flags.StringVar(&in.SessionID, "session", "", "Session ID (required outside an active Lever execution; forbidden inside one)")
		flags.StringVar(&in.Key, "key", "", "Stable upsert key (e.g. pr, ci/e2e, ppe)")
		flags.StringVar(&in.Label, "label", "", "Short single-line pill label")
		flags.StringVar(&in.Kind, "kind", "", "check, preview, link, or artifact")
		flags.StringVar(&in.Status, "status", "", "pending, running, passed, failed, or info")
		flags.StringVar(&in.Summary, "summary", "", "Optional short details or error summary")
		flags.StringVar(&in.URL, "url", "", "Optional http(s) URL or relative workspace path")
		flags.StringVar(&in.Source, "source", "", "Optional source label (defaults to agent or script)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		in.SessionID = strings.TrimSpace(in.SessionID)
		in.Key = strings.TrimSpace(in.Key)
		in.Label = strings.TrimSpace(in.Label)
		in.URL = strings.TrimSpace(in.URL)
		if in.Key == "" {
			return errors.New("--key is required")
		}
		if in.Label == "" && in.URL == "" {
			return errors.New("--label or --url is required")
		}
		if token == "" && in.SessionID == "" {
			return errors.New("--session is required outside an active Lever execution")
		}
		return request(dataDir, http.MethodPut, "/evidences", token, in, out)
	case "remove":
		flags := flag.NewFlagSet("lever evidence remove", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var sessionID, key string
		flags.StringVar(&sessionID, "session", "", "Session ID (required outside an active Lever execution; forbidden inside one)")
		flags.StringVar(&key, "key", "", "Evidence key to remove")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		sessionID = strings.TrimSpace(sessionID)
		key = strings.TrimSpace(key)
		if key == "" {
			return errors.New("--key is required")
		}
		if token == "" && sessionID == "" {
			return errors.New("--session is required outside an active Lever execution")
		}
		query := url.Values{}
		query.Set("key", key)
		if sessionID != "" {
			query.Set("session", sessionID)
		}
		return request(dataDir, http.MethodDelete, "/evidences?"+query.Encode(), token, nil, out)
	default:
		return fmt.Errorf("unknown evidence command %q", args[0])
	}
}
