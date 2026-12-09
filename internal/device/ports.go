package device

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"lever/internal/model"
)

var (
	htmlTitleRE  = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	noisyDaemons = map[string]bool{
		"mdnsresponder":   true,
		"controlce":       true,
		"controlcenter":   true,
		"rapportd":        true,
		"airplayxpchelpe": true,
		"sharingd":        true,
		"systemd-resolve": true,
		"cupsd":           true,
	}
)

// isIgnoredPortProcess reports whether a listening socket belongs to a noisy
// system daemon or an internal AI provider runtime rather than a user dev server.
// Dev servers spawned by an agent run under their own executables (node, python,
// go, etc.) and remain discoverable.
func isIgnoredPortProcess(process string) bool {
	name := strings.ToLower(strings.TrimSpace(process))
	if name == "" {
		return false
	}
	if noisyDaemons[name] {
		return true
	}
	base := strings.TrimSuffix(name, ".exe")
	switch base {
	case "agy", "antigravity", "claude", "codex", "dsh", "traex":
		return true
	}
	return strings.HasPrefix(base, "agy_acp_server") || strings.HasPrefix(base, "localharness_ex")
}

// DiscoverPorts enumerates locally listening TCP dev-server ports, merges
// launch.json configurations and explicitly exposed ports, and probes HTTP
// responsiveness and page titles in parallel.
func DiscoverPorts(ctx context.Context, excludePorts []int, exposedPorts []int, workspaceDirs []string) []model.DiscoveredPort {
	excluded := make(map[int]bool, len(excludePorts))
	for _, p := range excludePorts {
		if p > 0 {
			excluded[p] = true
		}
	}
	exposedSet := make(map[int]bool, len(exposedPorts))
	for _, p := range exposedPorts {
		if p >= 1 && p <= 65535 {
			exposedSet[p] = true
		}
	}

	byPort := map[int]model.DiscoveredPort{}

	// 1. Listening sockets from OS.
	for _, item := range listListeningPorts(ctx) {
		if item.Port < 1 || item.Port > 65535 || excluded[item.Port] {
			continue
		}
		if isIgnoredPortProcess(item.Process) && !exposedSet[item.Port] {
			continue
		}
		if _, exists := byPort[item.Port]; !exists {
			item.URL = fmt.Sprintf("http://127.0.0.1:%d", item.Port)
			item.Exposed = exposedSet[item.Port]
			item.Source = "listening"
			byPort[item.Port] = item
		}
	}

	// 2. Declared ports from .claude/launch.json and .lever/launch.json.
	for _, item := range readLaunchConfigPorts(workspaceDirs) {
		if item.Port < 1 || item.Port > 65535 || excluded[item.Port] {
			continue
		}
		if existing, ok := byPort[item.Port]; ok {
			if existing.Title == "" && item.Title != "" {
				existing.Title = item.Title
			}
			byPort[item.Port] = existing
		} else {
			item.URL = fmt.Sprintf("http://127.0.0.1:%d", item.Port)
			item.Exposed = exposedSet[item.Port]
			item.Source = "launch"
			byPort[item.Port] = item
		}
	}

	// 3. Explicitly exposed ports (always included even if non-HTTP, e.g. SSH/DB).
	for port := range exposedSet {
		if excluded[port] {
			continue
		}
		if existing, ok := byPort[port]; ok {
			existing.Exposed = true
			byPort[port] = existing
		} else {
			byPort[port] = model.DiscoveredPort{
				Port:    port,
				URL:     fmt.Sprintf("http://127.0.0.1:%d", port),
				Exposed: true,
				Source:  "exposed",
			}
		}
	}

	// Probe HTTP status + title concurrently with a tight bound.
	ports := make([]int, 0, len(byPort))
	for p := range byPort {
		ports = append(ports, p)
	}
	sort.Ints(ports)

	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, port := range ports {
		wg.Add(1)
		go func(p int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			probe := ProbeHTTPPort(ctx, p)
			mu.Lock()
			entry := byPort[p]
			entry.HTTP = probe.HTTP
			if probe.Title != "" {
				entry.Title = probe.Title
			}
			if probe.URL != "" {
				entry.URL = probe.URL
			}
			byPort[p] = entry
			mu.Unlock()
		}(port)
	}
	wg.Wait()

	out := make([]model.DiscoveredPort, 0, len(ports))
	for _, p := range ports {
		entry := byPort[p]
		// For auto-discovered listening/launch ports (not explicitly exposed),
		// keep HTTP dev servers so system non-HTTP daemons stay out of the UI.
		if !entry.Exposed && !entry.HTTP && entry.Source != "launch" {
			continue
		}
		out = append(out, entry)
	}
	return out
}

