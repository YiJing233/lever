package httpapi

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"lever/internal/analytics"
	"lever/internal/app"
	"lever/internal/localipc"
	"lever/internal/model"
	"lever/internal/store"
)

type cliRunView struct {
	model.Run
	PendingRequests []model.Request `json:"pendingRequests,omitempty"`
}

func (s *Server) requireLocalOperator(w http.ResponseWriter, r *http.Request, message string) bool {
	if r.Header.Get("Authorization") != "" {
		respond(w, nil, &app.Error{Status: http.StatusForbidden, Message: message})
		return false
	}
	if s.cliOperatorToken == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get(localipc.OperatorHeader)), []byte(s.cliOperatorToken)) != 1 {
		respond(w, nil, &app.Error{Status: http.StatusForbidden, Message: message})
		return false
	}
	return true
}

func decodeTopicCreatePayload(w http.ResponseWriter, r *http.Request) ([]app.TopicCreateItem, bool, error) {
	var raw json.RawMessage
	if err := readLimit(w, r, &raw, 512<<10); err != nil {
		return nil, false, err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, false, &app.Error{Status: http.StatusBadRequest, Message: "Provide at least one topic to create"}
	}
	if trimmed[0] == '[' {
		var items []app.TopicCreateItem
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&items); err != nil {
			return nil, true, &app.Error{Status: http.StatusBadRequest, Message: "Invalid JSON"}
		}
		return items, true, nil
	}
	var item app.TopicCreateItem
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&item); err != nil {
		return nil, false, &app.Error{Status: http.StatusBadRequest, Message: "Invalid JSON"}
	}
	return []app.TopicCreateItem{item}, false, nil
}

func (s *Server) handleListTopicsCLI(w http.ResponseWriter, r *http.Request, requireExec bool) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if requireExec {
		if r.Header.Get("Origin") != "" || auth == "" {
			respond(w, nil, &app.Error{Status: http.StatusUnauthorized, Message: "Invalid or expired execution capability"})
			return
		}
	} else if auth == "" && !s.requireLocalOperator(w, r, "Topic listing requires a local operator or execution capability") {
		return
	}
	limit := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			respond(w, nil, &app.Error{Status: http.StatusBadRequest, Message: "limit must be between 1 and 100"})
			return
		}
		limit = n
	}
	out, err := s.App.ListTopicsCLI(r.Context(), auth, app.ListTopicsCLIInput{
		ChatID: r.URL.Query().Get("chat"),
		Limit:  limit,
	})
	respond(w, out, err)
}

func (s *Server) handleCreateTopicsCLI(w http.ResponseWriter, r *http.Request, requireExec bool) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if requireExec {
		if r.Header.Get("Origin") != "" || auth == "" {
			respond(w, nil, &app.Error{Status: http.StatusUnauthorized, Message: "Invalid or expired execution capability"})
			return
		}
	} else if auth == "" && !s.requireLocalOperator(w, r, "Topic creation requires a local operator or execution capability") {
		return
	}
	items, batch, err := decodeTopicCreatePayload(w, r)
	if err != nil {
		respond(w, nil, err)
		return
	}
	results, err := s.App.CreateTopicsCLI(r.Context(), auth, items)
	if err != nil {
		respond(w, nil, err)
		return
	}
	if batch {
		respond(w, results, nil)
		return
	}
	respond(w, results[0], nil)
}

func (s *Server) handleListEvidencesCLI(w http.ResponseWriter, r *http.Request, requireExec bool) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if requireExec {
		if r.Header.Get("Origin") != "" || auth == "" {
			respond(w, nil, &app.Error{Status: http.StatusUnauthorized, Message: "Invalid or expired execution capability"})
			return
		}
	} else if auth == "" && !s.requireLocalOperator(w, r, "Listing evidences requires a local operator or execution capability") {
		return
	}
	out, err := s.App.ListSessionEvidencesCLI(r.Context(), auth, r.URL.Query().Get("session"))
	respond(w, out, err)
}

func (s *Server) handleUpsertEvidenceCLI(w http.ResponseWriter, r *http.Request, requireExec bool) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if requireExec {
		if r.Header.Get("Origin") != "" || auth == "" {
			respond(w, nil, &app.Error{Status: http.StatusUnauthorized, Message: "Invalid or expired execution capability"})
			return
		}
	} else if auth == "" && !s.requireLocalOperator(w, r, "Updating evidences requires a local operator or execution capability") {
		return
	}
	var input model.SessionEvidenceInput
	if err := readLimit(w, r, &input, 32<<10); err != nil {
		respond(w, nil, err)
		return
	}
	out, err := s.App.UpsertSessionEvidenceCLI(r.Context(), auth, input)
	respond(w, out, err)
}

func (s *Server) handleRemoveEvidenceCLI(w http.ResponseWriter, r *http.Request, requireExec bool) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if requireExec {
		if r.Header.Get("Origin") != "" || auth == "" {
			respond(w, nil, &app.Error{Status: http.StatusUnauthorized, Message: "Invalid or expired execution capability"})
			return
		}
	} else if auth == "" && !s.requireLocalOperator(w, r, "Removing evidences requires a local operator or execution capability") {
		return
	}
	out, err := s.App.RemoveSessionEvidenceCLI(r.Context(), auth, r.URL.Query().Get("session"), r.URL.Query().Get("key"))
	respond(w, out, err)
}

