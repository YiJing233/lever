package device

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentSandboxDeniesLeverSecretsAllowsSessionAssets(t *testing.T) {
	probe := ProbeSandbox()
	if !probe.Supported {
		t.Skipf("OS sandbox not supported on this host: %s", probe.Detail)
	}

	dataDir := t.TempDir()
	secretFile := filepath.Join(dataDir, "lever.db")
	if err := os.WriteFile(secretFile, []byte("TOP-SECRET-TOKEN"), 0o600); err != nil {
		t.Fatal(err)
	}
	sessionDir := filepath.Join(dataDir, "sessions", "sess-1")
	if err := os.MkdirAll(sessionDir, 0o700); err != nil {
		t.Fatal(err)
	}
	allowedFile := filepath.Join(sessionDir, "note.txt")
	if err := os.WriteFile(allowedFile, []byte("session-ok"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Reading Lever's secret file inside the sandbox must fail.
	denyCmd := exec.Command("/bin/cat", secretFile)
	cleanup, wrapped, err := WrapAgentCommand(denyCmd, AgentSandboxPolicy{
		Enabled:      true,
		LeverDataDir: dataDir,
		AllowPaths:   []string{sessionDir},
	})
	defer cleanup()
	if err != nil || !wrapped {
		t.Fatalf("WrapAgentCommand wrapped=%v err=%v", wrapped, err)
	}
	out, runErr := denyCmd.CombinedOutput()
	if runErr == nil || strings.Contains(string(out), "TOP-SECRET-TOKEN") {
		t.Fatalf("sandbox failed to deny secret read: err=%v out=%q", runErr, string(out))
	}

	// 2. Reading the explicitly allowed session assets directory must succeed.
	allowCmd := exec.Command("/bin/cat", allowedFile)
	cleanup2, wrapped2, err := WrapAgentCommand(allowCmd, AgentSandboxPolicy{
		Enabled:      true,
		LeverDataDir: dataDir,
		AllowPaths:   []string{sessionDir},
	})
	defer cleanup2()
	if err != nil || !wrapped2 {
		t.Fatalf("WrapAgentCommand(allow) wrapped=%v err=%v", wrapped2, err)
	}
	out2, err := allowCmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out2)) != "session-ok" {
		t.Fatalf("sandbox unexpectedly blocked allowed session file: err=%v out=%q", err, string(out2))
	}
}

func TestEgressProxyEnforcesConnectOrigins(t *testing.T) {
	allowedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, "allowed-ok")
	}))
	defer allowedSrv.Close()

	blockedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, "should-not-reach")
	}))
	defer blockedSrv.Close()

	proxy, err := StartEgressProxy([]string{allowedSrv.URL})
	if err != nil {
		t.Fatalf("StartEgressProxy: %v", err)
	}
	defer proxy.Close()

	proxyURL, err := url.Parse(proxy.ProxyURL())
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
	}

	// Allowed origin succeeds.
	resp, err := client.Get(allowedSrv.URL + "/ping")
	if err != nil {
		t.Fatalf("allowed origin request failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("allowed origin status = %d, want 200", resp.StatusCode)
	}

	// Disallowed origin gets 403 Forbidden.
	resp2, err := client.Get(blockedSrv.URL + "/exfil")
	if err != nil {
		t.Fatalf("blocked origin request error: %v", err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusForbidden {
		t.Fatalf("blocked origin status = %d, want 403", resp2.StatusCode)
	}

	// Unauthenticated request to proxy gets 407 Proxy Authentication Required.
	badProxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", proxy.Port()))
	unauthClient := &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(badProxyURL)},
	}
	resp3, err := unauthClient.Get(allowedSrv.URL + "/ping")
	if err != nil {
		t.Fatalf("unauth proxy request error: %v", err)
	}
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusProxyAuthRequired {
		t.Fatalf("unauth proxy status = %d, want 407", resp3.StatusCode)
	}
}
