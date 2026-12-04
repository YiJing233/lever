//go:build darwin

package device

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const seatbeltBin = "/usr/bin/sandbox-exec"

func probeSandboxPlatform() SandboxProbe {
	if _, err := os.Stat(seatbeltBin); err != nil {
		return SandboxProbe{Supported: false, Backend: "unsupported", Detail: "sandbox-exec not found"}
	}
	if err := exec.Command(seatbeltBin, "-p", "(version 1)(allow default)", "/usr/bin/true").Run(); err != nil {
		return SandboxProbe{Supported: false, Backend: "unsupported", Detail: "sandbox-exec probe failed: " + err.Error()}
	}
	return SandboxProbe{Supported: true, Backend: "seatbelt", Detail: "macOS Seatbelt (sandbox-exec)"}
}

func seatbeltQuote(p string) string {
	cleaned := resolvePathWithAncestors(p)
	escaped := strings.ReplaceAll(cleaned, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

func buildAgentSeatbeltProfile(policy AgentSandboxPolicy) string {
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n")
	// Deny reading/writing Lever's store directory (database, keys, tokens, IPC socket),
	// while permitting metadata lstat/stat so path canonicalization (realpath/EvalSymlinks)
	// into allowed subpaths works reliably across Go, Node, and Python runtimes.
	quotedDir := seatbeltQuote(policy.LeverDataDir)
	b.WriteString(fmt.Sprintf("(deny file-read* file-write* (subpath %s))\n", quotedDir))
	b.WriteString(fmt.Sprintf("(allow file-read-metadata (subpath %s))\n", quotedDir))
	for _, allow := range policy.AllowPaths {
		allow = strings.TrimSpace(allow)
		if allow == "" {
			continue
		}
		b.WriteString(fmt.Sprintf("(allow file-read* file-write* (subpath %s))\n", seatbeltQuote(allow)))
	}
	return b.String()
}

func buildPluginSeatbeltProfile(policy PluginSandboxPolicy, proxyPort int) string {
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n")
	if policy.LeverDataDir != "" {
		quotedDir := seatbeltQuote(policy.LeverDataDir)
		b.WriteString(fmt.Sprintf("(deny file-read* file-write* (subpath %s))\n", quotedDir))
		b.WriteString(fmt.Sprintf("(allow file-read-metadata (subpath %s))\n", quotedDir))
	}
	for _, allow := range []string{policy.PluginDir, policy.DataDir, policy.CacheDir} {
		allow = strings.TrimSpace(allow)
		if allow == "" {
			continue
		}
		b.WriteString(fmt.Sprintf("(allow file-read* file-write* (subpath %s))\n", seatbeltQuote(allow)))
	}
	// When RestrictEgress is active, block direct IP egress and route outbound HTTP/HTTPS exclusively through our loopback proxy.
	if proxyPort > 0 {
		b.WriteString("(deny network-outbound (remote ip))\n")
		b.WriteString(fmt.Sprintf("(allow network-outbound (remote ip \"localhost:%d\"))\n", proxyPort))
	}
	return b.String()
}

func wrapWithSeatbelt(cmd *exec.Cmd, profile string) (func(), bool, error) {
	origPath := cmd.Path
	origArgs := cmd.Args
	if len(origArgs) == 0 {
		origArgs = []string{origPath}
	}
	newArgs := make([]string, 0, 3+len(origArgs))
	newArgs = append(newArgs, seatbeltBin, "-p", profile, origPath)
	if len(origArgs) > 1 {
		newArgs = append(newArgs, origArgs[1:]...)
	}
	cmd.Path = seatbeltBin
	cmd.Args = newArgs
	return func() {}, true, nil
}

func wrapAgentCommandPlatform(cmd *exec.Cmd, policy AgentSandboxPolicy) (func(), bool, error) {
	return wrapWithSeatbelt(cmd, buildAgentSeatbeltProfile(policy))
}

func wrapPluginCommandPlatform(cmd *exec.Cmd, policy PluginSandboxPolicy, proxyPort int) (func(), bool, error) {
	return wrapWithSeatbelt(cmd, buildPluginSeatbeltProfile(policy, proxyPort))
}
