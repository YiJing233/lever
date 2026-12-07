package httpapi_test

import (
	"testing"

	"lever/internal/model"
)

func TestGuardrailSettingsRoute(t *testing.T) {
	f := newFixture(t)

	var got model.GuardrailSettings
	f.request("GET", "/settings/guardrails", nil, 200, &got)
	if !got.Enabled {
		t.Fatalf("expected guardrail enabled by default, got %+v", got)
	}

	var saved model.GuardrailSettings
	f.request("PUT", "/settings/guardrails", model.GuardrailSettings{Enabled: false}, 200, &saved)
	if saved.Enabled {
		t.Fatalf("expected disabled after PUT, got %+v", saved)
	}

	var ov model.Overview
	f.request("GET", "/overview", nil, 200, &ov)
	if ov.GuardrailSettings.Enabled {
		t.Fatalf("expected overview guardrailSettings disabled, got %+v", ov.GuardrailSettings)
	}

	f.request("PUT", "/settings/guardrails", model.GuardrailSettings{Enabled: true}, 200, &saved)
	if !saved.Enabled {
		t.Fatalf("expected re-enabled after PUT, got %+v", saved)
	}
}