// ProbeHTTPPort sends a fast loopback HTTP GET to check whether a port serves HTTP
// and extracts an HTML <title> when present.
func ProbeHTTPPort(ctx context.Context, port int) model.DiscoveredPort {
	res := model.DiscoveredPort{
		Port:   port,
		URL:    fmt.Sprintf("http://127.0.0.1:%d", port),
		Source: "probe",
	}
	if port < 1 || port > 65535 {
		return res
	}
	pCtx, cancel := context.WithTimeout(ctx, 650*time.Millisecond)
	defer cancel()
	client := &http.Client{
		Timeout: 650 * time.Millisecond,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(pCtx, http.MethodGet, res.URL+"/", nil)
	if err != nil {
		return res
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	resp, err := client.Do(req)
	if err != nil {
		return res
	}
	defer resp.Body.Close()
	res.HTTP = true
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if ct == "" || strings.Contains(ct, "html") {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
		if m := htmlTitleRE.FindSubmatch(body); len(m) == 2 {
			title := strings.Join(strings.Fields(string(m[1])), " ")
			if len([]rune(title)) > 80 {
				title = string([]rune(title)[:80]) + "…"
			}
			res.Title = title
		}
	}
	return res
}

func listListeningPorts(ctx context.Context) []model.DiscoveredPort {
	switch runtime.GOOS {
	case "darwin":
		return listListeningPortsLsof(ctx)
	case "linux":
		if ports := listListeningPortsProc(); len(ports) > 0 {
			return ports
		}
		return listListeningPortsLsof(ctx)
	default:
		return nil
	}
}

func listListeningPortsLsof(ctx context.Context) []model.DiscoveredPort {
	cCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(cCtx, "lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-Fpcn")
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return nil
	}
	return parseListeningPortsLsof(out, os.Getpid())
}

func parseListeningPortsLsof(out []byte, selfPID int) []model.DiscoveredPort {
	var results []model.DiscoveredPort
	seen := map[int]bool{}
	var curPID int
	var curProc string
	scanner := bufio.NewScanner(bytes.NewReader(out))
	for scanner.Scan() {
		line := scanner.Text()
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			curPID, _ = strconv.Atoi(line[1:])
		case 'c':
			curProc = strings.TrimSpace(line[1:])
		case 'n':
			addr := strings.TrimSpace(line[1:])
			// Strip optional " (LISTEN)" suffix if present.
			if idx := strings.IndexByte(addr, ' '); idx > 0 {
				addr = addr[:idx]
			}
			colon := strings.LastIndexByte(addr, ':')
			if colon < 0 {
				continue
			}
			host := addr[:colon]
			port, err := strconv.Atoi(addr[colon+1:])
			if err != nil || port < 1 || port > 65535 {
				continue
			}
			// Keep loopback or wildcard listeners reachable via 127.0.0.1.
			if host != "*" && host != "127.0.0.1" && host != "[::1]" && host != "[::]" && host != "localhost" && host != "0.0.0.0" {
				continue
			}
			if selfPID > 0 && curPID == selfPID {
				continue
			}
			if seen[port] {
				continue
			}
			seen[port] = true
			results = append(results, model.DiscoveredPort{
				Port:    port,
				PID:     curPID,
				Process: curProc,
				Address: addr,
			})
		}
	}
	return results
}

