package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lever/internal/model"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestIsAllowedCuaURLBlocksUntrustedHosts(t *testing.T) {
	allowed := []string{
		"https://api.github.com/repos/trycua/cua/releases",
		"https://github.com/trycua/cua/releases/download/cua-driver-rs-v0.73.3/install.sh",
		"https://objects.githubusercontent.com/github-production-release-asset/123",
		"https://release-assets.githubusercontent.com/asset.sh",
	}
	for _, raw := range allowed {
		u, err := url.Parse(raw)
		if err != nil || !isAllowedCuaURL(u, false) {
			t.Fatalf("expected URL %q to be allowed", raw)
		}
	}
	blocked := []string{
		"http://github.com/trycua/cua/releases",
		"http://127.0.0.1:8080/install.sh",
		"https://evil.example.com/install.sh",
		"https://github.com.evil.com/install.sh",
		"https://cua.ai/driver/install.sh",
		"https://notgithubusercontent.com/a",
	}
	for _, raw := range blocked {
		u, err := url.Parse(raw)
		if err == nil && isAllowedCuaURL(u, false) {
			t.Fatalf("expected URL %q to be blocked", raw)
		}
	}
}

func TestCuaInstallCapabilityMatrix(t *testing.T) {
	has := func(names ...string) func(string) (string, error) {
		set := map[string]bool{}
		for _, n := range names {
			set[n] = true
		}
		return func(name string) (string, error) {
			if set[name] {
				return "/usr/bin/" + name, nil
			}
			return "", exec.ErrNotFound
		}
	}
	writable := func(boolVal bool) func(string) bool {
		return func(string) bool { return boolVal }
	}

	cases := []struct {
		name     string
		goos     string
		goarch   string
		tools    []string
		writable bool
		wantOK   bool
		wantWhy  string
	}{
		{"mac ready", "darwin", "arm64", []string{"bash", "curl", "codesign"}, true, true, ""},
		{"mac not writable", "darwin", "amd64", []string{"bash", "curl", "codesign"}, false, false, "applications_not_writable"},
		{"mac missing codesign", "darwin", "arm64", []string{"bash", "curl"}, true, false, "missing_shell_tools"},
		{"linux ready", "linux", "amd64", []string{"bash", "curl"}, false, true, ""},
		{"linux missing curl", "linux", "arm64", []string{"bash"}, false, false, "missing_shell_tools"},
		{"windows pwsh", "windows", "amd64", []string{"pwsh"}, false, true, ""},
		{"windows powershell", "windows", "arm64", []string{"powershell"}, false, true, ""},
		{"windows missing ps", "windows", "amd64", []string{"cmd"}, false, false, "missing_shell_tools"},
		{"unsupported os", "freebsd", "amd64", []string{"bash", "curl"}, true, false, "unsupported_platform"},
		{"unsupported arch", "linux", "386", []string{"bash", "curl"}, true, false, "unsupported_platform"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, why := cuaInstallCapabilityFor(tc.goos, tc.goarch, has(tc.tools...), writable(tc.writable))
			if ok != tc.wantOK || why != tc.wantWhy {
				t.Fatalf("got (%v, %q), want (%v, %q)", ok, why, tc.wantOK, tc.wantWhy)
			}
		})
	}
}

func TestResolveLatestCuaReleaseFiltersAndPaginates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		w.Header().Set("Content-Type", "application/json")
		if page == "1" {
			// Full page of unrelated/nightly releases forces moving to page 2.
			items := make([]map[string]any, 0, cuaReleasesPerPage)
			for i := 0; i < cuaReleasesPerPage-2; i++ {
				items = append(items, map[string]any{"tag_name": fmt.Sprintf("cua-spaces-v0.41.%d", i), "draft": false})
			}
			items = append(items,
				map[string]any{"tag_name": "nightly-cua-driver-rs-v0.99.0-nightly.20261207.1", "draft": false},
				map[string]any{"tag_name": "cua-driver-v1.5.0", "draft": false},
			)
			_ = json.NewEncoder(w).Encode(items)
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"tag_name": "cua-driver-rs-v0.99.9", "draft": true},
			{"tag_name": "cua-driver-rs-v0.73.2", "draft": false, "prerelease": true},
			{"tag_name": "cua-driver-rs-v0.73.10", "draft": false, "prerelease": true},
			{"tag_name": "cua-driver-rs-v0.73.3", "draft": false, "prerelease": true},
		})
	}))
	defer srv.Close()

	cfg := cuaInstallerConfig{
		releasesAPIURL:    srv.URL,
		allowInsecureHTTP: true,
	}
	rel, err := resolveLatestCuaRelease(context.Background(), newCuaHTTPClient(cfg), cfg)
	if err != nil {
		t.Fatalf("resolveLatestCuaRelease: %v", err)
	}
	if rel.Tag != "cua-driver-rs-v0.73.10" || rel.Version != "0.73.10" {
		t.Fatalf("got %+v, want cua-driver-rs-v0.73.10", rel)
	}
}

