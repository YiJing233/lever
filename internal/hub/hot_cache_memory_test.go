package hub

import "testing"

func TestIsAgentMemoryCachePath(t *testing.T) {
	valid := []string{
		"agents/agent-1/memory",
		"agents/abc_123/memory",
		"agents/a%20b/memory",
	}
	for _, path := range valid {
		if !isAgentMemoryCachePath(path) {
			t.Fatalf("expected %q to match agent memory cache path", path)
		}
	}
	invalid := []string{
		"agents//memory",
		"agents/a/b/memory",
		"agents/agent-1/files",
		"agents/agent-1/memory/extra",
		"overview",
		"tasks/notes/n1",
	}
	for _, path := range invalid {
		if isAgentMemoryCachePath(path) {
			t.Fatalf("expected %q NOT to match agent memory cache path", path)
		}
	}
}
