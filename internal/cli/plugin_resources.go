package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"lever/internal/model"
)

func runPluginResources(args []string, dataDir string, in io.Reader, out, errOut io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(out, "Usage: lever resources list [flags]")
		fmt.Fprintln(out, "       lever resources query --source <pluginId/sourceId> [--q <text>] [--chat <id|name>] [--sender <id|name>] [--trigger <list>] [--chat-type <dm|group|topic>] [--state <all|awaiting_me|waiting_on|has_my_reply>] [--since <time>] [--until <time>] [--min-age <dur>] [--sort recent|oldest] [--limit <n>] [--offset <n>] [--param key=value] [--json <payload|->] [flags]")
		fmt.Fprintln(out, "       lever resources read --id <pluginId/sourceId/itemId> [--offset <bytes>] [--limit <bytes>] [flags]")
		return nil
	}
	token := strings.TrimSpace(os.Getenv(executionTokenEnv))
	switch args[0] {
	case "list":
		flags := flag.NewFlagSet("lever resources list", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		return request(dataDir, http.MethodGet, "/resources", token, nil, out)
	case "query":
		flags := flag.NewFlagSet("lever resources query", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var (
			source, queryText, chat, sender, trigger, chatType, state string
			since, until, minAge, sortOrder, rawJSON                  string
			limit, offset                                             int
			extraParams                                               stringList
		)
		flags.StringVar(&source, "source", "", "Resource source ID (<pluginId>/<sourceId>, required unless set in --json)")
		flags.StringVar(&queryText, "q", "", "Space-separated search terms")
		flags.StringVar(&queryText, "query", "", "Alias for --q")
		flags.StringVar(&chat, "chat", "", "Filter by chat ID or chat name substring")
		flags.StringVar(&sender, "sender", "", "Filter by sender ID or sender name substring")
		flags.StringVar(&trigger, "trigger", "", "Comma-separated triggers (e.g. mention,dm,my_reply)")
		flags.StringVar(&chatType, "chat-type", "", "Filter by conversation type (dm, group, topic)")
		flags.StringVar(&state, "state", "", "Reply state (all, awaiting_me, waiting_on, has_my_reply)")
		flags.StringVar(&since, "since", "", "Start time (RFC3339, YYYY-MM-DD, unix seconds, or relative like 24h, 7d)")
		flags.StringVar(&until, "until", "", "End time (RFC3339, YYYY-MM-DD, unix seconds, or relative)")
		flags.StringVar(&minAge, "min-age", "", "Minimum quiet age (e.g. 4h, 24h, 3d)")
		flags.StringVar(&sortOrder, "sort", "", "Sort order (recent or oldest)")
		flags.IntVar(&limit, "limit", 0, "Maximum results to return")
		flags.IntVar(&offset, "offset", 0, "Result offset for pagination")
		flags.Var(&extraParams, "param", "Additional source-specific parameter as key=value (repeatable)")
		flags.StringVar(&rawJSON, "json", "", "Optional JSON ResourceQueryInput payload (or '-' for stdin)")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		var payload model.ResourceQueryInput
		if strings.TrimSpace(rawJSON) != "" {
			if err := readJSONArg(rawJSON, in, 64<<10, &payload); err != nil {
				return err
			}
		}
		if payload.Params == nil {
			payload.Params = map[string]any{}
		}
		if strings.TrimSpace(source) != "" {
			payload.Source = strings.TrimSpace(source)
		}
		if strings.TrimSpace(queryText) != "" {
			payload.Query = strings.TrimSpace(queryText)
		}
		if limit > 0 {
			payload.Limit = limit
		}
		if offset > 0 {
			payload.Offset = offset
		}
		setParam := func(key, value string) {
			if v := strings.TrimSpace(value); v != "" {
				payload.Params[key] = v
			}
		}
		setParam("chat", chat)
		setParam("sender", sender)
		setParam("trigger", trigger)
		setParam("chatType", chatType)
		setParam("state", state)
		setParam("since", since)
		setParam("until", until)
		setParam("minAge", minAge)
		setParam("sort", sortOrder)
		for _, pair := range extraParams {
			key, val, ok := strings.Cut(pair, "=")
			key = strings.TrimSpace(key)
			if !ok || key == "" {
				return fmt.Errorf("invalid --param %q (expected key=value)", pair)
			}
			payload.Params[key] = strings.TrimSpace(val)
		}
		if strings.TrimSpace(payload.Source) == "" {
			return errors.New("--source is required (run `lever resources list` to see available sources)")
		}
		return request(dataDir, http.MethodPost, "/resources/query", token, payload, out)
	case "read":
		flags := flag.NewFlagSet("lever resources read", flag.ContinueOnError)
		flags.SetOutput(errOut)
		flags.StringVar(&dataDir, "data-dir", dataDir, "Lever data directory (or LEVER_DATA_DIR)")
		var (
			id, source, item string
			offset, limit    int
		)
		flags.StringVar(&id, "id", "", "Full resource reference ID (<pluginId>/<sourceId>/<itemId>)")
		flags.StringVar(&source, "source", "", "Resource source ID when passing --item")
		flags.StringVar(&item, "item", "", "Item ID within --source")
		flags.IntVar(&offset, "offset", 0, "UTF-8 byte offset from previous nextOffset")
		flags.IntVar(&limit, "limit", 0, "Maximum UTF-8 bytes to return")
		if err := parseFlags(flags, args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		id = strings.TrimSpace(id)
		if id == "" && strings.TrimSpace(source) != "" && strings.TrimSpace(item) != "" {
			id = strings.TrimRight(strings.TrimSpace(source), "/") + "/" + strings.TrimSpace(item)
		}
		if id == "" {
			return errors.New("--id (or --source and --item) is required")
		}
		payload := model.ResourceReadInput{
			ID:     id,
			Offset: offset,
			Limit:  limit,
		}
		return request(dataDir, http.MethodPost, "/resources/read", token, payload, out)
	default:
		return fmt.Errorf("unknown resources command %q", args[0])
	}
}