func TestResolveLatestCuaReleaseRateLimitMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	cfg := cuaInstallerConfig{
		releasesAPIURL:    srv.URL,
		allowInsecureHTTP: true,
	}
	_, err := resolveLatestCuaRelease(context.Background(), newCuaHTTPClient(cfg), cfg)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "rate limit") {
		t.Fatalf("expected rate limit error, got %v", err)
	}
}

func TestSelectVerifiedCuaScriptsDualVerification(t *testing.T) {
	rel, _ := parseCuaStableTag("cua-driver-rs-v0.73.3")
	installHash := sha256Hex([]byte("install-sh"))
	rustHash := sha256Hex([]byte("rust-sh"))
	commonHash := sha256Hex([]byte("common-sh"))
	psHash := sha256Hex([]byte("install-ps1"))

	manifestJSON := fmt.Sprintf(`{
		"tag": "cua-driver-rs-v0.73.3",
		"version": "0.73.3",
		"product": "cua-driver-rs",
		"repository": "trycua/cua",
		"assets": [
			{"name": "install.sh", "bytes": 10, "sha256": %q},
			{"name": "_install-rust.sh", "bytes": 7, "sha256": %q},
			{"name": "_install-common.sh", "bytes": 9, "sha256": %q},
			{"name": "install.ps1", "bytes": 11, "sha256": %q}
		]
	}`, installHash, rustHash, commonHash, psHash)

	sums := fmt.Sprintf("%s  install.sh\n%s *_install-rust.sh\n%s  _install-common.sh\n%s  install.ps1\n",
		installHash, rustHash, commonHash, psHash)

	specs, err := selectVerifiedCuaScripts(rel, []byte(manifestJSON), []byte(sums), "darwin")
	if err != nil {
		t.Fatalf("darwin valid: %v", err)
	}
	if len(specs) != 3 {
		t.Fatalf("expected 3 unix scripts including optional common helper, got %+v", specs)
	}

	winSpecs, err := selectVerifiedCuaScripts(rel, []byte(manifestJSON), []byte(sums), "windows")
	if err != nil || len(winSpecs) != 1 || winSpecs[0].Name != "install.ps1" {
		t.Fatalf("windows valid: specs=%+v err=%v", winSpecs, err)
	}

	// Mismatched hash between manifest and SHA256SUMS must fail closed.
	badSums := strings.Replace(sums, rustHash, strings.Repeat("0", 64), 1)
	if _, err := selectVerifiedCuaScripts(rel, []byte(manifestJSON), []byte(badSums), "linux"); err == nil {
		t.Fatal("expected mismatch error between manifest and SHA256SUMS")
	}

	// Untrusted repository metadata must fail closed.
	badManifest := strings.Replace(manifestJSON, `"trycua/cua"`, `"evil/cua"`, 1)
	if _, err := selectVerifiedCuaScripts(rel, []byte(badManifest), []byte(sums), "linux"); err == nil {
		t.Fatal("expected error for mismatched repository")
	}
}