type procSocketOwner struct {
	pid     int
	process string
}

func listListeningPortsProc() []model.DiscoveredPort {
	return listListeningPortsProcFrom("/proc", os.Getpid())
}

func listListeningPortsProcFrom(procRoot string, selfPID int) []model.DiscoveredPort {
	type rawEntry struct {
		port  int
		inode string
	}
	var raw []rawEntry
	wantedInodes := map[string]struct{}{}
	for _, name := range []string{"net/tcp", "net/tcp6"} {
		data, err := os.ReadFile(filepath.Join(procRoot, filepath.FromSlash(name)))
		if err != nil {
			continue
		}
		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			if i == 0 {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) < 4 || fields[3] != "0A" { // 0A == TCP_LISTEN
				continue
			}
			parts := strings.Split(fields[1], ":")
			if len(parts) != 2 {
				continue
			}
			port64, err := strconv.ParseInt(parts[1], 16, 32)
			if err != nil || port64 < 1 || port64 > 65535 {
				continue
			}
			var inode string
			if len(fields) >= 10 && fields[9] != "" && fields[9] != "0" {
				inode = fields[9]
				wantedInodes[inode] = struct{}{}
			}
			raw = append(raw, rawEntry{port: int(port64), inode: inode})
		}
	}
	if len(raw) == 0 {
		return nil
	}
	owners := resolveProcSocketOwners(procRoot, wantedInodes)
	var results []model.DiscoveredPort
	seen := map[int]bool{}
	for _, entry := range raw {
		var owner procSocketOwner
		if entry.inode != "" {
			owner = owners[entry.inode]
		}
		if selfPID > 0 && owner.pid == selfPID {
			continue
		}
		if seen[entry.port] {
			continue
		}
		seen[entry.port] = true
		results = append(results, model.DiscoveredPort{
			Port:    entry.port,
			PID:     owner.pid,
			Process: owner.process,
			Address: fmt.Sprintf("127.0.0.1:%d", entry.port),
		})
	}
	return results
}

func resolveProcSocketOwners(procRoot string, wantedInodes map[string]struct{}) map[string]procSocketOwner {
	owners := make(map[string]procSocketOwner, len(wantedInodes))
	if len(wantedInodes) == 0 {
		return owners
	}
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return owners
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		fdDir := filepath.Join(procRoot, entry.Name(), "fd")
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		var procName string
		procLoaded := false
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if err != nil {
				continue
			}
			inode, ok := strings.CutPrefix(target, "socket:[")
			if !ok {
				continue
			}
			inode, ok = strings.CutSuffix(inode, "]")
			if !ok {
				continue
			}
			if _, wanted := wantedInodes[inode]; !wanted {
				continue
			}
			if _, exists := owners[inode]; exists {
				continue
			}
			if !procLoaded {
				if rawComm, err := os.ReadFile(filepath.Join(procRoot, entry.Name(), "comm")); err == nil {
					procName = strings.TrimSpace(string(rawComm))
				}
				procLoaded = true
			}
			owners[inode] = procSocketOwner{pid: pid, process: procName}
			if len(owners) == len(wantedInodes) {
				return owners
			}
		}
	}
	return owners
}

const (
	maxLaunchFileBytes    = 256 << 10
	maxLaunchConfigs      = 32
	maxLaunchNameRunes    = 80
	maxLaunchCommandBytes = 4096
)

var (
	launchEnvKeyRE    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	posixSafeTokenRE  = regexp.MustCompile(`^[A-Za-z0-9_./:@=+-]+$`)
	launchConfigPaths = []string{".lever/launch.json", ".claude/launch.json"}
)

