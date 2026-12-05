package app

import (
	"context"
	"crypto/subtle"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"lever/internal/model"
	"lever/internal/provider"
)

func (a *App) activeExecutionByToken(authHeader string) *execution {
	return a.executionWithToken(authHeader, false)
}

func (a *App) executionWithToken(authHeader string, tools bool) *execution {
	if authHeader == "" {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, e := range a.active {
		token := e.token
		if !tools && e.contextToken != "" {
			token = e.contextToken
		}
		if token != "" && subtle.ConstantTimeCompare([]byte(authHeader), []byte("Bearer "+token)) == 1 && e.ctx.Err() == nil {
			return e
		}
	}
	return nil
}

// isReadOnlyRun reports whether a run must be prevented from mutating Lever
// state through MCP write tools. It checks both explicit run-level write tool
// locks (e.g. AI triage runs) and normalized runtime permission modes such as
// Codex "read_only" and Claude Code / ACP "plan".
func (a *App) isReadOnlyRun(ctx context.Context, config model.Provider, scope model.Scope, run model.Run) bool {
	if run.DisableWriteTools || run.Selection.Permission == "read_only" {
		return true
	}
	var catalog *model.Catalog
	if a != nil && a.Store != nil {
		catalog, _ = cachedCatalogForProvider(ctx, a.Store.ReadDB(), config, scope)
	}
	return provider.DelegationPermissionMode(config, catalog, run.Selection.Permission) == "read_only"
}

func (a *App) isReadOnlyExecutionLocked(ctx context.Context, owner *execution) bool {
	if owner == nil {
		return true
	}
	return a.isReadOnlyRun(ctx, owner.provider, owner.session.Scope, owner.run)
}

func (a *App) MCP(w http.ResponseWriter, r *http.Request) {
	owner := a.executionWithToken(r.Header.Get("Authorization"), true)
	if owner == nil || !provider.ConfiguredCapabilities(owner.provider).MCP {
		http.Error(w, "Invalid or expired execution capability", http.StatusUnauthorized)
		return
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "lever", Version: "0.3.0"}, nil)
	// Keep the MCP tool surface session-stable across turns so prompt caches
	// stay intact and resident runtimes never observe drifted tool lists.
	// Per-turn permission, reference, and task checks are enforced at call time.
	a.addChatContextTools(server, owner)
	a.addWorkItemTool(server, owner)
	a.addAgentCreationTool(server, owner)
	a.addFileTransferTool(server, owner)
	a.addBrowserUseTools(server, owner)
	owner.addTaskCompletionTool(server)
	if owner.canDelegate() {
		a.addDelegationTools(server, owner)
	}
	mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true}).ServeHTTP(w, r)
}
