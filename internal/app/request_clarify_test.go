package app

import (
	"context"
	"strings"
	"testing"

	"lever/internal/model"
	"lever/internal/provider"
)

func TestClarifySinkCollectsTextItemsAndDeniesPrompts(t *testing.T) {
	sink := &clarifySink{}
	_ = sink.Item(model.Item{ID: "r1", Kind: "reasoning", Text: "internal thought"})
	_ = sink.Item(model.Item{ID: "t1", Kind: "text", Text: "Draft"})
	_ = sink.Item(model.Item{ID: "t1", Kind: "text", Text: "First paragraph."})
	_ = sink.Item(model.Item{ID: "tool1", Kind: "tool", Title: "Read file"})
	_ = sink.Item(model.Item{ID: "t2", Kind: "text", Text: "Second paragraph."})

	got := sink.text()
	want := "First paragraph.\n\nSecond paragraph."
	if got != want {
		t.Fatalf("clarifySink.text() = %q, want %q", got, want)
	}

	ans, err := sink.Ask(context.Background(), model.Request{ID: "req1", Kind: "approval"})
	if err != nil || ans.Allow {
		t.Fatalf("expected Ask to deny without error, got (%+v, %v)", ans, err)
	}

	summary := summarizeRunItemsForClarify([]model.Item{
		{ID: "1", Kind: "text", Text: "Checked database schema"},
		{ID: "2", Kind: "tool", Title: "psql -c 'DROP TABLE temp_cache'"},
	})
	if !strings.Contains(summary, "Checked database schema") || !strings.Contains(summary, "[tool] psql") {
		t.Fatalf("unexpected summarizeRunItemsForClarify output: %q", summary)
	}
}

func TestClarifyReadOnlyPermissionAcrossProviders(t *testing.T) {
	cases := []struct {
		name string
		cfg  model.Provider
		cat  *model.Catalog
	}{
		{"codex", model.Provider{ID: "codex", Type: "codex"}, nil},
		{"claude", model.Provider{ID: "claude", Type: "claude"}, nil},
		{"pi", model.Provider{ID: "pi", Type: "pi"}, nil},
		{"antigravity-cli", model.Provider{ID: "antigravity", Type: "antigravity", Command: "agy"}, nil},
		{"acp-discovered", model.Provider{ID: "opencode", Type: "opencode"}, &model.Catalog{
			Permissions: []model.PermissionInfo{{ID: "plan", Mode: "read_only"}, {ID: "ask", Mode: "ask"}},
		}},
	}
	for _, tc := range cases {
		perm, ok := provider.PermissionForPolicy(
			tc.cfg,
			tc.cat,
			model.AgentPermissionReadOnly,
			model.DefaultPermissionAuto,
		)
		if !ok || perm == "" {
			t.Errorf("provider %q returned empty read-only permission (%q, %v)", tc.name, perm, ok)
		}
	}
}
