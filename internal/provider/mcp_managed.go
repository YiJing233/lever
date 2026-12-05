package provider

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"

	acp "github.com/coder/acp-go-sdk"
)

const (
	mcpHTTPBridgeFlag   = "--mcp-http-bridge"
	mcpBridgeURLEnv     = "LEVER_MCP_BRIDGE_URL"
	mcpBridgeHeadersEnv = "LEVER_MCP_BRIDGE_HEADERS"
)

func isReservedMCPServerID(id string) bool {
	return strings.EqualFold(strings.TrimSpace(id), "lever")
}

func validateBridgeHTTPURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return errors.New("HTTP MCP server requires an http:// or https:// URL without embedded credentials")
	}
	return nil
}

func normalizeManagedMCPServers(servers []ManagedMCPServer) []ManagedMCPServer {
	if len(servers) == 0 {
		return nil
	}
	normalized := make([]ManagedMCPServer, 0, len(servers))
	for _, s := range servers {
		if s.ID == "" || isReservedMCPServerID(s.ID) {
			continue
		}
		normalized = append(normalized, ManagedMCPServer{
			ID:        s.ID,
			Transport: s.Transport,
			Command:   s.Command,
			Args:      normStrings(s.Args),
			Env:       normStringMap(s.Env),
			URL:       s.URL,
			Headers:   normStringMap(s.Headers),
		})
	}
	if len(normalized) == 0 {
		return nil
	}
	slices.SortFunc(normalized, func(a, b ManagedMCPServer) int {
		return strings.Compare(a.ID, b.ID)
	})
	return normalized
}

func mcpServersFingerprint(servers []ManagedMCPServer) string {
	normalized := normalizeManagedMCPServers(servers)
	if len(normalized) == 0 {
		return ""
	}
	raw, _ := json.Marshal(normalized)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func claudeMCPServersConfig(leverEntry object, servers []ManagedMCPServer) object {
	out := object{}
	for _, s := range servers {
		if s.ID == "" || isReservedMCPServerID(s.ID) {
			continue
		}
		switch s.Transport {
		case "stdio":
			entry := object{
				"type":    "stdio",
				"command": s.Command,
				"args":    nonNilStrings(s.Args),
			}
			if len(s.Env) > 0 {
				entry["env"] = stringMapObject(s.Env)
			}
			out[s.ID] = entry
		case "http":
			entry := object{
				"type": "http",
				"url":  s.URL,
			}
			if len(s.Headers) > 0 {
				entry["headers"] = stringMapObject(s.Headers)
			}
			out[s.ID] = entry
		}
	}
	if leverEntry != nil {
		out["lever"] = leverEntry
	}
	return out
}

func applyCodexMCPServers(config object, servers []ManagedMCPServer) {
	for _, s := range servers {
		if s.ID == "" || isReservedMCPServerID(s.ID) {
			continue
		}
		key := "mcp_servers." + s.ID
		switch s.Transport {
		case "stdio":
			entry := object{
				"command": s.Command,
				"args":    nonNilStrings(s.Args),
			}
			if len(s.Env) > 0 {
				entry["env"] = stringMapObject(s.Env)
			}
			config[key] = entry
		case "http":
			entry := object{
				"url": s.URL,
			}
			if len(s.Headers) > 0 {
				entry["http_headers"] = stringMapObject(s.Headers)
			}
			config[key] = entry
		}
	}
}

func mcpHTTPBridgeEnv(rawURL string, headers map[string]string) ([]acp.EnvVariable, error) {
	if err := validateBridgeHTTPURL(rawURL); err != nil {
		return nil, err
	}
	env := []acp.EnvVariable{{Name: mcpBridgeURLEnv, Value: rawURL}}
	if len(headers) > 0 {
		rawHeaders, err := json.Marshal(headers)
		if err != nil {
			return nil, err
		}
		env = append(env, acp.EnvVariable{Name: mcpBridgeHeadersEnv, Value: string(rawHeaders)})
	}
	return env, nil
}

func acpManagedMCPServers(servers []ManagedMCPServer, httpNative bool) ([]acp.McpServer, error) {
	if len(servers) == 0 {
		return nil, nil
	}
	var exe string
	out := make([]acp.McpServer, 0, len(servers))
	for _, s := range servers {
		if s.ID == "" || isReservedMCPServerID(s.ID) {
			continue
		}
		switch s.Transport {
		case "stdio":
			env := make([]acp.EnvVariable, 0, len(s.Env))
			for _, k := range slices.Sorted(maps.Keys(s.Env)) {
				env = append(env, acp.EnvVariable{Name: k, Value: s.Env[k]})
			}
			out = append(out, acp.McpServer{Stdio: &acp.McpServerStdio{
				Name:    s.ID,
				Command: s.Command,
				Args:    nonNilStrings(s.Args),
				Env:     env,
			}})
		case "http":
			if err := validateBridgeHTTPURL(s.URL); err != nil {
				return nil, err
			}
			if httpNative {
				headers := make([]acp.HttpHeader, 0, len(s.Headers))
				for _, k := range slices.Sorted(maps.Keys(s.Headers)) {
					headers = append(headers, acp.HttpHeader{Name: k, Value: s.Headers[k]})
				}
				out = append(out, acp.McpServer{Http: &acp.McpServerHttpInline{
					Name:    s.ID,
					Url:     s.URL,
					Headers: headers,
				}})
			} else {
				if exe == "" {
					var err error
					exe, err = os.Executable()
					if err != nil {
						return nil, err
					}
				}
				env, err := mcpHTTPBridgeEnv(s.URL, s.Headers)
				if err != nil {
					return nil, err
				}
				out = append(out, acp.McpServer{Stdio: &acp.McpServerStdio{
					Name:    s.ID,
					Command: exe,
					Args:    []string{mcpHTTPBridgeFlag},
					Env:     env,
				}})
			}
		}
	}
	return out, nil
}

func nonNilStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	return slices.Clone(in)
}

func stringMapObject(in map[string]string) object {
	out := make(object, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
