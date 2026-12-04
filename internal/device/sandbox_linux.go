//go:build linux

package device

import (
	"os"
	"os/exec"
	"strings"
)

func probeSandboxPlatform() SandboxProbe {
	bin, err := exec.LookPath("bwrap")
	if err != nil {
		return SandboxProbe{Supported: false, Backend: "unsupported", Detail: "bubblewrap (bwrap) not installed"}
	}
	if err := exec.Command(bin, "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "true").Run(); err != nil {
		return SandboxProbe{Supported: false, Backend: "unsupported", Detail: "bwrap user namespace unavailable: " + err.Error()}
	}
	return SandboxProbe{Supported: true, Backend: "bwrap", Detail: "Linux Bubblewrap (bwrap)"}
}

func wrapWithBwrap(cmd *exec.Cmd, leverDataDir string, allowPaths []string, unshareNet bool) (func(), bool, error) {
	bin, err := exec.LookPath("bwrap")
	if err != nil {
		return func() {}, false, err
	}
	args := []string{
		bin,
		"--bind", "/", "/",
		"--dev", "/dev",
		"--proc", "/proc",
		"--die-with-parent",
	}
	if unshareNet {
		// Probe --unshare-net first in case AppArmor/container policy blocks netns.
		if exec.Command(bin, "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--unshare-net", "true").Run() == nil {
			args = append(args, "--unshare-net")
		}
	}
	if leverDataDir != "" {
		cleaned := resolvePathWithAncestors(leverDataDir)
		args = append(args, "--tmpfs", cleaned)
		for _, allow := range allowPaths {
			allow = strings.TrimSpace(allow)
			if allow == "" {
				continue
			}
			resolved := resolvePathWithAncestors(allow)
			if _, err := os.Stat(resolved); err == nil {
				args = append(args, "--bind", resolved, resolved)
			}
		}
	}
	origPath := cmd.Path
	origArgs := cmd.Args
	if len(origArgs) == 0 {
		origArgs = []string{origPath}
	}
	args = append(args, "--", origPath)
	if len(origArgs) > 1 {
		args = append(args, origArgs[1:]...)
	}
	cmd.Path = bin
	cmd.Args = args
	return func() {}, true, nil
}

func wrapAgentCommandPlatform(cmd *exec.Cmd, policy AgentSandboxPolicy) (func(), bool, error) {
	return wrapWithBwrap(cmd, policy.LeverDataDir, policy.AllowPaths, false)
}

func wrapPluginCommandPlatform(cmd *exec.Cmd, policy PluginSandboxPolicy, _ int) (func(), bool, error) {
	// Only unshare network when egress restriction is active AND zero origins are permitted.
	unshareNet := policy.RestrictEgress && len(policy.ConnectOrigins) == 0
	return wrapWithBwrap(cmd, policy.LeverDataDir, []string{policy.PluginDir, policy.DataDir, policy.CacheDir}, unshareNet)
}
