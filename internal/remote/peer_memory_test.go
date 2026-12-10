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

func TestPeerAutomationMemoryAccessAndPathStripping(t *testing.T) {
	wsHost, wsActor, _ := setupPeerTestHost(t, p.AccessWorkspace)
	wsHost.works = http.NewServeMux()
	wsPlan, err := wsHost.App.SaveAutomation(t.Context(), "", model.AutomationInput{
		Name:        "Peer Memory Loop",
		Prompt:      "Report one idea",
		Trigger:     model.AutomationTrigger{Kind: "schedule", Schedule: &model.AutomationSchedule{Time: "09:00", Timezone: "UTC"}},
		Destination: model.AutomationDestination{Mode: "topic", AgentID: "agent-a"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wsHost.App.SaveAutomationMemory(t.Context(), wsPlan.ID, "- Initial peer note\n"); err != nil {
		t.Fatal(err)
	}
	// Workspace peer may read automation memory (with host Path stripped), but cannot overwrite it.
	raw := callPeer(t, wsHost, wsActor, http.MethodGet, "/peer/v1/tasks/automations/"+wsPlan.ID+"/memory", nil, http.StatusOK)
	var wsMem model.AutomationMemory
	if err := json.Unmarshal(raw, &wsMem); err != nil {
		t.Fatal(err)
	}
	if wsMem.Content != "- Initial peer note\n" || wsMem.Path != "" || wsMem.MaxBytes != model.MaxAutomationMemoryBytes {
		t.Fatalf("unexpected workspace peer automation memory: %+v", wsMem)
	}
	callPeer(t, wsHost, wsActor, http.MethodPut, "/peer/v1/tasks/automations/"+wsPlan.ID+"/memory", map[string]any{
		"content": "- denied",
	}, http.StatusForbidden)

	// Admin peer may read and write automation memory (host Path still stripped).
	adminHost, adminActor, _ := setupPeerTestHost(t, p.AccessAdmin)
	adminHost.works = http.NewServeMux()
	adminPlan, err := adminHost.App.SaveAutomation(t.Context(), "", model.AutomationInput{
		Name:        "Admin Memory Loop",
		Prompt:      "Report one idea",
		Trigger:     model.AutomationTrigger{Kind: "schedule", Schedule: &model.AutomationSchedule{Time: "09:00", Timezone: "UTC"}},
		Destination: model.AutomationDestination{Mode: "topic", AgentID: "agent-a"},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw = callPeer(t, adminHost, adminActor, http.MethodPut, "/peer/v1/tasks/automations/"+adminPlan.ID+"/memory", map[string]any{
		"content": "- Rejected: duplicate idea\n",
	}, http.StatusOK)
	var saved model.AutomationMemory
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Content != "- Rejected: duplicate idea\n" || saved.Path != "" || saved.Bytes == 0 {
		t.Fatalf("unexpected admin peer saved automation memory: %+v", saved)
	}
}
