package device

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func writeTestExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestNVMBinDirsSemverOrderAndDefaultAlias(t *testing.T) {
	home := t.TempDir()
	versions := []string{"v9.11.2", "v18.19.0", "v22.14.0", "v24.2.0"}
	for _, v := range versions {
		if err := os.MkdirAll(filepath.Join(home, ".nvm", "versions", "node", v, "bin"), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	got := nvmBinDirs(home)
	wantDesc := []string{
		filepath.Join(home, ".nvm", "versions", "node", "v24.2.0", "bin"),
		filepath.Join(home, ".nvm", "versions", "node", "v22.14.0", "bin"),
		filepath.Join(home, ".nvm", "versions", "node", "v18.19.0", "bin"),
		filepath.Join(home, ".nvm", "versions", "node", "v9.11.2", "bin"),
	}
	if !slices.Equal(got, wantDesc) {
		t.Fatalf("nvmBinDirs without default alias = %v, want %v", got, wantDesc)
	}

	aliasDir := filepath.Join(home, ".nvm", "alias")
	if err := os.MkdirAll(filepath.Join(aliasDir, "lts"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(aliasDir, "default"), []byte("lts/*\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(aliasDir, "lts", "hydrogen"), []byte("v18.19.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(aliasDir, "lts", "jod"), []byte("22\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got = nvmBinDirs(home)
	if len(got) != 4 || got[0] != wantDesc[1] || got[1] != wantDesc[0] {
		t.Fatalf("nvmBinDirs with lts/* -> 22 default = %v, want v22.14.0 first then v24.2.0", got)
	}
}

func TestCommandUnwrapsOfficialNPMCodexToNativeBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink layout test")
	}
	triple, platformPkg, ok := codexPlatformTarget(runtime.GOOS, runtime.GOARCH)
	if !ok {
		t.Skipf("unsupported test platform %s/%s", runtime.GOOS, runtime.GOARCH)
	}

	t.Run("modern nested platform package", func(t *testing.T) {
		root := t.TempDir()
		pkgRoot := filepath.Join(root, "lib", "node_modules", "@openai", "codex")
		writeTestExecutable(t, filepath.Join(pkgRoot, "package.json"), `{"name":"@openai/codex","version":"0.144.6"}`)
		script := filepath.Join(pkgRoot, "bin", "codex.js")
		writeTestExecutable(t, script, "#!/usr/bin/env node\n")
		nativeBin := filepath.Join(pkgRoot, "node_modules", filepath.FromSlash(platformPkg), "vendor", triple, "bin", "codex")
		writeTestExecutable(t, nativeBin, "native")

		symlink := filepath.Join(root, "bin", "codex")
		if err := os.MkdirAll(filepath.Dir(symlink), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(script, symlink); err != nil {
			t.Fatal(err)
		}

		cmd := Command(symlink, "app-server")
		realNative, _ := filepath.EvalSymlinks(nativeBin)
		realPkgRoot, _ := filepath.EvalSymlinks(pkgRoot)
		if cmd.Path != realNative {
			t.Fatalf("Command path = %q, want native binary %q", cmd.Path, realNative)
		}
		if !slices.Equal(cmd.Args[1:], []string{"app-server"}) {
			t.Fatalf("Command args = %v, want [app-server]", cmd.Args[1:])
		}
		if !slices.Contains(cmd.Env, "CODEX_MANAGED_PACKAGE_ROOT="+realPkgRoot) {
			t.Fatalf("missing CODEX_MANAGED_PACKAGE_ROOT=%s in env", realPkgRoot)
		}
		if !slices.Contains(cmd.Env, "CODEX_MANAGED_BY_NPM=1") {
			t.Fatalf("missing CODEX_MANAGED_BY_NPM=1 in env")
		}
	})

	t.Run("hoisted sibling platform package", func(t *testing.T) {
		root := t.TempDir()
		nm := filepath.Join(root, "lib", "node_modules")
		pkgRoot := filepath.Join(nm, "@openai", "codex")
		writeTestExecutable(t, filepath.Join(pkgRoot, "package.json"), `{"name":"@openai/codex","version":"0.144.6"}`)
		script := filepath.Join(pkgRoot, "bin", "codex.js")
		writeTestExecutable(t, script, "#!/usr/bin/env node\n")
		nativeBin := filepath.Join(nm, filepath.FromSlash(platformPkg), "vendor", triple, "bin", "codex")
		writeTestExecutable(t, nativeBin, "native")

		symlink := filepath.Join(root, "bin", "codex")
		if err := os.MkdirAll(filepath.Dir(symlink), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(script, symlink); err != nil {
			t.Fatal(err)
		}

		cmd := Command(symlink, "--version")
		realNative, _ := filepath.EvalSymlinks(nativeBin)
		if cmd.Path != realNative {
			t.Fatalf("Command path = %q, want hoisted native binary %q", cmd.Path, realNative)
		}
	})

	t.Run("legacy vendor layout prepends bundled path", func(t *testing.T) {
		root := t.TempDir()
		pkgRoot := filepath.Join(root, "lib", "node_modules", "@openai", "codex")
		writeTestExecutable(t, filepath.Join(pkgRoot, "package.json"), `{"name":"@openai/codex","version":"0.100.0"}`)
		script := filepath.Join(pkgRoot, "bin", "codex.js")
		writeTestExecutable(t, script, "#!/usr/bin/env node\n")
		nativeBin := filepath.Join(pkgRoot, "vendor", triple, "codex", "codex")
		writeTestExecutable(t, nativeBin, "native")
		extraPathDir := filepath.Join(pkgRoot, "vendor", triple, "path")
		if err := os.MkdirAll(extraPathDir, 0o700); err != nil {
			t.Fatal(err)
		}

		cmd := Command(script, "--version")
		realNative, _ := filepath.EvalSymlinks(nativeBin)
		realExtraPath, _ := filepath.EvalSymlinks(extraPathDir)
		if cmd.Path != realNative {
			t.Fatalf("Command path = %q, want legacy native binary %q", cmd.Path, realNative)
		}
		var gotPath string
		for _, e := range cmd.Env {
			if v, ok := strings.CutPrefix(e, "PATH="); ok {
				gotPath = v
				break
			}
		}
		if !strings.HasPrefix(gotPath, realExtraPath+string(os.PathListSeparator)) {
			t.Fatalf("expected legacy vendor path %q prepended to PATH, got %q", realExtraPath, gotPath)
		}
	})

	t.Run("custom shell wrapper is never bypassed", func(t *testing.T) {
		root := t.TempDir()
		wrapper := filepath.Join(root, "codex")
		writeTestExecutable(t, wrapper, "#!/bin/sh\nexec /bin/echo custom\n")

		cmd := Command(wrapper, "--version")
		if cmd.Path != wrapper {
			t.Fatalf("custom shell wrapper was bypassed: got %q, want %q", cmd.Path, wrapper)
		}
	})
}

func TestCommandUnwrapsLarkCLIToNativeBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink layout test")
	}
	root := t.TempDir()
	pkgRoot := filepath.Join(root, "lib", "node_modules", "@larksuite", "cli")
	writeTestExecutable(t, filepath.Join(pkgRoot, "package.json"), `{"name":"@larksuite/cli","version":"1.2.3"}`)
	script := filepath.Join(pkgRoot, "scripts", "run.js")
	writeTestExecutable(t, script, "#!/usr/bin/env node\n")
	nativeBin := filepath.Join(pkgRoot, "bin", "lark-cli")
	writeTestExecutable(t, nativeBin, "native")

	symlink := filepath.Join(root, "bin", "lark-cli")
	if err := os.MkdirAll(filepath.Dir(symlink), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(script, symlink); err != nil {
		t.Fatal(err)
	}

	realNative, _ := filepath.EvalSymlinks(nativeBin)
	if cmd := Command(symlink, "task", "list"); cmd.Path != realNative {
		t.Fatalf("lark-cli Command path = %q, want %q", cmd.Path, realNative)
	}
	if cmd := Command(symlink, "install"); cmd.Path != symlink {
		t.Fatalf("lark-cli install should stay on JS wrapper %q, got %q", symlink, cmd.Path)
	}
}

func TestNPMPackageVersionReadsWithoutSpawning(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink layout test")
	}
	triple, platformPkg, ok := codexPlatformTarget(runtime.GOOS, runtime.GOARCH)
	if !ok {
		t.Skipf("unsupported test platform %s/%s", runtime.GOOS, runtime.GOARCH)
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	nodeBinDir := filepath.Join(home, ".local", "bin")
	writeTestExecutable(t, filepath.Join(nodeBinDir, "node"), "#!/bin/sh\nexit 1\n")
	t.Setenv("PATH", nodeBinDir)

	// Pi npm package.
	piRoot := filepath.Join(home, "npm", "@earendil-works", "pi-coding-agent")
	writeTestExecutable(t, filepath.Join(piRoot, "package.json"), `{"name":"@earendil-works/pi-coding-agent","version":"0.80.10"}`)
	piScript := filepath.Join(piRoot, "dist", "cli.js")
	writeTestExecutable(t, piScript, "#!/usr/bin/env node\nprocess.exit(1)\n")
	piLink := filepath.Join(nodeBinDir, "pi")
	if err := os.Symlink(piScript, piLink); err != nil {
		t.Fatal(err)
	}
	if ver, ok := NPMPackageVersion(piLink, "@earendil-works/pi-coding-agent", "@mariozechner/pi-coding-agent"); !ok || ver != "0.80.10" {
		t.Fatalf("NPMPackageVersion(pi) = (%q, %v), want (0.80.10, true)", ver, ok)
	}
	if _, ok := NPMPackageVersion(piLink, "@openai/codex"); ok {
		t.Fatal("NPMPackageVersion matched wrong package name")
	}

	// Codex npm package with native binary works even if node is absent.
	codexRoot := filepath.Join(home, "npm", "@openai", "codex")
	writeTestExecutable(t, filepath.Join(codexRoot, "package.json"), `{"name":"@openai/codex","version":"0.144.6"}`)
	codexScript := filepath.Join(codexRoot, "bin", "codex.js")
	writeTestExecutable(t, codexScript, "#!/usr/bin/env node\nprocess.exit(1)\n")
	writeTestExecutable(t, filepath.Join(codexRoot, "node_modules", filepath.FromSlash(platformPkg), "vendor", triple, "bin", "codex"), "native")
	codexLink := filepath.Join(nodeBinDir, "codex")
	if err := os.Symlink(codexScript, codexLink); err != nil {
		t.Fatal(err)
	}
	if ver, ok := NPMPackageVersion(codexLink, "@openai/codex"); !ok || ver != "0.144.6" {
		t.Fatalf("NPMPackageVersion(codex) = (%q, %v), want (0.144.6, true)", ver, ok)
	}
}
