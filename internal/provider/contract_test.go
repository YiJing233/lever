package provider

import (
	"slices"
	"testing"

	"lever/internal/model"
)

func TestDriverRegistryContract(t *testing.T) {
	if len(drivers) == 0 {
		t.Fatal("no provider drivers registered")
	}

	types := Types()
	if len(types) != len(drivers) {
		t.Fatalf("Types() returned %d entries, drivers has %d", len(types), len(drivers))
	}
	for i := 1; i < len(types); i++ {
		if types[i-1].ID >= types[i].ID {
			t.Fatalf("Types() not strictly sorted: %q before %q", types[i-1].ID, types[i].ID)
		}
	}

	for id, d := range drivers {
		if d.definition.ID != id {
			t.Errorf("driver %q has mismatched definition.ID %q", id, d.definition.ID)
		}
		if d.definition.Name == "" {
			t.Errorf("driver %q missing display name", id)
		}
		if d.run == nil {
			t.Errorf("driver %q missing run implementation", id)
		}
		if d.discover == nil {
			t.Errorf("driver %q missing discover implementation", id)
		}

		caps := Capabilities(id)
		if d.acp {
			if !caps.MCP {
				t.Errorf("ACP driver %q must expose MCP capability", id)
			}
		} else {
			if len(d.permissions) == 0 {
				t.Errorf("non-ACP driver %q must declare permissions", id)
			}
			if !slices.Contains(d.permissions, d.defaultPermission) {
				t.Errorf("driver %q defaultPermission %q not in permissions %v", id, d.defaultPermission, d.permissions)
			}
			if d.skills == nil {
				t.Errorf("non-ACP driver %q missing skills discovery implementation", id)
			}
		}

		canPause := Input{Provider: model.Provider{Type: id}}.CanPauseTurn()
		if canPause != SupportsTurnContinuation(id) {
			t.Errorf("driver %q CanPauseTurn()=%v disagrees with SupportsTurnContinuation()=%v", id, canPause, SupportsTurnContinuation(id))
		}
	}
}
