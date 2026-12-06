package remote

import (
	"encoding/json"
	"net/http"
	"testing"

	"lever/internal/model"
	p "lever/internal/remoteproto"
)

func TestPeerAgentMemoryRequiresAdminAndStripsHostPath(t *testing.T) {
	wsHost, wsActor, _ := setupPeerTestHost(t, p.AccessWorkspace)
	callPeer(t, wsHost, wsActor, http.MethodGet, "/peer/v1/agents/agent-a/memory", nil, http.StatusForbidden)
	callPeer(t, wsHost, wsActor, http.MethodPut, "/peer/v1/agents/agent-a/memory", map[string]any{"content": "- denied"}, http.StatusForbidden)
	callPeer(t, wsHost, wsActor, http.MethodPost, "/peer/v1/agents/agent-a/memory/suggestions/s1", map[string]any{"action": "dismiss"}, http.StatusForbidden)
	callPeer(t, wsHost, wsActor, http.MethodPost, "/peer/v1/agents/agent-a/memory/ignored/remove", map[string]any{"text": "x"}, http.StatusForbidden)
	callPeer(t, wsHost, wsActor, http.MethodPost, "/peer/v1/agents/agent-a/memory/auto-update", map[string]any{"action": "dismiss"}, http.StatusForbidden)
	callPeer(t, wsHost, wsActor, http.MethodPost, "/peer/v1/messages", map[string]any{
		"commandId": "11111111-1111-1111-1111-111111111111",
		"agentId":   "agent-a",
		"operation": "main",
		"text":      "/remember should be denied for workspace peer",
	}, http.StatusForbidden)

	h, actor, _ := setupPeerTestHost(t, p.AccessAdmin)
	raw := callPeer(t, h, actor, http.MethodGet, "/peer/v1/agents/agent-a/memory", nil, http.StatusOK)
	var empty model.AgentMemory
	if err := json.Unmarshal(raw, &empty); err != nil {
		t.Fatal(err)
	}
	if empty.Content != "" || empty.Bytes != 0 || empty.MaxBytes != model.MaxAgentMemoryBytes || empty.Path != "" {
		t.Fatalf("unexpected initial peer memory: %+v", empty)
	}

	raw = callPeer(t, h, actor, http.MethodPut, "/peer/v1/agents/agent-a/memory", map[string]any{
		"content": "- concise Chinese replies\n",
	}, http.StatusOK)
	var saved model.AgentMemory
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Content != "- concise Chinese replies\n" || saved.Path != "" || saved.Bytes == 0 {
		t.Fatalf("unexpected saved peer memory: %+v", saved)
	}

	// Non-admin sanitizePeerAgent clears memory configuration flags.
	off := false
	ag := model.Agent{
		Profile: model.Profile{
			Instructions:          "secret",
			MemoryEnabled:         &off,
			MemoryIsolateExternal: &off,
			DisableNativeMemory:   true,
		},
	}
	sanitizePeerAgent(&ag, p.AccessWorkspace)
	if ag.Profile.MemoryEnabled != nil || ag.Profile.MemoryIsolateExternal != nil || ag.Profile.DisableNativeMemory {
		t.Fatalf("expected non-admin agent memory settings sanitized, got %+v", ag.Profile)
	}
}
