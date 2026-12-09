package provider

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"lever/internal/model"
)

func TestProbeReadsNPMPackageVersionWithoutSpawning(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink layout test")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	binDir := filepath.Join(home, ".local", "bin")
	marker := filepath.Join(t.TempDir(), "spawned")

	// A poison node binary proves Probe never spawns node for official npm packages.
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	poisonNode := "#!/bin/sh\necho spawned > " + marker + "\nexit 99\n"
	if err := os.WriteFile(filepath.Join(binDir, "node"), []byte(poisonNode), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	cases := []struct {
		kind    string
		pkg     string
		entry   string
		version string
	}{
		{kind: "pi", pkg: "@earendil-works/pi-coding-agent", entry: "dist/cli.js", version: "0.80.10"},
		{kind: "claude", pkg: "@anthropic-ai/claude-code", entry: "cli.js", version: "2.1.50"},
		{kind: "codex", pkg: "@openai/codex", entry: "bin/codex.js", version: "0.144.6"},
	}

	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			pkgRoot := filepath.Join(home, "lib", "node_modules", filepath.FromSlash(tc.pkg))
			entry := filepath.Join(pkgRoot, filepath.FromSlash(tc.entry))
			if err := os.MkdirAll(filepath.Dir(entry), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(pkgRoot, "package.json"), []byte(`{"name":"`+tc.pkg+`","version":"`+tc.version+`"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(entry, []byte("#!/usr/bin/env node\nprocess.exit(99)\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(binDir, tc.kind)
			if err := os.Symlink(entry, link); err != nil {
				t.Fatal(err)
			}

			info := Probe(context.Background(), model.Provider{
				ID:      tc.kind,
				Type:    tc.kind,
				Command: link,
				Enabled: true,
			})
			if !info.Installed || info.Error != "" || info.Version != tc.version {
				t.Fatalf("Probe(%s) = %+v, want installed version %q with no error", tc.kind, info, tc.version)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("Probe(%s) unexpectedly spawned node", tc.kind)
			}
		})
	}
}

func TestProfileOutputAndUsageUseIsolatedTempDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script fixture test")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	realHome, _ := filepath.EvalSymlinks(home)
	realTmp, _ := filepath.EvalSymlinks(os.TempDir())

	t.Run("profileOutput runs in temp dir", func(t *testing.T) {
		script := filepath.Join(t.TempDir(), "fake-cli")
		if err := os.WriteFile(script, []byte("#!/bin/sh\npwd -P\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		out, err := profileOutput(context.Background(), model.Provider{Type: "claude", Enabled: true}, script, "--version")
		if err != nil {
			t.Fatalf("profileOutput failed: %v", err)
		}
		got := strings.TrimSpace(string(out))
		if got != realTmp {
			t.Fatalf("profileOutput cwd = %q, want %q", got, realTmp)
		}
	})

	t.Run("Usage runs in ephemeral temp dir not HOME", func(t *testing.T) {
		cwdFile := filepath.Join(t.TempDir(), "usage-cwd")
		script := filepath.Join(t.TempDir(), "agy")
		body := "#!/bin/sh\n" +
			"if [ \"$1\" = \"--version\" ]; then echo '1.5.24'; exit 0; fi\n" +
			"pwd -P > '" + cwdFile + "'\n" +
			"echo '{\"status\":\"SUCCESS\",\"command\":{\"name\":\"usage\",\"data\":{\"groups\":[]}}}'\n"
		if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
		_, err := Usage(context.Background(), model.Provider{
			ID:      "antigravity",
			Type:    "antigravity",
			Command: script,
			Enabled: true,
		})
		if err != nil {
			t.Fatalf("Usage failed: %v", err)
		}
		raw, err := os.ReadFile(cwdFile)
		if err != nil {
			t.Fatal(err)
		}
		got := strings.TrimSpace(string(raw))
		if got == realHome || strings.HasPrefix(got, realHome+string(os.PathSeparator)) {
			t.Fatalf("Usage unexpectedly ran inside HOME (%q)", got)
		}
		if !strings.HasPrefix(got, realTmp+string(os.PathSeparator)) || !strings.Contains(filepath.Base(got), "lever-usage-") {
			t.Fatalf("Usage cwd = %q, want ephemeral lever-usage-* dir under %q", got, realTmp)
		}
		if _, err := os.Stat(got); !os.IsNotExist(err) {
			t.Fatalf("Usage ephemeral temp dir %q was not cleaned up", got)
		}
	})
}
