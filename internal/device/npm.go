package device

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

type npmPackageMeta struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type resolvedNPMScript struct {
	scriptPath string
	pkgRoot    string
	pkgName    string
	pkgVersion string
}

type nvmVersion struct {
	dir     string
	name    string
	major   int
	minor   int
	patch   int
	pre     string
	isValid bool
}

func parseNVMVersion(dir string) nvmVersion {
	name := filepath.Base(filepath.Dir(dir))
	v := nvmVersion{dir: dir, name: name}
	raw := strings.TrimPrefix(name, "v")
	if raw == "" {
		return v
	}
	mainPart, pre, _ := strings.Cut(raw, "-")
	parts := strings.Split(mainPart, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return v
	}
	nums := [3]int{}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return v
		}
		nums[i] = n
	}
	v.major, v.minor, v.patch, v.pre, v.isValid = nums[0], nums[1], nums[2], pre, true
	return v
}

func compareNVMVersionsDesc(a, b nvmVersion) int {
	if a.isValid != b.isValid {
		if a.isValid {
			return -1
		}
		return 1
	}
	if a.isValid {
		if a.major != b.major {
			return b.major - a.major
		}
		if a.minor != b.minor {
			return b.minor - a.minor
		}
		if a.patch != b.patch {
			return b.patch - a.patch
		}
		if (a.pre == "") != (b.pre == "") {
			if a.pre == "" {
				return -1
			}
			return 1
		}
		if a.pre != b.pre {
			return strings.Compare(b.pre, a.pre)
		}
	}
	return strings.Compare(b.name, a.name)
}

func resolveNVMDefaultAlias(nvmRoot string) string {
	aliasDir := filepath.Join(nvmRoot, "alias")
	target := "default"
	for range 8 {
		target = strings.TrimSpace(target)
		if target == "" || target == "node" || target == "stable" || target == "system" {
			return ""
		}
		if target == "lts/*" {
			entries, err := os.ReadDir(filepath.Join(aliasDir, "lts"))
			if err != nil {
				return ""
			}
			var names []string
			for _, entry := range entries {
				if !entry.IsDir() && entry.Name() != "*" && !strings.HasPrefix(entry.Name(), ".") {
					names = append(names, entry.Name())
				}
			}
			if len(names) == 0 {
				return ""
			}
			slices.Sort(names)
			target = "lts/" + names[len(names)-1]
			continue
		}
		clean := filepath.Clean(filepath.FromSlash(target))
		if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return ""
		}
		data, err := os.ReadFile(filepath.Join(aliasDir, clean))
		if err != nil {
			return target
		}
		next := strings.TrimSpace(string(data))
		if next == "" || next == target {
			return target
		}
		target = next
	}
	return target
}

func matchesNVMVersionSpec(versionName, spec string) bool {
	want := strings.TrimPrefix(strings.TrimSpace(spec), "v")
	if want == "" {
		return false
	}
	got := strings.TrimPrefix(versionName, "v")
	return got == want || strings.HasPrefix(got, want+".")
}

// nvmBinDirs returns installed nvm Node bin directories ordered with the user's
// default alias first, followed by remaining versions from newest to oldest.
func nvmBinDirs(home string) []string {
	if home == "" {
		return nil
	}
	nvmRoot := filepath.Join(home, ".nvm")
	matches, _ := filepath.Glob(filepath.Join(nvmRoot, "versions", "node", "*", "bin"))
	if len(matches) == 0 {
		return nil
	}
	versions := make([]nvmVersion, 0, len(matches))
	for _, dir := range matches {
		versions = append(versions, parseNVMVersion(dir))
	}
	slices.SortFunc(versions, compareNVMVersionsDesc)

	if spec := resolveNVMDefaultAlias(nvmRoot); spec != "" {
		if idx := slices.IndexFunc(versions, func(v nvmVersion) bool {
			return matchesNVMVersionSpec(v.name, spec)
		}); idx > 0 {
			preferred := versions[idx]
			copy(versions[1:idx+1], versions[0:idx])
			versions[0] = preferred
		}
	}

	out := make([]string, len(versions))
	for i, v := range versions {
		out[i] = v.dir
	}
	return out
}

func dedupePaths(paths []string) []string {
	seen := make(map[string]struct{}, len(paths))
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if p == "" {
			continue
		}
		key := p
		if runtime.GOOS == "windows" {
			key = strings.ToLower(p)
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, p)
	}
	return out
}

func isExecutableFile(path, goos string) bool {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return false
	}
	if goos == "windows" {
		return true
	}
	return st.Mode()&0111 != 0
}