func waitCuaSetupDone(t *testing.T, a *App) model.CuaDriverSetup {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		st := a.CuaDriverSetup()
		switch st.Phase {
		case "installed", "cancelled", "failed":
			return st
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for cua setup, last state: %+v", a.CuaDriverSetup())
	return model.CuaDriverSetup{}
}

func TestSetupCuaDriverEndToEndVerifiedUnix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix bash script test")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	binDir := t.TempDir()
	recordFile := filepath.Join(t.TempDir(), "invoked.txt")
	installSh := []byte(`#!/usr/bin/env bash
set -euo pipefail
SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
exec bash "$SCRIPT_DIR/_install-rust.sh" "$@"
`)
	rustSh := []byte(fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail
printf '\033[32mInstalling cua-driver %%s\033[0m\n' "$CUA_DRIVER_RS_VERSION"
printf 'args=%%s\n' "$*" > %q
printf 'ver=%%s\nno_connect=%%s\nno_test=%%s\nno_modify=%%s\ntelemetry=%%s\nrs_telemetry=%%s\nci=%%s\n' \
  "$CUA_DRIVER_RS_VERSION" "$CUA_DRIVER_NO_CONNECT" "$CUA_DRIVER_NO_TEST" \
  "$CUA_DRIVER_NO_MODIFY_PATH" "$CUA_DRIVER_TELEMETRY_ENABLED" \
  "$CUA_DRIVER_RS_TELEMETRY_ENABLED" "$CI" >> %q
cat > %q <<'EOF'
#!/usr/bin/env bash
echo "fake cua-driver 0.73.3"
EOF
chmod +x %q
echo "done!"
`, recordFile, recordFile, filepath.Join(binDir, "cua-driver"), filepath.Join(binDir, "cua-driver")))

	var tamperRust atomic.Bool
	manifest := map[string]any{
		"tag":        "cua-driver-rs-v0.73.3",
		"version":    "0.73.3",
		"product":    "cua-driver-rs",
		"repository": "trycua/cua",
		"assets": []map[string]any{
			{"name": "install.sh", "bytes": len(installSh), "sha256": sha256Hex(installSh)},
			{"name": "_install-rust.sh", "bytes": len(rustSh), "sha256": sha256Hex(rustSh)},
		},
	}
	sums := fmt.Sprintf("%s  install.sh\n%s  _install-rust.sh\n", sha256Hex(installSh), sha256Hex(rustSh))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"tag_name": "cua-driver-rs-v0.73.3", "draft": false, "prerelease": true},
			})
		case "/download/cua-driver-rs-v0.73.3/release-manifest.json":
			_ = json.NewEncoder(w).Encode(manifest)
		case "/download/cua-driver-rs-v0.73.3/SHA256SUMS":
			_, _ = w.Write([]byte(sums))
		case "/download/cua-driver-rs-v0.73.3/install.sh":
			_, _ = w.Write(installSh)
		case "/download/cua-driver-rs-v0.73.3/_install-rust.sh":
			if tamperRust.Load() {
				bad := append([]byte(nil), rustSh...)
				bad[len(bad)-1] ^= 0xff
				_, _ = w.Write(bad)
				return
			}
			_, _ = w.Write(rustSh)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { a.Shutdown() })

	a.cuaInstaller = &cuaInstallerConfig{
		releasesAPIURL:    srv.URL + "/releases",
		downloadBaseURL:   srv.URL + "/download",
		goos:              "linux",
		goarch:            "amd64",
		allowInsecureHTTP: true,
		skipProbe:         true,
		lookExecutable: func(name string) (string, error) {
			switch name {
			case "bash":
				return bashPath, nil
			case "curl":
				return "/usr/bin/curl", nil
			case "cua-driver":
				p := filepath.Join(binDir, "cua-driver")
				if st, err := os.Stat(p); err == nil && st.Mode()&0111 != 0 {
					return p, nil
				}
				return "", exec.ErrNotFound
			default:
				return "", exec.ErrNotFound
			}
		},
		dirWritable: func(string) bool { return true },
	}

	// First verify tampered script fails SHA-256 verification and never executes.
	tamperRust.Store(true)
	if _, err := a.SetupCuaDriver(context.Background(), "install"); err != nil {
		t.Fatalf("SetupCuaDriver(tampered): %v", err)
	}
	failed := waitCuaSetupDone(t, a)
	if failed.Phase != "failed" || !strings.Contains(failed.Error, "SHA-256") {
		t.Fatalf("expected SHA-256 failure, got %+v", failed)
	}
	if _, err := os.Stat(recordFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("tampered script must not have executed")
	}

	// Now allow clean script and verify full install + auto MCP server creation.
	tamperRust.Store(false)
	started, err := a.SetupCuaDriver(context.Background(), "install")
	if err != nil {
		t.Fatalf("SetupCuaDriver(install): %v", err)
	}
	if started.Phase != "resolving" {
		t.Fatalf("expected resolving initial phase, got %+v", started)
	}
	done := waitCuaSetupDone(t, a)
	if done.Phase != "installed" || done.Version != "0.73.3" {
		t.Fatalf("expected installed 0.73.3, got %+v", done)
	}
	if strings.Contains(done.Log, "\x1b[") || !strings.Contains(done.Log, "Installing cua-driver 0.73.3") {
		t.Fatalf("expected stripped ANSI log output, got %q", done.Log)
	}

	recorded, err := os.ReadFile(recordFile)
	if err != nil {
		t.Fatalf("read recordFile: %v", err)
	}
	recText := string(recorded)
	for _, want := range []string{
		"args=--no-connect --no-test --no-modify-path",
		"ver=0.73.3",
		"no_connect=1",
		"no_test=1",
		"no_modify=1",
		"telemetry=0",
		"rs_telemetry=0",
		"ci=1",
	} {
		if !strings.Contains(recText, want) {
			t.Fatalf("installer invocation missing %q in:\n%s", want, recText)
		}
	}

	servers, err := a.MCPServers(context.Background())
	if err != nil {
		t.Fatalf("MCPServers: %v", err)
	}
	var foundCua *model.MCPServer
	for i := range servers {
		if servers[i].ID == cuaDriverMCPID {
			foundCua = &servers[i]
		}
	}
	if foundCua == nil || !foundCua.Enabled || foundCua.Command != "cua-driver" || foundCua.AgentScope != model.AgentScopeAll {
		t.Fatalf("expected auto-registered enabled cua-driver MCP server with agentScope=all, got %+v", foundCua)
	}
}

func TestSetupCuaDriverCancelAndConflict(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix bash script test")
	}
	bashPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}

	readyFile := filepath.Join(t.TempDir(), "started")
	installSh := []byte(fmt.Sprintf("#!/usr/bin/env bash\ntouch %q\nsleep 30\n", readyFile))
	rustSh := []byte("#!/usr/bin/env bash\nexit 0\n")
	manifest := map[string]any{
		"tag":        "cua-driver-rs-v0.73.3",
		"version":    "0.73.3",
		"product":    "cua-driver-rs",
		"repository": "trycua/cua",
		"assets": []map[string]any{
			{"name": "install.sh", "bytes": len(installSh), "sha256": sha256Hex(installSh)},
			{"name": "_install-rust.sh", "bytes": len(rustSh), "sha256": sha256Hex(rustSh)},
		},
	}
	sums := fmt.Sprintf("%s  install.sh\n%s  _install-rust.sh\n", sha256Hex(installSh), sha256Hex(rustSh))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"tag_name": "cua-driver-rs-v0.73.3", "draft": false},
			})
		case "/download/cua-driver-rs-v0.73.3/release-manifest.json":
			_ = json.NewEncoder(w).Encode(manifest)
		case "/download/cua-driver-rs-v0.73.3/SHA256SUMS":
			_, _ = w.Write([]byte(sums))
		case "/download/cua-driver-rs-v0.73.3/install.sh":
			_, _ = w.Write(installSh)
		case "/download/cua-driver-rs-v0.73.3/_install-rust.sh":
			_, _ = w.Write(rustSh)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { a.Shutdown() })
	a.cuaInstaller = &cuaInstallerConfig{
		releasesAPIURL:    srv.URL + "/releases",
		downloadBaseURL:   srv.URL + "/download",
		goos:              "linux",
		goarch:            "amd64",
		allowInsecureHTTP: true,
		skipProbe:         true,
		lookExecutable: func(name string) (string, error) {
			if name == "bash" {
				return bashPath, nil
			}
			if name == "curl" {
				return "/usr/bin/curl", nil
			}
			return "", exec.ErrNotFound
		},
		dirWritable: func(string) bool { return true },
	}

	if _, err := a.SetupCuaDriver(context.Background(), "install"); err != nil {
		t.Fatalf("start install: %v", err)
	}
	// Concurrent install must be rejected with 409 conflict.
	if _, err := a.SetupCuaDriver(context.Background(), "install"); err == nil {
		t.Fatal("expected conflict on duplicate install")
	}
	// Wait until the bash process actually started.
	startedScript := false
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(readyFile); err == nil {
			startedScript = true
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !startedScript {
		t.Fatalf("installer script did not start within 5s; state=%+v", a.CuaDriverSetup())
	}
	cancelling, err := a.SetupCuaDriver(context.Background(), "cancel")
	if err != nil || cancelling.Phase != "cancelling" {
		t.Fatalf("expected cancelling state, got %+v err=%v", cancelling, err)
	}
	done := waitCuaSetupDone(t, a)
	if done.Phase != "cancelled" {
		t.Fatalf("expected cancelled state, got %+v", done)
	}
}

func TestProbeMCPServerResolvesLocalBinOutsideProcessPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix ~/.local/bin test")
	}
	fakeHome := t.TempDir()
	localBin := filepath.Join(fakeHome, ".local", "bin")
	if err := os.MkdirAll(localBin, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	marker := filepath.Join(fakeHome, "probed")
	binPath := filepath.Join(localBin, "lever-test-local-mcp")
	script := fmt.Sprintf("#!/bin/sh\ntouch %q\nexit 1\n", marker)
	if err := os.WriteFile(binPath, []byte(script), 0755); err != nil {
		t.Fatalf("write script: %v", err)
	}

	t.Setenv("HOME", fakeHome)
	t.Setenv("PATH", "/usr/bin:/bin")

	a, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { a.Shutdown() })

	if _, err := a.CreateMCPServer(context.Background(), model.MCPServerInput{
		ID:        "local-bin-test",
		Name:      "Local Bin Test",
		Transport: "stdio",
		Enabled:   true,
		Command:   "lever-test-local-mcp",
	}); err != nil {
		t.Fatalf("CreateMCPServer: %v", err)
	}

	probed, err := a.ProbeMCPServer(context.Background(), "local-bin-test")
	if err != nil {
		t.Fatalf("ProbeMCPServer: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("expected ProbeMCPServer to execute %s despite stripped PATH; probe=%+v", binPath, probed.Probe)
	}
}

func TestResolveAgentMCPServersIncludesAllScopeAndKeepsLegacySelected(t *testing.T) {
	ctx := context.Background()
	a, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { a.Shutdown() })

	if _, err := a.CreateMCPServer(ctx, model.MCPServerInput{
		ID:         "cua-driver",
		Name:       "Cua Driver",
		Transport:  "stdio",
		Enabled:    true,
		AgentScope: model.AgentScopeAll,
		Command:    "cua-driver",
		Args:       []string{"mcp"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.CreateMCPServer(ctx, model.MCPServerInput{
		ID:         "paused-all",
		Name:       "Paused All",
		Transport:  "stdio",
		Enabled:    false,
		AgentScope: model.AgentScopeAll,
		Command:    "echo",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.CreateMCPServer(ctx, model.MCPServerInput{
		ID:        "custom-selected",
		Name:      "Custom Selected",
		Transport: "stdio",
		Enabled:   true,
		Command:   "echo",
	}); err != nil {
		t.Fatal(err)
	}
	// Insert a legacy row omitting agentScope entirely to verify upgrade safety.
	if _, err := a.Store.DB.ExecContext(ctx,
		`INSERT INTO mcp_servers(id,data) VALUES('legacy-srv','{"id":"legacy-srv","name":"Legacy","transport":"stdio","enabled":true,"command":"echo"}')`,
	); err != nil {
		t.Fatal(err)
	}

	// Brand-new Agent with empty mcpServers automatically receives enabled "all" servers only.
	got, err := a.resolveAgentMCPServers(ctx, nil)
	if err != nil {
		t.Fatalf("resolveAgentMCPServers(nil): %v", err)
	}
	if len(got) != 1 || got[0].ID != "cua-driver" {
		t.Fatalf("expected only cua-driver for empty profile, got %+v", got)
	}

	// Agent opting into custom-selected + legacy-srv receives all three without duplicates.
	got, err = a.resolveAgentMCPServers(ctx, []string{"cua-driver", "custom-selected", "legacy-srv"})
	if err != nil {
		t.Fatalf("resolveAgentMCPServers(selected): %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 resolved servers, got %+v", got)
	}

	// Switching cua-driver to "selected" hides it from Agents that did not opt in.
	if _, err := a.SetMCPServerAgentScope(ctx, "cua-driver", model.AgentScopeSelected); err != nil {
		t.Fatal(err)
	}
	got, err = a.resolveAgentMCPServers(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("expected 0 servers after switching to selected, got %+v", got)
	}
}
