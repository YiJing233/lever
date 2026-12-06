package provider

import (
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"

	"lever/internal/model"
)

func TestInputMessagePrependsMemoryContextBeforeHistory(t *testing.T) {
	in := Input{
		MemoryContext:  "<lever-memory>\n- use Chinese\n</lever-memory>",
		HistoryContext: "<history>old</history>",
		Text:           "hello",
	}
	got := in.Message()
	memIdx := strings.Index(got, "<lever-memory>")
	histIdx := strings.Index(got, "<history>")
	msgIdx := strings.Index(got, "Current user message:\nhello")
	if memIdx < 0 || histIdx <= memIdx || msgIdx <= histIdx {
		t.Fatalf("unexpected message ordering:\n%s", got)
	}
}

func TestPrepareSlashPromptClearsMemoryContext(t *testing.T) {
	in := Input{
		Text:          " /compact ",
		MemoryContext: "<lever-memory>\n- keep brief\n</lever-memory>",
	}
	in.prepareSlashPrompt()
	if in.Text != "/compact" {
		t.Fatalf("expected trimmed slash command, got %q", in.Text)
	}
	if in.MemoryContext != "" {
		t.Fatalf("expected MemoryContext cleared for slash command, got %q", in.MemoryContext)
	}
}

func TestApplyClaudeMemoryEnv(t *testing.T) {
	cmd := exec.Command("true")
	cmd.Env = []string{"FOO=1", "CLAUDE_CODE_DISABLE_AUTO_MEMORY=0"}

	applyClaudeMemoryEnv(cmd, false)
	if !slices.Contains(cmd.Env, "CLAUDE_CODE_DISABLE_AUTO_MEMORY=0") {
		t.Fatalf("expected existing env preserved when disabled=false, got %v", cmd.Env)
	}

	applyClaudeMemoryEnv(cmd, true)
	if slices.Contains(cmd.Env, "CLAUDE_CODE_DISABLE_AUTO_MEMORY=0") {
		t.Fatalf("expected old value replaced, got %v", cmd.Env)
	}
	if !slices.Contains(cmd.Env, "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1") {
		t.Fatalf("expected CLAUDE_CODE_DISABLE_AUTO_MEMORY=1, got %v", cmd.Env)
	}
}

func TestResidentLaunchSpecsTrackDisableNativeMemory(t *testing.T) {
	inOff := Input{
		Provider: model.Provider{ID: "p1", Type: "claude"},
		Profile:  model.Profile{Instructions: "be concise", DisableNativeMemory: false},
	}
	inOn := inOff
	inOn.Profile.DisableNativeMemory = true

	claudeOff := newClaudeLaunchSpec(inOff, "/bin/claude", "/tmp", "lever", nil)
	claudeOn := newClaudeLaunchSpec(inOn, "/bin/claude", "/tmp", "lever", nil)
	if reflect.DeepEqual(claudeOff, claudeOn) {
		t.Fatal("expected claudeLaunchSpec to differ when DisableNativeMemory changes")
	}

	codexOff := newCodexLaunchSpec(inOff, "/bin/codex", "/tmp", []string{"/tmp"})
	codexOn := newCodexLaunchSpec(inOn, "/bin/codex", "/tmp", []string{"/tmp"})
	if reflect.DeepEqual(codexOff, codexOn) {
		t.Fatal("expected codexLaunchSpec to differ when DisableNativeMemory changes")
	}
}

func TestACPPromptWithLeadingCommandMovesMemoryTrailing(t *testing.T) {
	in := Input{
		Text:          "/browser open https://example.com",
		MemoryContext: "<lever-memory>\n- concise replies\n</lever-memory>",
	}
	blocks, err := acpPromptWithLeadingCommand(in, model.ProviderCapabilities{}, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 1 || blocks[0].Text == nil {
		t.Fatalf("expected single text block, got %+v", blocks)
	}
	got := blocks[0].Text.Text
	if !strings.HasPrefix(got, "/browser open https://example.com") {
		t.Fatalf("expected leading command at byte 0, got %q", got)
	}
	if !strings.Contains(got, "<lever-memory>") {
		t.Fatalf("expected MemoryContext appended in trailing text, got %q", got)
	}
}
