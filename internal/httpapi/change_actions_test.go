package httpapi_test

import (
	"testing"

	"lever/internal/model"
)

func TestChangeActionSettingsAPI(t *testing.T) {
	f := newFixture(t)

	var ov model.Overview
	f.request("GET", "/overview", nil, 200, &ov)
	if ov.ChangeActionSettings.Customized || len(ov.ChangeActionSettings.Actions) != 0 {
		t.Fatalf("unexpected initial overview changeActionSettings: %+v", ov.ChangeActionSettings)
	}

	var current model.ChangeActionSettings
	f.request("GET", "/settings/change-actions", nil, 200, &current)
	if current.Customized || current.Actions == nil || len(current.Actions) != 0 {
		t.Fatalf("unexpected initial GET /settings/change-actions: %+v", current)
	}

	// Reject invalid mode.
	f.request("PUT", "/settings/change-actions", map[string]any{
		"customized": true,
		"actions": []map[string]any{
			{"id": "a1", "label": "Commit", "prompt": "Commit", "mode": "invalid", "enabled": true},
		},
	}, 400, nil)

	// Save customized actions and verify overview reflects them.
	var saved model.ChangeActionSettings
	f.request("PUT", "/settings/change-actions", model.ChangeActionSettings{
		Customized: true,
		Actions: []model.ChangeAction{
			{ID: "ppe", Label: "  Deploy PPE ", Prompt: "  Deploy preview  ", Mode: model.ChangeActionModeSend, Enabled: true},
			{Label: "Commit", Prompt: "Commit changes", Enabled: false},
			{ID: "topic", Label: "Push", Prompt: "Push branch", Mode: model.ChangeActionModeTopic, Enabled: true},
			{ID: "silent", Label: "Silent PR", Prompt: "Create PR", Mode: model.ChangeActionModeSilentTopic, Enabled: true},
		},
	}, 200, &saved)
	if !saved.Customized || len(saved.Actions) != 4 {
		t.Fatalf("unexpected saved settings: %+v", saved)
	}
	if saved.Actions[0].Label != "Deploy PPE" || saved.Actions[0].Prompt != "Deploy preview" || saved.Actions[0].Mode != model.ChangeActionModeSend {
		t.Fatalf("unexpected first action: %+v", saved.Actions[0])
	}
	if saved.Actions[1].ID == "" || saved.Actions[1].Mode != model.ChangeActionModeFill || saved.Actions[1].Enabled {
		t.Fatalf("unexpected second action: %+v", saved.Actions[1])
	}
	if saved.Actions[2].Mode != model.ChangeActionModeTopic || saved.Actions[3].Mode != model.ChangeActionModeSilentTopic {
		t.Fatalf("unexpected topic modes: %+v", saved.Actions[2:])
	}

	f.request("GET", "/overview", nil, 200, &ov)
	if !ov.ChangeActionSettings.Customized || len(ov.ChangeActionSettings.Actions) != 4 {
		t.Fatalf("overview did not reflect saved changeActionSettings: %+v", ov.ChangeActionSettings)
	}

	// Reset back to defaults.
	var reset model.ChangeActionSettings
	f.request("PUT", "/settings/change-actions", model.ChangeActionSettings{
		Customized: false,
		Actions: []model.ChangeAction{
			{ID: "ignored", Label: "Ignored", Prompt: "Ignored", Enabled: true},
		},
	}, 200, &reset)
	if reset.Customized || len(reset.Actions) != 0 {
		t.Fatalf("expected reset settings to clear customized actions, got %+v", reset)
	}
	// Also verify resetting into a reused struct explicitly sets Customized=false.
	f.request("GET", "/settings/change-actions", nil, 200, &saved)
	if saved.Customized || len(saved.Actions) != 0 {
		t.Fatalf("expected GET after reset to explicitly return customized=false, got %+v", saved)
	}
}

func TestQuietTopicSendAPI(t *testing.T) {
	f := newFixture(t)
	agent := f.agent("claude")

	// Quiet execution is rejected for non-topic operations.
	f.request("POST", "/messages", model.SendInput{
		CommandID: "cmd-quiet-main",
		AgentID:   agent.ID,
		Operation: "main",
		Text:      "Should fail",
		Quiet:     true,
	}, 400, nil)

	// Start a normal chat first so we can verify quiet topic runs stay silent inside it.
	var first model.Run
	f.request("POST", "/messages", model.SendInput{
		CommandID: "cmd-main-1",
		AgentID:   agent.ID,
		Operation: "main",
		Text:      "hello",
	}, 200, &first)
	f.wait(first.ID, "completed")

	var normalTopic model.Run
	f.request("POST", "/messages", model.SendInput{
		CommandID: "cmd-normal-topic-1",
		ChatID:    first.ChatID,
		Operation: "topic",
		Text:      "normal background commit",
	}, 200, &normalTopic)
	f.wait(normalTopic.ID, "completed")

	// Quiet reply on an existing topic is also rejected.
	f.request("POST", "/messages", model.SendInput{
		CommandID: "cmd-quiet-reply",
		ChatID:    first.ChatID,
		SessionID: normalTopic.SessionID,
		Operation: "reply",
		Text:      "Should fail",
		Quiet:     true,
	}, 400, nil)

	var quietRun model.Run
	f.request("POST", "/messages", model.SendInput{
		CommandID: "cmd-quiet-topic-1",
		ChatID:    first.ChatID,
		Operation: "topic",
		Text:      "background commit",
		Quiet:     true,
	}, 200, &quietRun)
	if !quietRun.Quiet {
		t.Fatalf("expected created run to be quiet: %+v", quietRun)
	}
	done := f.wait(quietRun.ID, "completed")
	if !done.Quiet {
		t.Fatalf("expected completed run to remain quiet: %+v", done)
	}

	var ov model.Overview
	f.request("GET", "/overview", nil, 200, &ov)
	var foundQuiet, foundNormal *model.Conversation
	for i := range ov.Conversations {
		switch ov.Conversations[i].ID {
		case quietRun.SessionID:
			foundQuiet = &ov.Conversations[i]
		case normalTopic.SessionID:
			foundNormal = &ov.Conversations[i]
		}
	}
	if foundNormal == nil || foundNormal.BackgroundOnly || foundNormal.UnreadSequence == 0 {
		t.Fatalf("expected normal background topic to record foreground unread, got %+v", foundNormal)
	}
	if foundQuiet == nil || !foundQuiet.BackgroundOnly || foundQuiet.UnreadSequence != 0 {
		t.Fatalf("expected silent topic to stay backgroundOnly without unread, got %+v", foundQuiet)
	}
}
