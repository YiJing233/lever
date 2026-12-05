package httpapi_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"lever/internal/app"
	"lever/internal/model"
)

func TestBrowserUseSettingsControlAndMCPToolGating(t *testing.T) {
	f := newFixture(t)
	agent := f.agent("codex")
	chat := f.chat(agent)

	listMCPTools := func() []string {
		t.Helper()
		var run model.Run
		f.request("POST", "/messages", model.SendInput{
			CommandID: app.ID(),
			ChatID:    chat.ID,
			Operation: "main",
			Text:      `[chat-context] []`,
		}, 200, &run)
		run = f.wait(run.ID, "completed")
		var receipt struct {
			Tools []string `json:"tools"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(run.Items[0].Text, "context:")), &receipt); err != nil {
			t.Fatalf("bad context receipt: %v (%s)", err, run.Items[0].Text)
		}
		return receipt.Tools
	}

	// Disabled by default on host.
	var status model.BrowserUseStatus
	f.request("GET", "/browser-use", nil, 200, &status)
	if status.Enabled || status.Running || status.Owner != "agent" {
		t.Fatalf("unexpected initial status: %+v", status)
	}

	// Starting while disabled returns 400.
	f.request("POST", "/browser-use/start", map[string]any{}, 400, nil)

	// Tools absent when both host and Agent are off.
	tools := listMCPTools()
	if slices.Contains(tools, "browser_look") || slices.Contains(tools, "browser_act") {
		t.Fatalf("expected browser tools hidden when disabled, got %v", tools)
	}

	// Enable on host only -> still hidden until Agent opts in.
	status = model.BrowserUseStatus{}
	f.request("PUT", "/browser-use", model.BrowserUseSettings{Enabled: true}, 200, &status)
	if !status.Enabled {
		t.Fatalf("expected host enabled: %+v", status)
	}
	tools = listMCPTools()
	if slices.Contains(tools, "browser_look") || slices.Contains(tools, "browser_act") {
		t.Fatalf("expected browser tools hidden when Agent disabled, got %v", tools)
	}

	// Enable on Agent too -> both browser_look and browser_act exposed.
	agent.Profile.BrowserUse = true
	f.request("PUT", "/agents/"+agent.ID, agent, 200, &agent)
	tools = listMCPTools()
	if !slices.Contains(tools, "browser_look") || !slices.Contains(tools, "browser_act") {
		t.Fatalf("expected browser_look and browser_act when both enabled, got %v", tools)
	}

	// Toggle takeover owner and validate epoch bump + invalid owner rejection.
	f.request("POST", "/browser-use/control", map[string]string{"owner": "invalid"}, 400, nil)
	var humanStatus model.BrowserUseStatus
	f.request("POST", "/browser-use/control", map[string]string{"owner": "human"}, 200, &humanStatus)
	if humanStatus.Owner != "human" || humanStatus.Epoch <= status.Epoch {
		t.Fatalf("unexpected human takeover status: %+v (prev epoch %d)", humanStatus, status.Epoch)
	}
	var agentStatus model.BrowserUseStatus
	f.request("POST", "/browser-use/control", map[string]string{"owner": "agent"}, 200, &agentStatus)
	if agentStatus.Owner != "agent" || agentStatus.Epoch <= humanStatus.Epoch {
		t.Fatalf("unexpected agent handback status: %+v (prev epoch %d)", agentStatus, humanStatus.Epoch)
	}

	// Disable on host -> tools hidden again even if Agent profile retains opt-in.
	status = model.BrowserUseStatus{}
	f.request("PUT", "/browser-use", model.BrowserUseSettings{Enabled: false}, 200, &status)
	if status.Enabled {
		t.Fatalf("expected host disabled: %+v", status)
	}
	tools = listMCPTools()
	if slices.Contains(tools, "browser_look") || slices.Contains(tools, "browser_act") {
		t.Fatalf("expected browser tools hidden after host disable, got %v", tools)
	}
}
