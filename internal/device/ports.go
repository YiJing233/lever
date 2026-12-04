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
		if noisyDaemons[strings.ToLower(item.Process)] && !exposedSet[item.Port] {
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
			if curPID == os.Getpid() {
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

func listListeningPortsProc() []model.DiscoveredPort {
	var results []model.DiscoveredPort
	seen := map[int]bool{}
	for _, procFile := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		data, err := os.ReadFile(procFile)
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
			port := int(port64)
			if seen[port] {
				continue
			}
			seen[port] = true
			results = append(results, model.DiscoveredPort{
				Port:    port,
				Address: fmt.Sprintf("127.0.0.1:%d", port),
			})
		}
	}
	return results
}

func readLaunchConfigPorts(dirs []string) []model.DiscoveredPort {
	var out []model.DiscoveredPort
	seen := map[string]bool{}
	for _, dir := range dirs {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		for _, rel := range []string{".lever/launch.json", ".claude/launch.json"} {
			full := filepath.Join(dir, rel)
			if seen[full] {
				continue
			}
			seen[full] = true
			raw, err := os.ReadFile(full)
			if err != nil {
				continue
			}
			var cfg struct {
				Configurations []struct {
					Name string `json:"name"`
					Port int    `json:"port"`
				} `json:"configurations"`
			}
			if json.Unmarshal(raw, &cfg) != nil {
				continue
			}
			for _, c := range cfg.Configurations {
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