func (s *Server) mountAgentCLIRoutes(mux *http.ServeMux) {
	requireExec := func(w http.ResponseWriter, r *http.Request) (string, bool) {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if r.Header.Get("Origin") != "" || auth == "" {
			respond(w, nil, &app.Error{Status: http.StatusUnauthorized, Message: "Invalid or expired execution capability"})
			return "", false
		}
		return auth, true
	}
	mux.HandleFunc("GET /agent-cli/topics", func(w http.ResponseWriter, r *http.Request) {
		s.handleListTopicsCLI(w, r, true)
	})
	mux.HandleFunc("POST /agent-cli/topics", func(w http.ResponseWriter, r *http.Request) {
		s.handleCreateTopicsCLI(w, r, true)
	})
	mux.HandleFunc("GET /agent-cli/evidences", func(w http.ResponseWriter, r *http.Request) {
		s.handleListEvidencesCLI(w, r, true)
	})
	mux.HandleFunc("PUT /agent-cli/evidences", func(w http.ResponseWriter, r *http.Request) {
		s.handleUpsertEvidenceCLI(w, r, true)
	})
	mux.HandleFunc("DELETE /agent-cli/evidences", func(w http.ResponseWriter, r *http.Request) {
		s.handleRemoveEvidenceCLI(w, r, true)
	})
	mux.HandleFunc("POST /agent-cli/context/find", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		var input app.FindContextCLIInput
		if err := readLimit(w, r, &input, 32<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := s.App.FindChatContextCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /agent-cli/context/read", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		var input app.ReadContextCLIInput
		if err := readLimit(w, r, &input, 32<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := s.App.ReadChatContextCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /agent-cli/context/reference", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		var input app.ReadReferenceInput
		if err := readLimit(w, r, &input, 16<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := s.App.ReadReferenceCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("GET /agent-cli/memory", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		out, err := s.App.MemoryReadCLI(r.Context(), auth, r.URL.Query().Get("agent"))
		respond(w, out, err)
	})
	mux.HandleFunc("POST /agent-cli/memory/write", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		var input app.MemoryWriteInput
		if err := readLimit(w, r, &input, 64<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := s.App.MemoryWriteCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /agent-cli/memory/review/utterances", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		var input app.MemoryReviewUtterancesInput
		if err := readLimit(w, r, &input, 16<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := s.App.MemoryReviewUtterancesCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /agent-cli/memory/review/suggest", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		var input app.MemorySuggestInput
		if err := readLimit(w, r, &input, 32<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := s.App.MemorySuggestCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /agent-cli/work-items", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		var input model.WorkItemInput
		if err := readLimit(w, r, &input, 64<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := s.App.CreateWorkItemCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /agent-cli/task/complete", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		out, err := s.App.CompleteCurrentTaskCLI(r.Context(), auth)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /agent-cli/agents", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		var input app.AgentCreateInput
		if err := readLimit(w, r, &input, 64<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := s.App.CreateAgentCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("GET /agent-cli/transfer/nodes", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		out, err := s.App.FileTransferCLI(r.Context(), auth, app.FileTransferInput{Action: "list"})
		respond(w, out, err)
	})
	mux.HandleFunc("POST /agent-cli/transfer", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		var input app.FileTransferInput
		if err := readLimit(w, r, &input, 32<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := s.App.FileTransferCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("GET /agent-cli/resources", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		out, err := s.App.ResourceSourcesCLI(r.Context(), auth)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /agent-cli/resources/query", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		var input model.ResourceQueryInput
		if err := readLimit(w, r, &input, 32<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := s.App.QueryResourceSourceCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /agent-cli/resources/read", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		var input model.ResourceReadInput
		if err := readLimit(w, r, &input, 16<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := s.App.ReadResourceDocumentCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /agent-cli/run/ask", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		var input app.RunAskInput
		if err := readLimit(w, r, &input, 64<<10); err != nil {
			respond(w, nil, err)
			return
		}
		_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
		out, err := s.App.RunAskCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /agent-cli/run/notify", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		var input app.RunNotifyInput
		if r.ContentLength != 0 {
			if err := readLimit(w, r, &input, 32<<10); err != nil {
				respond(w, nil, err)
				return
			}
		}
		out, err := s.App.RunNotifyCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /agent-cli/run/silence", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		out, err := s.App.RunSilenceCLI(r.Context(), auth)
		respond(w, out, err)
	})
	mux.HandleFunc("GET /agent-cli/watches", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		out, err := s.App.ListSessionWatchesCLI(r.Context(), auth)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /agent-cli/watches", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		var input app.WatchCreateInput
		if err := readLimit(w, r, &input, 64<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := s.App.CreateSessionWatchCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("PATCH /agent-cli/watches/{id}", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		var input app.WatchUpdateInput
		if err := readLimit(w, r, &input, 64<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := s.App.UpdateSessionWatchCLI(r.Context(), auth, r.PathValue("id"), input)
		respond(w, out, err)
	})
	mux.HandleFunc("DELETE /agent-cli/watches/{id}", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireExec(w, r)
		if !ok {
			return
		}
		if err := s.App.ArchiveSessionWatchCLI(r.Context(), auth, r.PathValue("id")); err != nil {
			respond(w, nil, err)
			return
		}
		respond(w, map[string]bool{"archived": true}, nil)
	})
	mux.HandleFunc("/agent-cli/", func(w http.ResponseWriter, r *http.Request) {
		respond(w, nil, &app.Error{Status: http.StatusForbidden, Message: "This command is not available with an execution capability"})
	})
}

func isCLIWaitDone(view cliRunView) bool {
	switch view.Status {
	case "completed", "failed", "interrupted", "paused", "cancelled", "unknown":
		return true
	case "waiting_user":
		return len(view.PendingRequests) > 0
	}
	return false
}

func (s *Server) cliRunView(ctx context.Context, id string) (cliRunView, error) {
	run, err := store.Get[model.Run](ctx, s.App.Store.DB, `SELECT `+store.RunWithWaitingOn+` FROM runs r
LEFT JOIN channel_deliveries d ON d.run_id=r.id AND d.part='answer' WHERE r.id=?`, id)
	if err != nil {
		return cliRunView{}, err
	}
	if err := store.HydrateRunToolOutputs(ctx, s.App.Store.DB, &run); err != nil {
		return cliRunView{}, err
	}
	pending, err := store.List[model.Request](ctx, s.App.Store.DB, `SELECT data FROM requests WHERE run_id=? AND status='pending' ORDER BY rowid`, id)
	if err != nil {
		return cliRunView{}, err
	}
	return cliRunView{Run: run, PendingRequests: pending}, nil
}

// StartLocalCLI serves commands and desktop pairing over an OS-protected socket or pipe.
func (s *Server) StartLocalCLI(desktop http.Handler) error {
	if s.localCLI != nil {
		return nil
	}
	opToken := app.ID() + app.ID()
	if err := localipc.WriteOperatorToken(s.App.Store.Dir, opToken); err != nil {
		return err
	}
	l, err := localipc.Listen(s.App.Store.Dir)
	if err != nil {
		localipc.RemoveOperatorToken(s.App.Store.Dir)
		return err
	}
	s.cliOperatorToken = opToken
	requireLocalOperator := s.requireLocalOperator
	a := s.App
	mux := http.NewServeMux()
	if s.Remote != nil {
		handler := s.Remote.Handler()
		mux.HandleFunc("POST /remote", func(w http.ResponseWriter, r *http.Request) {
			if !requireLocalOperator(w, r, "device management requires a local operator") {
				return
			}
			handler.ServeHTTP(w, r)
		})
		mux.HandleFunc("GET /nodes", func(w http.ResponseWriter, r *http.Request) {
			if !requireLocalOperator(w, r, "node listing requires a local operator") {
				return
			}
			respond(w, s.Remote.Nodes(), nil)
		})
		mux.HandleFunc("GET /nodes/{node}/{route...}", func(w http.ResponseWriter, r *http.Request) {
			if !requireLocalOperator(w, r, "node tunneling requires a local operator") {
				return
			}
			clearSocketDeadlines(w)
			nodeID := r.PathValue("node")
			if nodeID == s.App.Store.DeviceID || nodeID == "local" {
				route := r.PathValue("route")
				if strings.HasPrefix(route, "ports/") && strings.HasSuffix(route, "/connect") {
					portStr := strings.TrimSuffix(strings.TrimPrefix(route, "ports/"), "/connect")
					r.SetPathValue("port", portStr)
					s.connectPort(w, r)
					return
				}
			}
			s.Remote.RouteNode(w, r)
		})
	}
	mux.HandleFunc("GET /ports", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "port discovery requires a local operator") {
			return
		}
		s.listPorts(w, r)
	})
	mux.HandleFunc("GET /remote/exposed-ports", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "exposed ports require a local operator") {
			return
		}
		s.exposedPorts(w, r)
	})
	mux.HandleFunc("PUT /remote/exposed-ports", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "exposed ports require a local operator") {
			return
		}
		s.saveExposedPorts(w, r)
	})
	mux.HandleFunc("POST /remote/transfer", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "cross-node file transfer requires a local operator") {
			return
		}
		if s.Remote == nil {
			respond(w, nil, &app.Error{Status: 503, Message: "Remote networking is unavailable"})
			return
		}
		var in model.FileTransferRequest
		if err := read(w, r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		res, err := s.Remote.TransferFile(r.Context(), in)
		respond(w, res, err)
	})
	mux.HandleFunc("POST /script/ask", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "script ask requires a local operator") {
			return
		}
		var in model.ScriptDecisionInput
		if err := read(w, r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		// Clear localCLI's 10s ReadTimeout so blocking `lever ask` waits for user decision.
		_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
		res, err := a.AskScript(r.Context(), in)
		respond(w, res, err)
	})
	mux.HandleFunc("POST /script/notify", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "script notify requires a local operator") {
			return
		}
		var in struct {
			Title    string `json:"title"`
			Body     string `json:"body"`
			Severity string `json:"severity"`
		}
		if err := read(w, r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		res, err := a.SendScriptNotification(r.Context(), in.Title, in.Body, in.Severity)
		respond(w, res, err)
	})
	mux.HandleFunc("POST /script/decisions", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "script decisions require a local operator") {
			return
		}
		var in model.ScriptDecisionInput
		if err := read(w, r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		res, err := a.CreateScriptDecision(r.Context(), in)
		respond(w, res, err)
	})
	mux.HandleFunc("GET /script/decisions", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "script decisions require a local operator") {
			return
		}
		res, err := a.ListScriptDecisions(r.Context(), r.URL.Query().Get("status"))
		respond(w, res, err)
	})
	mux.HandleFunc("GET /script/decisions/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "script decisions require a local operator") {
			return
		}
		res, err := a.GetScriptDecision(r.Context(), r.PathValue("id"))
		respond(w, res, err)
	})
	mux.HandleFunc("POST /script/decisions/{id}/withdraw", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "script decisions require a local operator") {
			return
		}
		res, err := a.WithdrawScriptDecision(r.Context(), r.PathValue("id"))
		respond(w, res, err)
	})
	mux.HandleFunc("/mcp", a.MCP)
	if desktop != nil {
		mux.Handle("POST /desktop/attach", desktop)
		mux.Handle("POST /desktop/restart", desktop)
	}
	mux.HandleFunc("GET /agents", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Agent management requires a local operator") {
			return
		}
		if r.URL.Query().Get("full") == "true" {
			where := " WHERE json_extract(data,'$.archived') IS NOT 1"
			if r.URL.Query().Get("archived") == "true" {
				where = ""
			}
			items, err := store.List[model.Agent](r.Context(), a.Store.DB, `SELECT data FROM agents`+where+` ORDER BY json_extract(data,'$.name') COLLATE NOCASE,id`)
			respond(w, items, err)
			return
		}
		type agent struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		items, err := store.List[agent](r.Context(), a.Store.DB, `SELECT json_object('id',id,'name',json_extract(data,'$.name'))
FROM agents WHERE json_extract(data,'$.archived') IS NOT 1 ORDER BY json_extract(data,'$.name') COLLATE NOCASE,id`)
		respond(w, items, err)
	})
	mux.HandleFunc("GET /agents/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Agent management requires a local operator") {
			return
		}
		agent, err := store.Get[model.Agent](r.Context(), a.Store.DB, "SELECT data FROM agents WHERE id=?", r.PathValue("id"))
		respond(w, agent, err)
	})
	mux.HandleFunc("POST /agents", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Agent management requires a local operator") {
			return
		}
		var v model.Agent
		if err := read(w, r, &v); err != nil {
			respond(w, nil, err)
			return
		}
		if v.ID != "" {
			respond(w, nil, &app.Error{Status: 400, Message: "Use PUT to edit an agent"})
			return
		}
		v, err := a.SaveAgent(r.Context(), v)
		respond(w, v, err)
	})
	mux.HandleFunc("PUT /agents/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Agent management requires a local operator") {
			return
		}
		var v model.Agent
		if err := read(w, r, &v); err != nil {
			respond(w, nil, err)
			return
		}
		v.ID = r.PathValue("id")
		v, err := a.SaveAgent(r.Context(), v)
		respond(w, v, err)
	})
	mux.HandleFunc("GET /providers", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Provider queries require a local operator") {
			return
		}
		items, err := a.Providers(r.Context(), r.URL.Query().Get("login") == "true")
		respond(w, items, err)
	})
	mux.HandleFunc("GET /providers/{id}/models", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Provider queries require a local operator") {
			return
		}
		catalog, err := a.Catalog(r.Context(), r.PathValue("id"), r.URL.Query().Get("cwd"), r.URL.Query().Get("refresh") == "true")
		respond(w, catalog, err)
	})
	mux.HandleFunc("POST /agents/{id}/work-items", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Work item commands require a local operator") {
			return
		}
		var input model.WorkItemInput
		if err := readLimit(w, r, &input, 256<<10); err != nil {
			respond(w, nil, err)
			return
		}
		item, err := a.CreateWorkItem(r.Context(), r.PathValue("id"), nil, input)
		respond(w, item, err)
	})
	mux.HandleFunc("GET /work-items", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Work item commands require a local operator") {
			return
		}
		items, err := a.WorkItems(r.Context())
		if err != nil {
			respond(w, nil, err)
			return
		}
		agentID := strings.TrimSpace(r.URL.Query().Get("agent"))
		doneRaw := strings.TrimSpace(r.URL.Query().Get("done"))
		var filterDone *bool
		if doneRaw != "" {
			v, err := strconv.ParseBool(doneRaw)
			if err != nil {
				respond(w, nil, &app.Error{Status: http.StatusBadRequest, Message: "done must be true or false"})
				return
			}
			filterDone = &v
		}
		if agentID != "" || filterDone != nil {
			filtered := make([]model.WorkItem, 0, len(items))
			for _, item := range items {
				if agentID != "" && item.AssigneeAgentID != agentID && item.CreatedByAgentID != agentID {
					continue
				}
				if filterDone != nil && item.Done != *filterDone {
					continue
				}
				filtered = append(filtered, item)
			}
			items = filtered
		}
		respond(w, items, nil)
	})
	mux.HandleFunc("GET /work-items/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Work item commands require a local operator") {
			return
		}
		item, err := a.WorkItem(r.Context(), r.PathValue("id"))
		respond(w, item, err)
	})
	mux.HandleFunc("PATCH /work-items/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Work item commands require a local operator") {
			return
		}
		var input model.WorkItemUpdate
		if err := read(w, r, &input); err != nil {
			respond(w, nil, err)
			return
		}
		item, err := a.UpdateWorkItem(r.Context(), r.PathValue("id"), input)
		respond(w, item, err)
	})
	mux.HandleFunc("POST /work-items/{id}/dispatch", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Work item commands require a local operator") {
			return
		}
		var input model.ExternalTaskDispatch
		if err := read(w, r, &input); err != nil {
			respond(w, nil, err)
			return
		}
		run, err := a.DispatchWorkItem(r.Context(), r.PathValue("id"), input)
		respond(w, run, err)
	})
	mux.HandleFunc("GET /notes", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Notes commands require a local operator") {
			return
		}
		notes, err := a.TaskNotes(r.Context())
		respond(w, notes, err)
	})
	mux.HandleFunc("GET /notes/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Notes commands require a local operator") {
			return
		}
		note, err := a.TaskNote(r.Context(), r.PathValue("id"))
		respond(w, note, err)
	})
	mux.HandleFunc("POST /notes", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Notes commands require a local operator") {
			return
		}
		var input model.TaskNote
		if err := read(w, r, &input); err != nil {
			respond(w, nil, err)
			return
		}
		note, err := a.CreateTaskNote(r.Context(), input)
		respond(w, note, err)
	})
	mux.HandleFunc("PATCH /notes/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Notes commands require a local operator") {
			return
		}
		var patch struct {
			Title      *string `json:"title,omitempty"`
			Project    *string `json:"project,omitempty"`
			Text       *string `json:"text,omitempty"`
			AppendText *string `json:"appendText,omitempty"`
		}
		if err := readLimit(w, r, &patch, 2<<20); err != nil {
			respond(w, nil, err)
			return
		}
		id := r.PathValue("id")
		existing, err := a.TaskNote(r.Context(), id)
		if err != nil {
			respond(w, nil, err)
			return
		}
		next := existing
		next.Base = &model.TaskNoteBase{
			Title:   existing.Title,
			Project: existing.Project,
			Content: existing.Content,
		}
		if patch.Title != nil {
			next.Title = strings.TrimSpace(*patch.Title)
		}
		if patch.Project != nil {
			next.Project = strings.TrimSpace(*patch.Project)
		}
		if patch.Text != nil {
			rawDoc, mErr := noteDocFromText(*patch.Text)
			if mErr != nil {
				respond(w, nil, mErr)
				return
			}
			next.Content = rawDoc
		} else if patch.AppendText != nil {
			rawDoc, mErr := appendTextToNoteDoc(existing.Content, *patch.AppendText)
			if mErr != nil {
				respond(w, nil, mErr)
				return
			}
			next.Content = rawDoc
		}
		saved, err := a.SaveTaskNote(r.Context(), id, next)
		respond(w, saved, err)
	})
	mux.HandleFunc("GET /automations", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Automation commands are not available inside an active Lever execution") {
			return
		}
		if r.URL.Query().Get("full") == "true" {
			plans, err := a.Automations(r.Context())
			for i := range plans {
				s.setAutomationEventURL(&plans[i])
			}
			respond(w, plans, err)
			return
		}
		type automation struct {
			ID            string `json:"id"`
			Name          string `json:"name"`
			Trigger       string `json:"trigger"`
			Enabled       bool   `json:"enabled"`
			AcceptsEvents bool   `json:"acceptsEvents"`
		}
		items, err := store.List[automation](r.Context(), a.Store.DB, `SELECT json_object(
'id',id,
'name',COALESCE(json_extract(data,'$.name'),''),
'trigger',COALESCE(json_extract(data,'$.trigger.kind'),''),
'enabled',json(CASE state WHEN 'active' THEN 'true' ELSE 'false' END),
'acceptsEvents',json(CASE WHEN event_token<>'' THEN 'true' ELSE 'false' END)
) FROM automations WHERE state<>'archived' ORDER BY rowid DESC`)
		respond(w, items, err)
	})
	mux.HandleFunc("GET /automations/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Automation commands are not available inside an active Lever execution") {
			return
		}
		plan, err := a.Automation(r.Context(), r.PathValue("id"))
		if err == nil {
			s.setAutomationEventURL(&plan)
		}
		respond(w, plan, err)
	})
	saveAutomation := func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Automation commands are not available inside an active Lever execution") {
			return
		}
		var input model.AutomationInput
		if err := read(w, r, &input); err != nil {
			respond(w, nil, err)
			return
		}
		plan, err := a.SaveAutomation(r.Context(), r.PathValue("id"), input)
		if err == nil {
			s.setAutomationEventURL(&plan)
		}
		respond(w, plan, err)
	}
	mux.HandleFunc("POST /automations", saveAutomation)
	mux.HandleFunc("PUT /automations/{id}", saveAutomation)
	mux.HandleFunc("PATCH /automations/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Automation commands are not available inside an active Lever execution") {
			return
		}
		var input struct {
			Enabled *bool `json:"enabled"`
		}
		if err := read(w, r, &input); err != nil {
			respond(w, nil, err)
			return
		}
		if input.Enabled == nil {
			respond(w, nil, &app.Error{Status: 400, Message: "Choose whether the automation is enabled"})
			return
		}
		err := a.SetAutomationEnabled(r.Context(), r.PathValue("id"), *input.Enabled)
		respond(w, map[string]bool{"enabled": *input.Enabled}, err)
	})
	mux.HandleFunc("DELETE /automations/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Automation commands are not available inside an active Lever execution") {
			return
		}
		err := a.ArchiveAutomation(r.Context(), r.PathValue("id"))
		respond(w, map[string]bool{"archived": true}, err)
	})
	mux.HandleFunc("POST /automations/{id}/run", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Automation commands are not available inside an active Lever execution") {
			return
		}
		var input struct {
			CommandID string `json:"commandId"`
			TargetID  string `json:"targetId"`
		}
		if err := read(w, r, &input); err != nil {
			respond(w, nil, err)
			return
		}
		err := a.RunAutomationNow(r.Context(), r.PathValue("id"), input.CommandID, input.TargetID)
		respond(w, map[string]bool{"started": true}, err)
	})
	mux.HandleFunc("GET /automations/{id}/history", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Automation commands are not available inside an active Lever execution") {
			return
		}
		history, err := a.AutomationRuns(r.Context(), r.PathValue("id"))
		respond(w, history, err)
	})
	mux.HandleFunc("GET /automation-runs", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Automation commands are not available inside an active Lever execution") {
			return
		}
		limit := 50
		if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 || n > 300 {
				respond(w, nil, &app.Error{Status: http.StatusBadRequest, Message: "limit must be between 1 and 300"})
				return
			}
			limit = n
		}
		runs, err := a.AllAutomationRuns(r.Context(), limit)
		respond(w, runs, err)
	})
	mux.HandleFunc("POST /automations/{id}/events", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Automation commands are not available inside an active Lever execution") {
			return
		}
		var payload json.RawMessage
		if err := readLimit(w, r, &payload, app.MaxAutomationEventBytes); err != nil {
			respond(w, nil, err)
			return
		}
		err := a.AppendLocalAutomationEvent(r.Context(), r.PathValue("id"), r.Header.Get("Idempotency-Key"), payload)
		respond(w, map[string]bool{"accepted": true}, err)
	})
	mux.HandleFunc("GET /chats", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Chat listing is not available with an execution capability; use lever context find") {
			return
		}
		type chat struct {
			ID        string `json:"id"`
			AgentID   string `json:"agentId"`
			AgentName string `json:"agentName,omitempty"`
			Title     string `json:"title"`
			Source    string `json:"source"`
			UpdatedAt string `json:"updatedAt"`
		}
		agentID := strings.TrimSpace(r.URL.Query().Get("agent"))
		limit := 20
		if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 || n > 100 {
				respond(w, nil, &app.Error{Status: http.StatusBadRequest, Message: "limit must be between 1 and 100"})
				return
			}
			limit = n
		}
		items, err := store.List[chat](r.Context(), a.Store.DB, `SELECT json_object(
'id',c.id,
'agentId',c.agent_id,
'agentName',COALESCE(json_extract(a.data,'$.name'),''),
'title',COALESCE(json_extract(c.data,'$.title'),''),
'source',COALESCE(json_extract(c.data,'$.source'),''),
'updatedAt',COALESCE(json_extract(c.data,'$.updatedAt'),'')
) FROM chats c LEFT JOIN agents a ON a.id=c.agent_id
WHERE (?='' OR c.agent_id=?)
ORDER BY json_extract(c.data,'$.updatedAt') DESC, c.rowid DESC LIMIT ?`, agentID, agentID, limit)
		respond(w, items, err)
	})
	mux.HandleFunc("POST /chats", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Chat management requires a local operator") {
			return
		}
		var in struct {
			AgentID string `json:"agentId"`
			Title   string `json:"title"`
		}
		if err := read(w, r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		v, err := a.CreateChat(r.Context(), in.AgentID, in.Title)
		respond(w, v, err)
	})
	mux.HandleFunc("POST /messages", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Sending messages via CLI requires a local operator") {
			return
		}
		var in model.SendInput
		if err := read(w, r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		v, err := a.Send(app.WithAnalyticsSurface(r.Context(), analytics.SurfaceCLI), in)
		respond(w, v, err)
	})
	mux.HandleFunc("GET /runs/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Run commands require a local operator") {
			return
		}
		view, err := s.cliRunView(r.Context(), r.PathValue("id"))
		respond(w, view, err)
	})
	mux.HandleFunc("GET /runs/{id}/wait", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Run commands require a local operator") {
			return
		}
		_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
		runID := r.PathValue("id")
		var timeoutCh <-chan time.Time
		if raw := strings.TrimSpace(r.URL.Query().Get("timeout")); raw != "" {
			dur, err := time.ParseDuration(raw)
			if err != nil || dur < 0 {
				respond(w, nil, &app.Error{Status: http.StatusBadRequest, Message: "Invalid timeout duration"})
				return
			}
			if dur > 0 {
				timer := time.NewTimer(dur)
				defer timer.Stop()
				timeoutCh = timer.C
			}
		}
		ch, unsubscribe := a.Store.Subscribe()
		defer unsubscribe()
		for {
			view, err := s.cliRunView(r.Context(), runID)
			if err != nil {
				respond(w, nil, err)
				return
			}
			if isCLIWaitDone(view) {
				respond(w, view, nil)
				return
			}
			select {
			case <-ch:
			case <-timeoutCh:
				respond(w, nil, &app.Error{Status: http.StatusRequestTimeout, Message: "Timed out waiting for run " + runID})
				return
			case <-r.Context().Done():
				return
			}
		}
	})
	mux.HandleFunc("POST /runs/{id}/stop", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Run commands require a local operator") {
			return
		}
		respond(w, map[string]bool{"accepted": true}, a.Stop(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("POST /runs/{id}/pause", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Run commands require a local operator") {
			return
		}
		respond(w, map[string]bool{"accepted": true}, a.Pause(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("POST /runs/{id}/resume", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Run commands require a local operator") {
			return
		}
		var in struct {
			NativeTurnID string `json:"nativeTurnId"`
		}
		if err := read(w, r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		respond(w, map[string]bool{"accepted": true}, a.Resume(r.Context(), r.PathValue("id"), in.NativeTurnID))
	})
	mux.HandleFunc("POST /requests/{id}/answer", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Request approval commands require a local operator") {
			return
		}
		var v model.Answer
		if err := read(w, r, &v); err != nil {
			respond(w, nil, err)
			return
		}
		respond(w, map[string]bool{"accepted": true}, a.Answer(r.Context(), r.PathValue("id"), v))
	})
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		if !requireLocalOperator(w, r, "Event streaming requires a local operator") {
			return
		}
		_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
		flusher, ok := w.(http.Flusher)
		if !ok {
			respond(w, nil, &app.Error{Status: http.StatusInternalServerError, Message: "Streaming unavailable"})
			return
		}
		q := r.URL.Query()
		var cursor int64
		if raw := strings.TrimSpace(q.Get("after")); raw != "" {
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || v < 0 {
				respond(w, nil, &app.Error{Status: http.StatusBadRequest, Message: "after must be a non-negative integer"})
				return
			}
			cursor = v
		} else {
			if err := a.Store.DB.QueryRowContext(r.Context(), "SELECT COALESCE(MAX(sequence),0) FROM events").Scan(&cursor); err != nil {
				respond(w, nil, err)
				return
			}
		}
		var limit int
		if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
			v, err := strconv.Atoi(raw)
			if err != nil || v < 1 {
				respond(w, nil, &app.Error{Status: http.StatusBadRequest, Message: "limit must be a positive integer"})
				return
			}
			limit = v
		}
		var timeoutCh <-chan time.Time
		if raw := strings.TrimSpace(q.Get("timeout")); raw != "" {
			dur, err := time.ParseDuration(raw)
			if err != nil || dur < 0 {
				respond(w, nil, &app.Error{Status: http.StatusBadRequest, Message: "Invalid timeout duration"})
				return
			}
			if dur > 0 {
				timer := time.NewTimer(dur)
				defer timer.Stop()
				timeoutCh = timer.C
			}
		}
		var types []string
		if raw := strings.TrimSpace(q.Get("type")); raw != "" {
			for _, part := range strings.Split(raw, ",") {
				if part = strings.TrimSpace(part); part != "" {
					types = append(types, part)
				}
			}
		}
		chatFilter := strings.TrimSpace(q.Get("chat"))
		ch, unsubscribe := a.Store.Subscribe()
		defer unsubscribe()
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		flusher.Flush()
		sent := 0
		for {
			page, err := a.Store.ReplayPage(r.Context(), cursor)
			if err != nil {
				return
			}
			cursor = page.Cursor
			events := slices.DeleteFunc(page.Events, func(event model.Event) bool {
				return (len(types) > 0 && !slices.Contains(types, event.Type)) || (chatFilter != "" && event.ChatID != chatFilter)
			})
			if page.Reset {
				events = []model.Event{{Type: "reset", Sequence: cursor}}
			} else {
				var err error
				events, err = a.Store.HydrateEvents(r.Context(), events, false)
				if err != nil {
					return
				}
			}
			for _, event := range events {
				if _, err := fmt.Fprintln(w, store.JSON(event)); err != nil {
					return
				}
				flusher.Flush()
				sent++
				if limit > 0 && sent >= limit {
					return
				}
			}
			if page.Full {
				continue
			}
			select {
			case <-ch:
			case <-timeoutCh:
				return
			case <-r.Context().Done():
				return
			}
		}
	})
	mux.HandleFunc("GET /topics", func(w http.ResponseWriter, r *http.Request) {
		s.handleListTopicsCLI(w, r, false)
	})
	mux.HandleFunc("POST /topics", func(w http.ResponseWriter, r *http.Request) {
		s.handleCreateTopicsCLI(w, r, false)
	})
	mux.HandleFunc("GET /evidences", func(w http.ResponseWriter, r *http.Request) {
		s.handleListEvidencesCLI(w, r, false)
	})
	mux.HandleFunc("PUT /evidences", func(w http.ResponseWriter, r *http.Request) {
		s.handleUpsertEvidenceCLI(w, r, false)
	})
	mux.HandleFunc("DELETE /evidences", func(w http.ResponseWriter, r *http.Request) {
		s.handleRemoveEvidenceCLI(w, r, false)
	})
	mux.HandleFunc("POST /context/find", func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if auth == "" && !requireLocalOperator(w, r, "Context lookup requires a local operator or execution capability") {
			return
		}
		var input app.FindContextCLIInput
		if err := readLimit(w, r, &input, 32<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := a.FindChatContextCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("GET /resources", func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if auth == "" && !requireLocalOperator(w, r, "Resource lookup requires a local operator or execution capability") {
			return
		}
		out, err := a.ResourceSourcesCLI(r.Context(), auth)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /resources/query", func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if auth == "" && !requireLocalOperator(w, r, "Resource lookup requires a local operator or execution capability") {
			return
		}
		var input model.ResourceQueryInput
		if err := readLimit(w, r, &input, 32<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := a.QueryResourceSourceCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /resources/read", func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if auth == "" && !requireLocalOperator(w, r, "Resource reading requires a local operator or execution capability") {
			return
		}
		var input model.ResourceReadInput
		if err := readLimit(w, r, &input, 16<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := a.ReadResourceDocumentCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /context/read", func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if auth == "" && !requireLocalOperator(w, r, "Context reading requires a local operator or execution capability") {
			return
		}
		var input app.ReadContextCLIInput
		if err := readLimit(w, r, &input, 32<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := a.ReadChatContextCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /context/reference", func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if auth == "" {
			respond(w, nil, &app.Error{Status: http.StatusUnauthorized, Message: "Reading references requires an active execution capability"})
			return
		}
		var input app.ReadReferenceInput
		if err := readLimit(w, r, &input, 16<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := a.ReadReferenceCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("GET /memory", func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if auth == "" && !requireLocalOperator(w, r, "Memory reading requires a local operator or execution capability") {
			return
		}
		out, err := a.MemoryReadCLI(r.Context(), auth, r.URL.Query().Get("agent"))
		respond(w, out, err)
	})
	mux.HandleFunc("POST /memory/write", func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if auth == "" && !requireLocalOperator(w, r, "Memory writing requires a local operator or execution capability") {
			return
		}
		var input app.MemoryWriteInput
		if err := readLimit(w, r, &input, 64<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := a.MemoryWriteCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /memory/review/utterances", func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if auth == "" {
			respond(w, nil, &app.Error{Status: http.StatusUnauthorized, Message: "Memory review requires an active execution capability"})
			return
		}
		var input app.MemoryReviewUtterancesInput
		if err := readLimit(w, r, &input, 16<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := a.MemoryReviewUtterancesCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /memory/review/suggest", func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if auth == "" {
			respond(w, nil, &app.Error{Status: http.StatusUnauthorized, Message: "Memory suggestions require an active execution capability"})
			return
		}
		var input app.MemorySuggestInput
		if err := readLimit(w, r, &input, 32<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := a.MemorySuggestCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /work-items", func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if auth == "" {
			respond(w, nil, &app.Error{Status: http.StatusUnauthorized, Message: "Scoped work item creation requires an active execution capability"})
			return
		}
		var input model.WorkItemInput
		if err := readLimit(w, r, &input, 64<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := a.CreateWorkItemCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /task/complete", func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if auth == "" {
			respond(w, nil, &app.Error{Status: http.StatusUnauthorized, Message: "Completing a task requires an active execution capability"})
			return
		}
		out, err := a.CompleteCurrentTaskCLI(r.Context(), auth)
		respond(w, out, err)
	})
	mux.HandleFunc("GET /transfer/nodes", func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if auth == "" {
			respond(w, nil, &app.Error{Status: http.StatusUnauthorized, Message: "Listing transfer nodes requires an active execution capability"})
			return
		}
		out, err := a.FileTransferCLI(r.Context(), auth, app.FileTransferInput{Action: "list"})
		respond(w, out, err)
	})
	mux.HandleFunc("POST /transfer", func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if auth == "" {
			respond(w, nil, &app.Error{Status: http.StatusUnauthorized, Message: "File transfer requires an active execution capability"})
			return
		}
		var input app.FileTransferInput
		if err := readLimit(w, r, &input, 32<<10); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := a.FileTransferCLI(r.Context(), auth, input)
		respond(w, out, err)
	})
	local := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, MaxHeaderBytes: 32 << 10}
	s.localCLI = local
	go func() {
		if err := local.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("serve local CLI", "error", err)
		}
	}()
	return nil
}

func (s *Server) CloseLocalCLI(ctx context.Context) error {
	if s.localCLI == nil {
		return nil
	}
	defer func() {
		localipc.RemoveOperatorToken(s.App.Store.Dir)
		s.cliOperatorToken = ""
	}()
	if err := s.localCLI.Shutdown(ctx); err != nil {
		_ = s.localCLI.Close()
		return err
	}
	return nil
}
