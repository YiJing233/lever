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

func runWatch(args []string, dataDir string, in io.Reader, out, errOut io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(out, "Usage: lever watch list [flags]")
		fmt.Fprintln(out, "       lever watch create --prompt <text|-> [--name <name>] [--interval <minutes>] [--ttl <dur>] [--check <cmd> | --browser-watch [--browser-url <url>] [--browser-tab <id>] [--browser-selector <css>] [--browser-ignore <regex>] [--browser-reload] [--browser-wait-ms <ms>]] [--check-timeout <sec>] [--notify actionable|always|silent] [--after-finish=true|false]")
		fmt.Fprintln(out, "       lever watch update --id <id> [--name <name>] [--prompt <text|->] [--interval <minutes>] [--ttl <dur>] [--check <cmd> | --browser-watch[=true|false] [--browser-url <url>] [--browser-tab <id>] [--browser-selector <css>] [--browser-ignore <regex>] [--browser-reload[=true|false]] [--browser-wait-ms <ms>] | --clear-check] [--check-timeout <sec>] [--notify actionable|always|silent] [--after-finish=true|false]")
		fmt.Fprintln(out, "       lever watch pause|resume|stop --id <id> [flags]")
		return nil
	}
	token := strings.TrimSpace(os.Getenv(executionTokenEnv))
	switch args[0] {
	case "list":
		flags := flag.NewFlagSet("lever watch list", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		return request(dataDir, http.MethodGet, "/watches", token, nil, out)

	case "create":
		flags := flag.NewFlagSet("lever watch create", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var name, prompt, checkCmd, notifyPolicy string
		var browserURL, browserTab, browserSelector, browserIgnore string
		var browserWatch, browserReload bool
		var interval, checkTimeout, browserWaitMs int
		var ttl time.Duration
		var expiresAt int64
		var afterFinish optionalBool
		flags.StringVar(&name, "name", "", "Watch display name (defaults to current session title)")
		flags.StringVar(&prompt, "prompt", "", "Instructions executed when a watch cycle wakes this session (or '-' / stdin)")
		flags.IntVar(&interval, "interval", 3, "Interval between checks in minutes (default 3)")
		flags.DurationVar(&ttl, "ttl", 0, "Auto-expiration duration from now (e.g. 4h, 30m; default 4h, max 168h)")
		flags.Int64Var(&expiresAt, "expires-at", 0, "Optional Unix timestamp (seconds) to auto-pause")
		flags.StringVar(&checkCmd, "check", "", "Optional zero-token pre-run shell command (exit 0=wake, 2=skip, other=fail; requires user approval)")
		flags.BoolVar(&browserWatch, "browser-watch", false, "Enable built-in zero-token browser DOM text change gate (no approval card required)")
		flags.StringVar(&browserURL, "browser-url", "", "Optional URL for --browser-watch (opened if session tab is missing or about:blank)")
		flags.StringVar(&browserTab, "browser-tab", "", "Optional explicit shared browser tab ID for --browser-watch")
		flags.StringVar(&browserSelector, "browser-selector", "", "Optional CSS selector scoping --browser-watch text hashing (defaults to body)")
		flags.StringVar(&browserIgnore, "browser-ignore", "", "Optional Go RE2 regex stripped before hashing (e.g. elapsed timers/clocks)")
		flags.BoolVar(&browserReload, "browser-reload", false, "Reload the watched tab before reading (skipped when a human controls the tab)")
		flags.IntVar(&browserWaitMs, "browser-wait-ms", 0, "Optional settle delay in ms after reload/navigation (0..15000)")
		flags.IntVar(&checkTimeout, "check-timeout", 0, "Pre-run check timeout in seconds (default 30, max 300)")
		flags.StringVar(&notifyPolicy, "notify", "actionable", "Notification policy: actionable (default), always, or silent")
		flags.Var(&afterFinish, "after-finish", "Measure interval from previous completion (default true)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		promptText, err := readTextArg(prompt, in, 32<<10)
		if err != nil {
			return err
		}
		if strings.TrimSpace(promptText) == "" {
			return errors.New("--prompt is required")
		}
		payload := app.WatchCreateInput{
			Name:                 strings.TrimSpace(name),
			Prompt:               strings.TrimSpace(promptText),
			IntervalMinutes:      interval,
			ExpiresAt:            expiresAt,
			PreRunCommand:        strings.TrimSpace(checkCmd),
			PreRunTimeoutSeconds: checkTimeout,
			BrowserWatch:         browserWatch,
			BrowserURL:           strings.TrimSpace(browserURL),
			BrowserTabID:         strings.TrimSpace(browserTab),
			BrowserSelector:      strings.TrimSpace(browserSelector),
			BrowserIgnorePattern: strings.TrimSpace(browserIgnore),
			BrowserReload:        browserReload,
			BrowserWaitMs:        browserWaitMs,
			NotifyPolicy:         strings.TrimSpace(notifyPolicy),
		}
		hasBrowser := payload.BrowserWatch || payload.BrowserURL != "" || payload.BrowserTabID != "" ||
			payload.BrowserSelector != "" || payload.BrowserIgnorePattern != "" || payload.BrowserReload || payload.BrowserWaitMs != 0
		if payload.PreRunCommand != "" && hasBrowser {
			return errors.New("pass either --check or --browser-watch options, not both")
		}
		if ttl > 0 {
			mins := int((ttl + time.Minute - 1) / time.Minute)
			payload.TTLMinutes = mins
		} else if ttl < 0 {
			return errors.New("--ttl must be positive")
		}
		if afterFinish.set {
			v := afterFinish.value
			payload.AfterFinish = &v
		}
		timeout := 15 * time.Second
		if payload.PreRunCommand != "" {
			// Creating a pre-run hook may pause on an interactive user approval card.
			timeout = 0
		}
		return requestWithTimeout(dataDir, http.MethodPost, "/watches", token, nil, payload, timeout, out)

	case "update":
		flags := flag.NewFlagSet("lever watch update", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var id, name, prompt, checkCmd, notifyPolicy string
		var browserURL, browserTab, browserSelector, browserIgnore string
		var browserWatch, browserReload optionalBool
		var interval, checkTimeout, browserWaitMs int
		var ttl time.Duration
		var expiresAt int64
		var clearCheck bool
		var afterFinish optionalBool
		flags.StringVar(&id, "id", "", "Watch ID (required)")
		flags.StringVar(&name, "name", "", "Updated display name")
		flags.StringVar(&prompt, "prompt", "", "Updated prompt (or '-' / stdin)")
		flags.IntVar(&interval, "interval", 0, "Updated interval in minutes")
		flags.DurationVar(&ttl, "ttl", 0, "Updated auto-expiration duration from now")
		flags.Int64Var(&expiresAt, "expires-at", 0, "Updated Unix timestamp (seconds) to auto-pause")
		flags.StringVar(&checkCmd, "check", "", "Updated pre-run shell command (requires user approval if changed)")
		flags.Var(&browserWatch, "browser-watch", "Enable or disable built-in browser DOM text change gate (true/false)")
		flags.StringVar(&browserURL, "browser-url", "", "Updated URL for --browser-watch (pass empty string to clear)")
		flags.StringVar(&browserTab, "browser-tab", "", "Updated explicit tab ID for --browser-watch (pass empty string to clear)")
		flags.StringVar(&browserSelector, "browser-selector", "", "Updated CSS selector for --browser-watch (pass empty string to clear)")
		flags.StringVar(&browserIgnore, "browser-ignore", "", "Updated RE2 ignore regex for --browser-watch (pass empty string to clear)")
		flags.Var(&browserReload, "browser-reload", "Reload watched tab before reading (true/false)")
		flags.IntVar(&browserWaitMs, "browser-wait-ms", 0, "Updated settle delay in ms after reload/navigation (0..15000)")
		flags.BoolVar(&clearCheck, "clear-check", false, "Remove the pre-run check (shell command or browser watch)")
		flags.IntVar(&checkTimeout, "check-timeout", 0, "Updated pre-run check timeout in seconds")
		flags.StringVar(&notifyPolicy, "notify", "", "Updated notification policy: actionable, always, or silent")
		flags.Var(&afterFinish, "after-finish", "Measure interval from previous completion (true/false)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if id = strings.TrimSpace(id); id == "" {
			return errors.New("--id is required")
		}
		seen := map[string]bool{}
		flags.Visit(func(f *flag.Flag) { seen[f.Name] = true })
		hasBrowserField := seen["browser-url"] || seen["browser-tab"] || seen["browser-selector"] ||
			seen["browser-ignore"] || browserReload.set || seen["browser-wait-ms"]
		wantBrowser := hasBrowserField || (browserWatch.set && browserWatch.value)
		if clearCheck && (strings.TrimSpace(checkCmd) != "" || wantBrowser) {
			return errors.New("pass either --clear-check or a pre-run check option, not both")
		}
		if strings.TrimSpace(checkCmd) != "" && wantBrowser {
			return errors.New("pass either --check or --browser-watch options, not both")
		}
		payload := app.WatchUpdateInput{}
		if strings.TrimSpace(name) != "" {
			v := strings.TrimSpace(name)
			payload.Name = &v
		}
		if prompt != "" {
			text, err := readTextArg(prompt, in, 32<<10)
			if err != nil {
				return err
			}
			v := strings.TrimSpace(text)
			payload.Prompt = &v
		}
		if interval > 0 {
			payload.IntervalMinutes = &interval
		}
		if ttl > 0 {
			mins := int((ttl + time.Minute - 1) / time.Minute)
			payload.TTLMinutes = &mins
		} else if ttl < 0 {
			return errors.New("--ttl must be positive")
		}
		if expiresAt > 0 {
			payload.ExpiresAt = &expiresAt
		}
		if afterFinish.set {
			v := afterFinish.value
			payload.AfterFinish = &v
		}
		if clearCheck {
			payload.ClearPreRun = true
		} else if strings.TrimSpace(checkCmd) != "" {
			v := strings.TrimSpace(checkCmd)
			payload.PreRunCommand = &v
		} else {
			if browserWatch.set {
				v := browserWatch.value
				payload.BrowserWatch = &v
			}
			if seen["browser-url"] {
				v := strings.TrimSpace(browserURL)
				payload.BrowserURL = &v
			}
			if seen["browser-tab"] {
				v := strings.TrimSpace(browserTab)
				payload.BrowserTabID = &v
			}
			if seen["browser-selector"] {
				v := strings.TrimSpace(browserSelector)
				payload.BrowserSelector = &v
			}
			if seen["browser-ignore"] {
				v := strings.TrimSpace(browserIgnore)
				payload.BrowserIgnorePattern = &v
			}
			if browserReload.set {
				v := browserReload.value
				payload.BrowserReload = &v
			}
			if seen["browser-wait-ms"] {
				payload.BrowserWaitMs = &browserWaitMs
			}
		}
		if checkTimeout > 0 {
			payload.PreRunTimeoutSeconds = &checkTimeout
		}
		if strings.TrimSpace(notifyPolicy) != "" {
			v := strings.TrimSpace(notifyPolicy)
			payload.NotifyPolicy = &v
		}
		timeout := 15 * time.Second
		if payload.PreRunCommand != nil && *payload.PreRunCommand != "" {
			timeout = 0
		}
		return requestWithTimeout(dataDir, http.MethodPatch, "/watches/"+url.PathEscape(id), token, nil, payload, timeout, out)

	case "pause", "resume":
		enabled := args[0] == "resume"
		flags := flag.NewFlagSet("lever watch "+args[0], flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var id string
		flags.StringVar(&id, "id", "", "Watch ID (required)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if id = strings.TrimSpace(id); id == "" {
			return errors.New("--id is required")
		}
		return request(dataDir, http.MethodPatch, "/watches/"+url.PathEscape(id), token, app.WatchUpdateInput{Enabled: &enabled}, out)

	case "stop":
		flags := flag.NewFlagSet("lever watch stop", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var id string
		flags.StringVar(&id, "id", "", "Watch ID (required)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if id = strings.TrimSpace(id); id == "" {
			return errors.New("--id is required")
		}
		return request(dataDir, http.MethodDelete, "/watches/"+url.PathEscape(id), token, nil, out)

	default:
		return fmt.Errorf("unknown watch command %q", args[0])
	}
}
