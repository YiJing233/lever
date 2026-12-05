package provider

import (
	"reflect"
	"strings"
	"testing"

	"lever/internal/model"
)

func TestDelegationAllowWaitPropagatesToProviders(t *testing.T) {
	base := Input{
		Provider: model.Provider{ID: "claude", Type: "claude"},
		Profile: model.Profile{
			DelegationPolicy:   model.DelegationPolicyAll,
			DelegationWaitMode: model.DelegationWaitModeAsync,
		},
		References: []model.Reference{{
			Kind: "agent",
			ID:   "worker-1",
			Name: "Backend Worker",
		}},
		Text:              "Delegate this",
		Assets:            t.TempDir(),
		MCPURL:            "http://127.0.0.1:4321/mcp",
		MCPToken:          "secret-token",
		DelegationEnabled: true,
	}

	asyncMsg := base.Message()
	if strings.Contains(asyncMsg, "delegate_wait") {
		t.Fatalf("async @agent message should not mention delegate_wait: %q", asyncMsg)
	}
	if !strings.Contains(asyncMsg, "End your turn after delegating") {
		t.Fatalf("async @agent message missing non-blocking guidance: %q", asyncMsg)
	}

	autoInput := base
	autoInput.DelegationAllowWait = true
	autoInput.Profile.DelegationWaitMode = model.DelegationWaitModeAuto
	autoMsg := autoInput.Message()
	if !strings.Contains(autoMsg, "delegate_wait") || !strings.Contains(autoMsg, "Prefer ending your turn") {
		t.Fatalf("auto @agent message missing balanced wait guidance: %q", autoMsg)
	}

	if reflect.DeepEqual(
		newClaudeLaunchSpec(base, "/usr/bin/claude", "/tmp", "", nil),
		newClaudeLaunchSpec(autoInput, "/usr/bin/claude", "/tmp", "", nil),
	) {
		t.Fatal("claude launch spec must differ when DelegationAllowWait changes")
	}
	if reflect.DeepEqual(
		newCodexLaunchSpec(base, "/usr/bin/codex", "/tmp", nil),
		newCodexLaunchSpec(autoInput, "/usr/bin/codex", "/tmp", nil),
	) {
		t.Fatal("codex launch spec must differ when DelegationAllowWait changes")
	}
	if reflect.DeepEqual(
		newACPLaunchSpec(base, "/usr/bin/agy", "/tmp", nil, true),
		newACPLaunchSpec(autoInput, "/usr/bin/agy", "/tmp", nil, true),
	) {
		t.Fatal("acp launch spec must differ when DelegationAllowWait changes")
	}

	dirAsync, envAsync, err := preparePiMCP(base)
	if err != nil {
		t.Fatalf("preparePiMCP async: %v", err)
	}
	if dirAsync == "" {
		t.Fatal("expected pi mcp dir for async")
	}
	reqAsync := findEnv(envAsync, "LEVER_PI_REQUIRED")
	if strings.Contains(reqAsync, "delegate_wait") {
		t.Fatalf("async pi required tools must omit delegate_wait, got %q", reqAsync)
	}
	if !strings.Contains(reqAsync, "delegate_start") {
		t.Fatalf("async pi required tools missing delegate_start, got %q", reqAsync)
	}

	dirAuto, envAuto, err := preparePiMCP(autoInput)
	if err != nil {
		t.Fatalf("preparePiMCP auto: %v", err)
	}
	if dirAuto == "" {
		t.Fatal("expected pi mcp dir for auto")
	}
	reqAuto := findEnv(envAuto, "LEVER_PI_REQUIRED")
	if !strings.Contains(reqAuto, "delegate_wait") {
		t.Fatalf("auto pi required tools must include delegate_wait, got %q", reqAuto)
	}
}

func findEnv(env []string, key string) string {
	prefix := key + "="
	for _, entry := range env {
		if val, ok := strings.CutPrefix(entry, prefix); ok {
			return val
		}
	}
	return ""
}
