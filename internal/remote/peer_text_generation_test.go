package remote

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"lever/internal/model"
	p "lever/internal/remoteproto"
)

func TestPeerTextGenerationPermissionsAndSanitization(t *testing.T) {
	const secret = "dummy-peer-credential-placeholder"

	// Non-admin (AccessWorkspace) can read settings, but cannot read generator list or modify routing.
	wsHost, wsActor, _ := setupPeerTestHost(t, p.AccessWorkspace)
	if _, err := wsHost.App.CreateTextGenerator(context.Background(), model.TextGeneratorInput{
		ID:           "or",
		Name:         "OpenRouter",
		Preset:       "openrouter",
		Protocol:     "openai_compatible",
		BaseURL:      "https://openrouter.ai/api/v1",
		APIKey:       secret,
		DefaultModel: "anthropic/claude-haiku-4.5",
		Enabled:      true,
	}); err != nil {
		t.Fatal(err)
	}

	var wsSettings model.TextGenerationSettings
	if err := json.Unmarshal(callPeer(t, wsHost, wsActor, http.MethodGet, "/peer/v1/settings/text-generation", nil, http.StatusOK), &wsSettings); err != nil {
		t.Fatal(err)
	}
	if wsSettings.Default.Mode != "auto" {
		t.Fatalf("unexpected default settings: %+v", wsSettings)
	}
	callPeer(t, wsHost, wsActor, http.MethodGet, "/peer/v1/text-generators", nil, http.StatusForbidden)
	callPeer(t, wsHost, wsActor, http.MethodPut, "/peer/v1/settings/text-generation", model.TextGenerationSettings{
		Default: model.TextModelRoute{Mode: "generator", GeneratorID: "or", Model: "anthropic/claude-haiku-4.5"},
	}, http.StatusForbidden)

	// Admin can read sanitized generators (no secret!) and update routing.
	h, actor, _ := setupPeerTestHost(t, p.AccessAdmin)
	if _, err := h.App.CreateTextGenerator(context.Background(), model.TextGeneratorInput{
		ID:           "or",
		Name:         "OpenRouter",
		Preset:       "openrouter",
		Protocol:     "openai_compatible",
		BaseURL:      "https://openrouter.ai/api/v1",
		APIKey:       secret,
		DefaultModel: "anthropic/claude-haiku-4.5",
		Enabled:      true,
	}); err != nil {
		t.Fatal(err)
	}

	rawGens := callPeer(t, h, actor, http.MethodGet, "/peer/v1/text-generators", nil, http.StatusOK)
	if strings.Contains(string(rawGens), secret) {
		t.Fatalf("API key leaked over peer endpoint: %s", string(rawGens))
	}
	var gens []model.TextGenerator
	if err := json.Unmarshal(rawGens, &gens); err != nil {
		t.Fatal(err)
	}
	if len(gens) != 1 || gens[0].ID != "or" || !gens[0].HasAPIKey {
		t.Fatalf("unexpected peer generators: %+v", gens)
	}

	var saved model.TextGenerationSettings
	if err := json.Unmarshal(callPeer(t, h, actor, http.MethodPut, "/peer/v1/settings/text-generation", model.TextGenerationSettings{
		Default:             model.TextModelRoute{Mode: "generator", GeneratorID: "or", Model: "anthropic/claude-haiku-4.5"},
		NativeTitlePriority: "native_first",
		FallbackToRuntime:   false,
	}, http.StatusOK), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Default.Mode != "generator" || saved.Default.GeneratorID != "or" || saved.NativeTitlePriority != "native_first" {
		t.Fatalf("unexpected saved peer settings: %+v", saved)
	}
}
