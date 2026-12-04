//go:build !darwin && !linux

package device

import "os/exec"

func probeSandboxPlatform() SandboxProbe {
	return SandboxProbe{Supported: false, Backend: "unsupported", Detail: "OS sandbox is supported on macOS and Linux"}
}

func wrapAgentCommandPlatform(_ *exec.Cmd, _ AgentSandboxPolicy) (func(), bool, error) {
	return func() {}, false, nil
}

func wrapPluginCommandPlatform(_ *exec.Cmd, _ PluginSandboxPolicy, _ int) (func(), bool, error) {
	return func() {}, false, nil
}
