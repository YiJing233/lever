package provider

import (
	"context"
	"log/slog"
	"os/exec"
	"path/filepath"
	"runtime"

	"lever/internal/device"
)

type sandboxInputKey struct{}

func withSandboxInput(ctx context.Context, in Input) context.Context {
	if !in.AgentSandbox || in.LeverDataDir == "" {
		return ctx
	}
	return context.WithValue(ctx, sandboxInputKey{}, &in)
}

func sandboxInputFromContext(ctx context.Context) *Input {
	if ctx == nil {
		return nil
	}
	v, _ := ctx.Value(sandboxInputKey{}).(*Input)
	return v
}

// wrapProviderCommand applies Lever's OS-level credential isolation sandbox to
// an Agent provider subprocess when enabled. It denies access to Lever's own
// SQLite database, pairing keys, channel credentials, and other providers'
// profiles while re-allowing this session's assets, managed worktrees, skills,
// notes, and this specific provider's configuration directory.
func wrapProviderCommand(cmd *exec.Cmd, in Input) func() {
	if !in.AgentSandbox || in.LeverDataDir == "" {
		return func() {}
	}
	skipNested := false
	if runtime.GOOS == "darwin" && in.Provider.Type == "codex" {
		// Codex enforces its own macOS Seatbelt sandbox in read-only and
		// workspace-write/auto modes; nested sandbox_apply fails with EPERM.
		perm := string(in.Selection.Permission)
		if perm == "" || perm == "read_only" || perm == "read-only" || perm == "auto" || perm == "ask" {
			skipNested = true
		}
	}
	if runtime.GOOS == "darwin" && in.Provider.Type == "claude" && claudeSandboxEnabled(in.Provider) {
		// Claude Code's native macOS Seatbelt sandbox fails with EPERM when nested.
		skipNested = true
	}
	allow := []string{
		filepath.Join(in.LeverDataDir, "tools"),
		filepath.Join(in.LeverDataDir, "worktrees"),
		filepath.Join(in.LeverDataDir, "skill-subscriptions"),
		filepath.Join(in.LeverDataDir, "plugin-packages"),
		filepath.Join(in.LeverDataDir, "notes"),
	}
	if in.Assets != "" {
		allow = append(allow, in.Assets)
	}
	if cfgDir := ConfigurationDirectory(in.Provider); cfgDir != "" {
		allow = append(allow, cfgDir)
	}
	if in.Provider.Type == "antigravity" {
		allow = append(allow, filepath.Join(in.LeverDataDir, "providers", "antigravity"))
	}
	for _, r := range in.Session.Scope.Roots {
		if r.Path != "" {
			allow = append(allow, r.Path)
		}
	}
	for _, r := range in.Skills.Bundled {
		if r != "" {
			allow = append(allow, r)
		}
	}
	for _, r := range in.Skills.ClaudeDirectories {
		if r != "" {
			allow = append(allow, r)
		}
	}
	cleanup, _, err := device.WrapAgentCommand(cmd, device.AgentSandboxPolicy{
		Enabled:      true,
		LeverDataDir: in.LeverDataDir,
		AllowPaths:   allow,
		SkipNested:   skipNested,
	})
	if err != nil {
		slog.Warn("agent OS sandbox wrap failed; continuing unsandboxed", "provider", in.Provider.Type, "error", err)
		return func() {}
	}
	return cleanup
}
