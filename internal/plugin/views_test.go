package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"lever/internal/model"
	"lever/internal/workspace"
)

func TestSanitizeMonochromeSVG(t *testing.T) {
	t.Run("rewrites colored shapes to currentColor and strips comments", func(t *testing.T) {
		raw := `<!-- comment --><svg xmlns="http://www.w3.org/2000/svg" width="32" height="32" viewBox="0 0 24 24" fill="#ff0000" stroke="blue"><path d="M4 4h16v16H4z" fill="red" stroke="none"/></svg>`
		got, err := SanitizeMonochromeSVG([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got, "#ff0000") || strings.Contains(got, "blue") || strings.Contains(got, `"red"`) || strings.Contains(got, "comment") {
			t.Fatalf("unsanitized attributes remained: %s", got)
		}
		if !strings.Contains(got, `fill="currentColor"`) || !strings.Contains(got, `stroke="currentColor"`) || !strings.Contains(got, `viewBox="0 0 24 24"`) {
			t.Fatalf("expected monochrome currentColor svg, got: %s", got)
		}
	})

	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"script tag", `<svg viewBox="0 0 24 24"><script>alert(1)</script></svg>`},
		{"foreignObject", `<svg viewBox="0 0 24 24"><foreignObject></foreignObject></svg>`},
		{"url fill", `<svg viewBox="0 0 24 24"><path d="M0 0" fill="url(#x)"/></svg>`},
		{"text node", `<svg viewBox="0 0 24 24">hello</svg>`},
		{"non svg root", `<div/>`},
	} {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			if _, err := SanitizeMonochromeSVG([]byte(tc.raw)); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestValidateViewsManifest(t *testing.T) {
	valid := model.PluginManifest{
		ManifestVersion: 1,
		ID:              "example.views",
		Name:            "Example Views",
		Version:         "1.0.0",
		Contributes: model.PluginContributions{
			Views: []model.ViewContribution{
				{
					ID:             "desk",
					Title:          "Research Desk",
					Surface:        ViewSurfacePrimary,
					Icon:           "book-open",
					Entry:          "ui/index.html",
					Backend:        &model.ViewBackend{Driver: ViewBackendActionDriver, Command: "bin/handler"},
					Permissions:    []string{"storage:plugin", "agents:read", "chat:compose"},
					ConnectOrigins: []string{"https://api.example.com", "http://127.0.0.1:8080"},
				},
			},
		},
	}
	if err := Validate(valid); err != nil {
		t.Fatalf("valid view manifest rejected: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*model.PluginManifest)
	}{
		{"bad surface", func(m *model.PluginManifest) { m.Contributes.Views[0].Surface = "floating" }},
		{"non html entry", func(m *model.PluginManifest) { m.Contributes.Views[0].Entry = "ui/app.js" }},
		{"escaping entry", func(m *model.PluginManifest) { m.Contributes.Views[0].Entry = "../outside.html" }},
		{"bad backend driver", func(m *model.PluginManifest) { m.Contributes.Views[0].Backend.Driver = "http" }},
		{"unknown permission", func(m *model.PluginManifest) { m.Contributes.Views[0].Permissions = []string{"shell:exec"} }},
		{"duplicate permission", func(m *model.PluginManifest) {
			m.Contributes.Views[0].Permissions = []string{"agents:read", "agents:read"}
		}},
		{"wildcard origin", func(m *model.PluginManifest) { m.Contributes.Views[0].ConnectOrigins = []string{"https://*.example.com"} }},
		{"origin with path", func(m *model.PluginManifest) {
			m.Contributes.Views[0].ConnectOrigins = []string{"https://api.example.com/v1"}
		}},
		{"bad icon name", func(m *model.PluginManifest) { m.Contributes.Views[0].Icon = "Bad Icon!" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := valid
			view := valid.Contributes.Views[0]
			if view.Backend != nil {
				b := *view.Backend
				view.Backend = &b
			}
			m.Contributes.Views = []model.ViewContribution{view}
			tc.mutate(&m)
			if err := Validate(m); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestStdioViewActionInvoke(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script test")
	}
	dir, err := workspace.Canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0700); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(binDir, "handler")
	src := `#!/bin/sh
input="$(cat)"
case "$input" in
  *'"action":"echo"'*)
    printf '{"data":{"received":%s,"dataDir":"%s"}}\n' "$input" "$LEVER_PLUGIN_DATA_DIR"
    ;;
  *'"action":"fail"'*)
    printf '{"error":{"code":"bad_input","message":"missing query","status":400}}\n'
    ;;
  *'"action":"sleep"'*)
    sleep 5
    printf '{"data":{}}\n'
    ;;
esac
`
	if err := os.WriteFile(script, []byte(src), 0700); err != nil {
		t.Fatal(err)
	}

	runner := StdioViewAction{
		Directory: dir,
		PluginID:  "example.views",
		InstallID: "inst_1",
		ViewID:    "desk",
		Command:   "bin/handler",
		DataDir:   filepath.Join(dir, "data"),
		CacheDir:  filepath.Join(dir, "cache"),
	}
	res, err := runner.Invoke(context.Background(), "echo", model.PluginViewActionRequest{
		Params:  json.RawMessage(`{"q":"lever"}`),
		Context: &model.PluginViewContext{Surface: "primary"},
	})
	if err != nil {
		t.Fatalf("echo failed: %v", err)
	}
	var payload struct {
		Received struct {
			Action string          `json:"action"`
			Params json.RawMessage `json:"params"`
		} `json:"received"`
		DataDir string `json:"dataDir"`
	}
	if err := json.Unmarshal(res.Data, &payload); err != nil {
		t.Fatalf("decode response: %v (%s)", err, string(res.Data))
	}
	if payload.Received.Action != "echo" || payload.DataDir != runner.DataDir {
		t.Fatalf("unexpected payload: %+v", payload)
	}

	_, err = runner.Invoke(context.Background(), "fail", model.PluginViewActionRequest{})
	var actErr *ViewActionError
	if err == nil || !strings.Contains(err.Error(), "missing query") {
		t.Fatalf("expected structured error, got %v", err)
	}
	if ok := func() bool {
		e, ok := err.(*ViewActionError)
		if ok {
			actErr = e
		}
		return ok
	}(); !ok || actErr.Status != 400 || actErr.Code != "bad_input" {
		t.Fatalf("unexpected error metadata: %+v", actErr)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := runner.Invoke(ctx, "sleep", model.PluginViewActionRequest{}); err == nil {
		t.Fatal("expected timeout error")
	}
}

func TestExampleWorkbenchDeskPlugin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("python3 executable script test")
	}
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("failed to locate test file")
	}
	dir, err := workspace.Canonical(filepath.Join(filepath.Dir(file), "..", "..", "examples", "plugins", "workbench-desk"))
	if err != nil {
		t.Fatal(err)
	}
	manifest, _, err := ReadPackage(dir)
	if err != nil {
		t.Fatalf("ReadPackage(%s): %v", dir, err)
	}
	if err := Validate(manifest); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if len(manifest.Contributes.Views) == 0 || manifest.Contributes.Views[0].Backend == nil {
		t.Fatalf("expected view with backend in workbench-desk manifest: %+v", manifest.Contributes.Views)
	}

	runner := StdioViewAction{
		Directory: dir,
		PluginID:  manifest.ID,
		InstallID: "inst_example",
		ViewID:    manifest.Contributes.Views[0].ID,
		Command:   manifest.Contributes.Views[0].Backend.Command,
		DataDir:   t.TempDir(),
		CacheDir:  t.TempDir(),
	}
	res, err := runner.Invoke(context.Background(), "echo", model.PluginViewActionRequest{
		Params: json.RawMessage(`{"ok":true}`),
	})
	if err != nil {
		t.Fatalf("echo failed: %v", err)
	}
	var echoResp struct {
		Params struct {
			OK bool `json:"ok"`
		} `json:"params"`
	}
	if err := json.Unmarshal(res.Data, &echoResp); err != nil || !echoResp.Params.OK {
		t.Fatalf("unexpected echo response: %s (%v)", string(res.Data), err)
	}

	_, err = runner.Invoke(context.Background(), "unknown_action_probe", model.PluginViewActionRequest{})
	var actErr *ViewActionError
	if !errors.As(err, &actErr) || actErr.Code != "unknown_action" || actErr.Status != 400 {
		t.Fatalf("expected unknown_action 400 ViewActionError, got %v", err)
	}

	cmd := exec.CommandContext(context.Background(), filepath.Join(dir, "bin", "handler"))
	cmd.Stdin = strings.NewReader("{bad json")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("handler should return structured error on invalid JSON, got exit err: %v", err)
	}
	var badResp struct {
		Error struct {
			Code   string `json:"code"`
			Status int    `json:"status"`
		} `json:"error"`
	}
	if err := json.Unmarshal(out, &badResp); err != nil || badResp.Error.Code != "invalid_json" || badResp.Error.Status != 400 {
		t.Fatalf("unexpected invalid JSON response: %s (%v)", string(out), err)
	}
}