type rawLaunchEntry struct {
	Name              string            `json:"name"`
	RuntimeExecutable string            `json:"runtimeExecutable"`
	RuntimeArgs       []string          `json:"runtimeArgs"`
	Command           string            `json:"command"`
	Cwd               string            `json:"cwd"`
	Port              int               `json:"port"`
	Env               map[string]string `json:"env"`
}

func parseLaunchFile(full string) []rawLaunchEntry {
	f, err := os.Open(full)
	if err != nil {
		return nil
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxLaunchFileBytes+1))
	if err != nil || len(raw) > maxLaunchFileBytes {
		return nil
	}
	var cfg struct {
		Configurations []rawLaunchEntry `json:"configurations"`
	}
	if json.Unmarshal(raw, &cfg) != nil {
		return nil
	}
	return cfg.Configurations
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func canonicalDir(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return filepath.Clean(dir)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return abs
}

func isWithinDir(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func resolveLaunchCwd(rootDir, rawCwd string) (string, bool) {
	base := canonicalDir(rootDir)
	if base == "" {
		return "", false
	}
	cwd := strings.TrimSpace(rawCwd)
	if hasControlChar(cwd) {
		return "", false
	}
	cwd = strings.TrimPrefix(cwd, "${workspaceFolder}")
	cwd = strings.TrimLeft(cwd, `/\`)
	if cwd == "" || cwd == "." {
		return base, true
	}
	if filepath.IsAbs(cwd) {
		return "", false
	}
	joined := filepath.Clean(filepath.Join(base, cwd))
	if !isWithinDir(base, joined) {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(joined)
	if err != nil {
		return "", false
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() || !isWithinDir(base, resolved) {
		return "", false
	}
	return resolved, true
}

func quotePOSIX(s string) string {
	if s != "" && posixSafeTokenRE.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func quotePowerShell(s string) string {
	if s != "" && posixSafeTokenRE.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func formatLaunchCommand(goos string, entry rawLaunchEntry, targetDir, primaryDir string) (string, bool) {
	exe := strings.TrimSpace(entry.RuntimeExecutable)
	rawCmd := strings.TrimSpace(entry.Command)
	if (exe == "" && rawCmd == "") || hasControlChar(exe) || hasControlChar(rawCmd) {
		return "", false
	}
	for _, arg := range entry.RuntimeArgs {
		if hasControlChar(arg) {
			return "", false
		}
	}
	envKeys := make([]string, 0, len(entry.Env))
	for k, v := range entry.Env {
		if !launchEnvKeyRE.MatchString(k) || hasControlChar(v) {
			return "", false
		}
		envKeys = append(envKeys, k)
	}
	sort.Strings(envKeys)

	var body string
	if goos == "windows" {
		if exe != "" {
			parts := make([]string, 0, len(entry.RuntimeArgs)+1)
			quotedExe := quotePowerShell(exe)
			if strings.HasPrefix(quotedExe, "'") {
				parts = append(parts, "&", quotedExe)
			} else {
				parts = append(parts, quotedExe)
			}
			for _, arg := range entry.RuntimeArgs {
				parts = append(parts, quotePowerShell(arg))
			}
			body = strings.Join(parts, " ")
		} else {
			body = rawCmd
		}
		var stmts []string
		if targetDir != "" && targetDir != primaryDir {
			cdTarget := targetDir
			if primaryDir != "" && isWithinDir(primaryDir, targetDir) {
				if rel, err := filepath.Rel(primaryDir, targetDir); err == nil && rel != "." {
					cdTarget = rel
				}
			}
			stmts = append(stmts, "Set-Location "+quotePowerShell(cdTarget))
		}
		for _, k := range envKeys {
			stmts = append(stmts, fmt.Sprintf("$env:%s=%s", k, quotePowerShell(entry.Env[k])))
		}
		stmts = append(stmts, body)
		out := strings.Join(stmts, "; ")
		if len(out) > maxLaunchCommandBytes {
			return "", false
		}
		return out, true
	}

	if exe != "" {
		parts := make([]string, 0, len(entry.RuntimeArgs)+len(envKeys)+2)
		if len(envKeys) > 0 {
			parts = append(parts, "env")
			for _, k := range envKeys {
				parts = append(parts, k+"="+quotePOSIX(entry.Env[k]))
			}
		}
		parts = append(parts, quotePOSIX(exe))
		for _, arg := range entry.RuntimeArgs {
			parts = append(parts, quotePOSIX(arg))
		}
		body = strings.Join(parts, " ")
	} else if len(envKeys) > 0 {
		parts := make([]string, 0, len(envKeys)+4)
		parts = append(parts, "env")
		for _, k := range envKeys {
			parts = append(parts, k+"="+quotePOSIX(entry.Env[k]))
		}
		parts = append(parts, "sh", "-c", quotePOSIX(rawCmd))
		body = strings.Join(parts, " ")
	} else {
		body = rawCmd
	}
	if targetDir != "" && targetDir != primaryDir {
		cdTarget := targetDir
		if primaryDir != "" && isWithinDir(primaryDir, targetDir) {
			if rel, err := filepath.Rel(primaryDir, targetDir); err == nil && rel != "." {
				cdTarget = rel
			}
		}
		body = "cd " + quotePOSIX(cdTarget) + " && " + body
	}
	if len(body) > maxLaunchCommandBytes {
		return "", false
	}
	return body, true
}

// ReadLaunchConfigs discovers runnable single-line commands declared in
// .lever/launch.json (preferred) and .claude/launch.json under dirs.
func ReadLaunchConfigs(dirs []string, primaryDir string) []model.LaunchConfig {
	return readLaunchConfigsForOS(dirs, primaryDir, runtime.GOOS)
}

func readLaunchConfigsForOS(dirs []string, primaryDir, goos string) []model.LaunchConfig {
	out := []model.LaunchConfig{}
	primary := canonicalDir(primaryDir)
	seenDirs := map[string]bool{}
	for _, rawDir := range dirs {
		dir := canonicalDir(rawDir)
		if dir == "" || seenDirs[dir] {
			continue
		}
		seenDirs[dir] = true
		seenNames := map[string]bool{}
		for _, rel := range launchConfigPaths {
			entries := parseLaunchFile(filepath.Join(dir, rel))
			for _, entry := range entries {
				name := strings.TrimSpace(entry.Name)
				if name == "" || hasControlChar(name) || utf8.RuneCountInString(name) > maxLaunchNameRunes || seenNames[name] {
					continue
				}
				targetDir, ok := resolveLaunchCwd(dir, entry.Cwd)
				if !ok {
					continue
				}
				cmd, ok := formatLaunchCommand(goos, entry, targetDir, primary)
				if !ok {
					continue
				}
				port := 0
				if entry.Port >= 1 && entry.Port <= 65535 {
					port = entry.Port
				}
				cwdRel := ""
				if targetDir != dir {
					if r, err := filepath.Rel(dir, targetDir); err == nil && r != "." {
						cwdRel = filepath.ToSlash(r)
					}
				}
				seenNames[name] = true
				out = append(out, model.LaunchConfig{
					Name:    name,
					Command: cmd,
					Cwd:     cwdRel,
					Port:    port,
					Source:  rel,
				})
				if len(out) >= maxLaunchConfigs {
					return out
				}
			}
		}
	}
	return out
}

func readLaunchConfigPorts(dirs []string) []model.DiscoveredPort {
	var out []model.DiscoveredPort
	seen := map[string]bool{}
	for _, dir := range dirs {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		for _, rel := range launchConfigPaths {
			full := filepath.Join(dir, rel)
			if seen[full] {
				continue
			}
			seen[full] = true
			for _, c := range parseLaunchFile(full) {
				if c.Port >= 1 && c.Port <= 65535 {
					out = append(out, model.DiscoveredPort{
						Port:    c.Port,
						Title:   strings.TrimSpace(c.Name),
						Process: "launch.json",
					})
				}
			}
		}
	}
	return out
}
