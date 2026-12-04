package device

import (
	"os/exec"
	"path/filepath"
	"sync"
)

// SandboxProbe describes the host OS sandboxing capability.
type SandboxProbe struct {
	Supported bool
	Backend   string // "seatbelt", "bwrap", or "unsupported"
	Detail    string
}

// AgentSandboxPolicy defines OS-level isolation for Agent provider subprocesses.
// It denies read/write access to Lever's own credential/database storage while
// keeping workspace, session assets, and developer toolchains functional.
type AgentSandboxPolicy struct {
	Enabled      bool
	LeverDataDir string   // Lever store directory containing lever.db, keys, tokens
	AllowPaths   []string // Subpaths inside LeverDataDir that remain readable/writable (e.g. session assets)
	SkipNested   bool     // Set when the provider already applies its own OS Seatbelt sandbox
}

// PluginSandboxPolicy defines OS-level isolation and optional network egress
// allowlist enforcement for external plugin stdio backends.
type PluginSandboxPolicy struct {
	Enabled        bool
	LeverDataDir   string
	PluginDir      string
	DataDir        string
	CacheDir       string
	RestrictEgress bool     // When true, route all outbound IP through EgressProxy enforcing ConnectOrigins
	ConnectOrigins []string // Manifest-declared allowed outbound origins (empty => deny outbound network when RestrictEgress=true)
}

var (
	sandboxProbeOnce sync.Once
	sandboxProbeVal  SandboxProbe
)

// ProbeSandbox checks once whether OS-level sandboxing is usable on this host.
func ProbeSandbox() SandboxProbe {
	sandboxProbeOnce.Do(func() {
		sandboxProbeVal = probeSandboxPlatform()
	})
	return sandboxProbeVal
}

// WrapAgentCommand wraps cmd in the platform OS sandbox if enabled, supported,
// and not skipped due to nested sandbox conflicts. Always returns a non-nil
// cleanup func.
func WrapAgentCommand(cmd *exec.Cmd, policy AgentSandboxPolicy) (func(), bool, error) {
	noop := func() {}
	if !policy.Enabled || policy.SkipNested || policy.LeverDataDir == "" {
		return noop, false, nil
	}
	if !ProbeSandbox().Supported {
		return noop, false, nil
	}
	return wrapAgentCommandPlatform(cmd, policy)
}

// WrapPluginCommand wraps a plugin stdio command in the platform OS sandbox
// plus an authenticated loopback egress proxy when policy.RestrictEgress is set.
// Always returns a non-nil cleanup func.
func WrapPluginCommand(cmd *exec.Cmd, policy PluginSandboxPolicy) (func(), bool, error) {
	noop := func() {}
	if !policy.Enabled {
		return noop, false, nil
	}
	var proxy *EgressProxy
	proxyPort := 0
	if policy.RestrictEgress {
		var err error
		proxy, err = StartEgressProxy(policy.ConnectOrigins)
		if err != nil {
			return noop, false, err
		}
		proxyPort = proxy.Port()
		cmd.Env = append(cmd.Env, proxy.Env()...)
	}

	if !ProbeSandbox().Supported {
		if proxy != nil {
			return proxy.Close, true, nil
		}
		return noop, false, nil
	}
	sbCleanup, wrapped, err := wrapPluginCommandPlatform(cmd, policy, proxyPort)
	if err != nil {
		if proxy != nil {
			proxy.Close()
		}
		return noop, false, err
	}
	cleanup := func() {
		if sbCleanup != nil {
			sbCleanup()
		}
		if proxy != nil {
			proxy.Close()
		}
	}
	return cleanup, wrapped, nil
}

// resolvePathWithAncestors resolves symlinks on p or its deepest existing
// ancestor directory so paths under symlinked roots (e.g. macOS /var ->
// /private/var) match kernel sandbox paths even before leaf creation.
func resolvePathWithAncestors(p string) string {
	cleaned := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return resolved
	}
	var tail []string
	cur := cleaned
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return cleaned
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{resolved}, tail...)
			return filepath.Join(parts...)
		}
	}
}
