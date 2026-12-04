package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"runtime"
	"slices"
	"sort"
	"strconv"

	"lever/internal/device"
	"lever/internal/model"
)

const (
	exposedPortsSettingKey = "remote_exposed_ports"
	// ScreenSharePort is the standard loopback VNC / macOS Screen Sharing port.
	ScreenSharePort = 5900
)

// sensitiveLocalDaemonPorts are never auto-tunneled to remote peers unless the
// host owner explicitly adds them to remote_exposed_ports.
var sensitiveLocalDaemonPorts = map[int]bool{
	2375:  true, // Docker unencrypted API
	2376:  true, // Docker TLS API
	5900:  true, // VNC / Screen Sharing (must be explicitly enabled)
	6443:  true, // Kubernetes API server
	8001:  true, // kubectl proxy
	8200:  true, // HashiCorp Vault
	8500:  true, // Consul HTTP API
	9222:  true, // Chrome DevTools Protocol
	9229:  true, // Node.js V8 Inspector
	10250: true, // Kubelet API
	11434: true, // Ollama API
}

// InternalPorts returns Lever's own loopback listener ports so they are never
// listed as user dev servers or tunneled to remote peers.
func (a *App) InternalPorts() []int {
	var out []int
	if a.URL != "" {
		if u, err := url.Parse(a.URL); err == nil {
			if p, err := strconv.Atoi(u.Port()); err == nil && p > 0 {
				out = append(out, p)
			}
		}
	}
	return out
}

// ExposedPorts returns the user-configured list of loopback TCP ports
// explicitly exposed to paired peers and CLI tunnels.
func (a *App) ExposedPorts(ctx context.Context) (model.ExposedPortsConfig, error) {
	var raw string
	err := a.Store.ReadDB().QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", exposedPortsSettingKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return model.ExposedPortsConfig{Ports: []int{}}, nil
	}
	if err != nil {
		return model.ExposedPortsConfig{}, err
	}
	var cfg model.ExposedPortsConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return model.ExposedPortsConfig{Ports: []int{}}, nil
	}
	if cfg.Ports == nil {
		cfg.Ports = []int{}
	}
	return cfg, nil
}

// SaveExposedPorts validates, deduplicates, sorts, and persists the exposed
// loopback TCP port allowlist.
func (a *App) SaveExposedPorts(ctx context.Context, cfg model.ExposedPortsConfig) (model.ExposedPortsConfig, error) {
	seen := map[int]bool{}
	clean := make([]int, 0, len(cfg.Ports))
	for _, p := range cfg.Ports {
		if p < 1 || p > 65535 {
			return model.ExposedPortsConfig{}, invalid("Port must be between 1 and 65535")
		}
		if !seen[p] {
			seen[p] = true
			clean = append(clean, p)
		}
	}
	sort.Ints(clean)
	out := model.ExposedPortsConfig{Ports: clean}
	encoded, err := json.Marshal(out)
	if err != nil {
		return model.ExposedPortsConfig{}, err
	}
	if err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value`, exposedPortsSettingKey, string(encoded))
		return err
	}); err != nil {
		return model.ExposedPortsConfig{}, err
	}
	return out, nil
}

// DiscoverPorts lists locally listening dev-server HTTP ports and explicitly
// exposed TCP ports on this host, incorporating any launch.json definitions in
// active Agent workspaces.
func (a *App) DiscoverPorts(ctx context.Context, extraExclude ...int) ([]model.DiscoveredPort, error) {
	exposed, err := a.ExposedPorts(ctx)
	if err != nil {
		return nil, err
	}
	exclude := append(a.InternalPorts(), extraExclude...)
	var dirs []string
	rows, err := a.Store.ReadDB().QueryContext(ctx, "SELECT data FROM agents WHERE json_extract(data,'$.archived') IS NOT 1")
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var raw string
			if rows.Scan(&raw) == nil {
				var ag model.Agent
				if json.Unmarshal([]byte(raw), &ag) == nil {
					for _, root := range ag.Profile.Roots {
						if root.Path != "" {
							dirs = append(dirs, root.Path)
						}
					}
				}
			}
		}
	}
	return device.DiscoverPorts(ctx, exclude, exposed.Ports, dirs), nil
}

// CanPeerConnectPort checks whether a paired remote peer is allowed to tunnel
// to 127.0.0.1:<port>: true if the port is explicitly exposed OR is a currently
// responsive non-sensitive loopback HTTP dev server (not Lever's internal port).
func (a *App) CanPeerConnectPort(ctx context.Context, port int, extraExclude ...int) bool {
	if port < 1 || port > 65535 {
		return false
	}
	exclude := append(a.InternalPorts(), extraExclude...)
	for _, ex := range exclude {
		if ex == port {
			return false
		}
	}
	if exposed, err := a.ExposedPorts(ctx); err == nil {
		for _, p := range exposed.Ports {
			if p == port {
				return true
			}
		}
	}
	if sensitiveLocalDaemonPorts[port] {
		return false
	}
	probe := device.ProbeHTTPPort(ctx, port)
	return probe.HTTP
}

// ScreenShareStatus reports whether remote VNC screen sharing (port 5900) is
// explicitly exposed and whether a local RFB server is currently listening.
func (a *App) ScreenShareStatus(ctx context.Context) (model.ScreenShareStatus, error) {
	cfg, err := a.ExposedPorts(ctx)
	if err != nil {
		return model.ScreenShareStatus{}, err
	}
	probe := device.ProbeVNCPort(ctx, ScreenSharePort)
	return model.ScreenShareStatus{
		Enabled:   slices.Contains(cfg.Ports, ScreenSharePort),
		Listening: probe.Listening,
		Port:      ScreenSharePort,
		Banner:    probe.Banner,
		OS:        runtime.GOOS,
	}, nil
}

// SetScreenShareEnabled toggles port 5900 in remote_exposed_ports (host-only).
func (a *App) SetScreenShareEnabled(ctx context.Context, enabled bool) (model.ScreenShareStatus, error) {
	cfg, err := a.ExposedPorts(ctx)
	if err != nil {
		return model.ScreenShareStatus{}, err
	}
	ports := slices.DeleteFunc(slices.Clone(cfg.Ports), func(p int) bool { return p == ScreenSharePort })
	if enabled {
		ports = append(ports, ScreenSharePort)
	}
	if _, err := a.SaveExposedPorts(ctx, model.ExposedPortsConfig{Ports: ports}); err != nil {
		return model.ScreenShareStatus{}, err
	}
	return a.ScreenShareStatus(ctx)
}