func readNPMPackageMeta(pkgRoot string) (npmPackageMeta, bool) {
	data, err := os.ReadFile(filepath.Join(pkgRoot, "package.json"))
	if err != nil {
		return npmPackageMeta{}, false
	}
	var meta npmPackageMeta
	if json.Unmarshal(data, &meta) != nil || strings.TrimSpace(meta.Name) == "" {
		return npmPackageMeta{}, false
	}
	meta.Name = strings.TrimSpace(meta.Name)
	meta.Version = strings.TrimSpace(meta.Version)
	return meta, true
}

func isJSScriptPath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".js", ".mjs", ".cjs":
		return true
	default:
		return false
	}
}

func readPNPMLauncherTarget(shimPath string) string {
	raw, err := os.ReadFile(shimPath)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if _, target, ok := strings.Cut(line, "PNPM_LAUNCHER_TARGET="); ok {
			candidate := strings.Trim(strings.TrimSpace(target), `"`)
			if candidate != "" && !filepath.IsAbs(candidate) {
				candidate = filepath.Join(filepath.Dir(shimPath), candidate)
			}
			if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
				return candidate
			}
		}
	}
	return ""
}

func resolveNPMScriptFromJS(jsPath string) (resolvedNPMScript, bool) {
	resolved, err := filepath.EvalSymlinks(jsPath)
	if err != nil || !isJSScriptPath(resolved) {
		return resolvedNPMScript{}, false
	}
	dir := filepath.Dir(resolved)
	for range 3 {
		if meta, ok := readNPMPackageMeta(dir); ok {
			return resolvedNPMScript{
				scriptPath: resolved,
				pkgRoot:    dir,
				pkgName:    meta.Name,
				pkgVersion: meta.Version,
			}, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return resolvedNPMScript{}, false
}

func resolveNPMScript(path string) (resolvedNPMScript, bool) {
	base := strings.ToLower(filepath.Base(path))
	if strings.HasSuffix(base, ".cmd") || strings.HasSuffix(base, ".bat") {
		if target := readPNPMLauncherTarget(path); target != "" {
			if resolved, ok := resolveNPMScriptFromJS(target); ok {
				return resolved, true
			}
		}
		var candidates []string
		switch base {
		case "codex.cmd":
			candidates = []string{"@openai/codex/bin/codex.js"}
		case "claude.cmd", "claude.bat":
			candidates = []string{"@anthropic-ai/claude-code/cli.js"}
		case "lark-cli.cmd":
			candidates = []string{"@larksuite/cli/scripts/run.js"}
		case "pi.cmd":
			candidates = []string{
				"@earendil-works/pi-coding-agent/dist/cli.js",
				"@mariozechner/pi-coding-agent/dist/cli.js",
			}
		}
		for _, rel := range candidates {
			candidate := filepath.Join(filepath.Dir(path), "node_modules", filepath.FromSlash(rel))
			if resolved, ok := resolveNPMScriptFromJS(candidate); ok {
				return resolved, true
			}
		}
		return resolvedNPMScript{}, false
	}
	return resolveNPMScriptFromJS(path)
}

func codexPlatformTarget(goos, goarch string) (targetTriple, platformPkg string, ok bool) {
	switch goos {
	case "darwin":
		switch goarch {
		case "arm64":
			return "aarch64-apple-darwin", "@openai/codex-darwin-arm64", true
		case "amd64":
			return "x86_64-apple-darwin", "@openai/codex-darwin-x64", true
		}
	case "linux":
		switch goarch {
		case "arm64":
			return "aarch64-unknown-linux-musl", "@openai/codex-linux-arm64", true
		case "amd64":
			return "x86_64-unknown-linux-musl", "@openai/codex-linux-x64", true
		}
	case "windows":
		switch goarch {
		case "amd64":
			return "x86_64-pc-windows-msvc", "@openai/codex-win32-x64", true
		case "arm64":
			return "aarch64-pc-windows-msvc", "@openai/codex-win32-arm64", true
		}
	}
	return "", "", false
}

func isPnpmOwnedCodexInstall(nodeModulesDir, codexPkgRoot string) bool {
	if _, err := os.Stat(filepath.Join(nodeModulesDir, ".modules.yaml")); err != nil {
		return false
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(nodeModulesDir, "@openai", "codex"))
	return err == nil && resolved == codexPkgRoot
}

func detectCodexPackageManagerEnv(entryPath, codexPkgRoot string) string {
	starts := []string{codexPkgRoot}
	if absEntry, err := filepath.Abs(entryPath); err == nil {
		if entryDir := filepath.Dir(absEntry); entryDir != codexPkgRoot {
			starts = append(starts, entryDir)
		}
	}
	for _, start := range starts {
		dir := start
		for {
			if isPnpmOwnedCodexInstall(filepath.Join(dir, "node_modules"), codexPkgRoot) {
				return "CODEX_MANAGED_BY_PNPM=1"
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	slashed := filepath.ToSlash(codexPkgRoot)
	if strings.Contains(slashed, "/.bun/install/global") {
		return "CODEX_MANAGED_BY_BUN=1"
	}
	return "CODEX_MANAGED_BY_NPM=1"
}

func codexVendorRoots(entryPath, pkgRoot, platformPkg string) []string {
	var roots []string
	seen := map[string]struct{}{}
	add := func(dir string) {
		if dir == "" {
			return
		}
		if _, ok := seen[dir]; ok {
			return
		}
		seen[dir] = struct{}{}
		roots = append(roots, dir)
	}
	platformRel := filepath.FromSlash(platformPkg)
	walk := func(start string) {
		dir := start
		for dir != "" {
			add(filepath.Join(dir, "node_modules", platformRel, "vendor"))
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	walk(pkgRoot)
	if absEntry, err := filepath.Abs(entryPath); err == nil {
		walk(filepath.Dir(absEntry))
	}
	add(filepath.Join(pkgRoot, "vendor"))
	return roots
}

// resolveNativeCodex unwraps the official @openai/codex npm JS launcher directly
// to its bundled native Rust binary so Codex does not need to spawn Node.js.
func resolveNativeCodex(entryPath string, npm resolvedNPMScript, goos, goarch string) (binary string, extraEnv []string, extraPathDir string, ok bool) {
	if npm.pkgName != "@openai/codex" || !strings.EqualFold(filepath.Base(npm.scriptPath), "codex.js") {
		return "", nil, "", false
	}
	targetTriple, platformPkg, supported := codexPlatformTarget(goos, goarch)
	if !supported {
		return "", nil, "", false
	}
	exeName := "codex"
	if goos == "windows" {
		exeName = "codex.exe"
	}
	envVars := []string{
		"CODEX_MANAGED_PACKAGE_ROOT=" + npm.pkgRoot,
		detectCodexPackageManagerEnv(entryPath, npm.pkgRoot),
	}
	for _, vendorRoot := range codexVendorRoots(entryPath, npm.pkgRoot, platformPkg) {
		modern := filepath.Join(vendorRoot, targetTriple, "bin", exeName)
		if isExecutableFile(modern, goos) {
			return modern, envVars, "", true
		}
		legacy := filepath.Join(vendorRoot, targetTriple, "codex", exeName)
		if isExecutableFile(legacy, goos) {
			pathDir := filepath.Join(vendorRoot, targetTriple, "path")
			if st, err := os.Stat(pathDir); err != nil || !st.IsDir() {
				pathDir = ""
			}
			return legacy, envVars, pathDir, true
		}
	}
	return "", nil, "", false
}

// resolveNativeLarkCLI unwraps @larksuite/cli/scripts/run.js directly to its
// bundled native lark-cli binary when not invoking the JS install wizard.
func resolveNativeLarkCLI(npm resolvedNPMScript, args []string, goos string) (string, bool) {
	if npm.pkgName != "@larksuite/cli" || !strings.EqualFold(filepath.Base(npm.scriptPath), "run.js") {
		return "", false
	}
	if len(args) > 0 && args[0] == "install" {
		return "", false
	}
	exeName := "lark-cli"
	if goos == "windows" {
		exeName = "lark-cli.exe"
	}
	bin := filepath.Join(npm.pkgRoot, "bin", exeName)
	if goos == "windows" {
		if _, err := os.Stat(bin + ".old"); err == nil {
			return "", false
		}
	}
	if isExecutableFile(bin, goos) {
		return bin, true
	}
	return "", false
}

// NPMPackageVersion reads the package.json version for an official npm-installed
// CLI entrypoint without spawning Node.js, after verifying its runtime is available.
func NPMPackageVersion(path string, expectedNames ...string) (string, bool) {
	npm, ok := resolveNPMScript(path)
	if !ok || npm.pkgVersion == "" || !slices.Contains(expectedNames, npm.pkgName) {
		return "", false
	}
	if npm.pkgName == "@openai/codex" {
		if _, _, _, nativeOK := resolveNativeCodex(path, npm, runtime.GOOS, runtime.GOARCH); nativeOK {
			return npm.pkgVersion, true
		}
	}
	if _, err := Executable("node"); err != nil {
		return "", false
	}
	return npm.pkgVersion, true
}

func applyExtraEnv(env, extra []string, dropKeys []string, prependPath string) []string {
	out := make([]string, 0, len(env)+len(extra))
	for _, entry := range env {
		key, val, ok := strings.Cut(entry, "=")
		if !ok {
			out = append(out, entry)
			continue
		}
		if slices.ContainsFunc(dropKeys, func(drop string) bool { return strings.EqualFold(key, drop) }) {
			continue
		}
		if prependPath != "" && strings.EqualFold(key, "PATH") {
			out = append(out, key+"="+prependPath+string(os.PathListSeparator)+val)
			prependPath = ""
			continue
		}
		out = append(out, entry)
	}
	if prependPath != "" {
		out = append(out, "PATH="+prependPath)
	}
	return append(out, extra...)
}
