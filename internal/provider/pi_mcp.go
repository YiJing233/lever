package provider

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"lever/internal/device"
)

const (
	piToolFlag       = "--pi-mcp-tool"
	piMCPServersEnv  = "LEVER_PI_MCP_SERVERS"
	piMCPServersFile = "servers.json"
)

func piAllowsMCP(args []string) bool {
	return !slices.Contains(args, "--no-mcp") && !slices.Contains(args, "--no-tools") && !slices.Contains(args, "-nt")
}

//go:embed pi_mcp.mjs
var piMCPExtension []byte

func preparePiMCP(in Input) (dir string, env []string, err error) {
	hasLever := in.MCPURL != "" && in.MCPToken != ""
	hasManaged := len(in.MCPServers) > 0
	if (!hasLever && !hasManaged) || !piAllowsMCP(in.Provider.Args) {
		if in.RequireMCP {
			return "", nil, errors.New("This Pi run needs Lever tools, but its MCP connection or tools are disabled")
		}
		return "", nil, nil
	}
	if hasLever {
		if err := validateLoopbackMCPURL(in.MCPURL); err != nil {
			return "", nil, err
		}
	} else if in.RequireMCP {
		return "", nil, errors.New("This Pi run needs Lever tools, but its MCP connection or tools are disabled")
	}
	exe, err := os.Executable()
	if err != nil {
		return "", nil, err
	}
	dir, err = os.MkdirTemp(in.Assets, ".pi-mcp-")
	if err != nil {
		return "", nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "lever.js"), piMCPExtension, 0600); err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	outEnv := []string{
		"LEVER_PI_BRIDGE=" + exe,
		"LEVER_PI_READY=" + filepath.Join(dir, "ready"),
	}
	if hasLever {
		var required []string
		if in.DelegationEnabled || (in.Session.DelegationDepthAllowsMore() && len(in.Profile.Delegations) > 0) {
			required = []string{"delegate_targets", "delegate_start", "delegate_reply", "delegate_list", "delegate_cancel"}
			if in.DelegationAllowWait {
				required = append(required, "delegate_wait")
			}
		}
		for _, ref := range in.References {
			if tool := ref.MCPTool(); tool != "" && !slices.Contains(required, tool) {
				required = append(required, tool)
			}
		}
		outEnv = append(outEnv, mcpURLEnv+"="+in.MCPURL, mcpTokenEnv+"="+in.MCPToken, "LEVER_PI_REQUIRED="+strings.Join(required, ","))
	}
	if hasManaged {
		filtered := make([]ManagedMCPServer, 0, len(in.MCPServers))
		for _, s := range in.MCPServers {
			if s.ID != "" && !isReservedMCPServerID(s.ID) {
				filtered = append(filtered, s)
			}
		}
		if len(filtered) > 0 {
			raw, err := json.Marshal(filtered)
			if err != nil {
				os.RemoveAll(dir)
				return "", nil, err
			}
			serversPath := filepath.Join(dir, piMCPServersFile)
			if err := os.WriteFile(serversPath, raw, 0600); err != nil {
				os.RemoveAll(dir)
				return "", nil, err
			}
			outEnv = append(outEnv, piMCPServersEnv+"="+serversPath)
		}
	}
	return dir, outEnv, nil
}

type piMCPRequest struct {
	Server    string         `json:"server,omitempty"`
	Name      string         `json:"name,omitempty"`
	Arguments map[string]any `json:"arguments,omitempty"`
}

func loadPiManagedServer(serversPath, id string) (ManagedMCPServer, error) {
	if serversPath == "" {
		return ManagedMCPServer{}, errors.New("managed MCP servers file is not configured")
	}
	raw, err := os.ReadFile(serversPath)
	if err != nil {
		return ManagedMCPServer{}, err
	}
	var servers []ManagedMCPServer
	if err := json.Unmarshal(raw, &servers); err != nil {
		return ManagedMCPServer{}, err
	}
	for _, s := range servers {
		if s.ID == id && !isReservedMCPServerID(s.ID) {
			return s, nil
		}
	}
	return ManagedMCPServer{}, fmt.Errorf("unknown managed MCP server %q", id)
}

func piMCPTool(ctx context.Context, endpoint, token string, input io.Reader, output io.Writer) error {
	var req piMCPRequest
	if err := json.NewDecoder(input).Decode(&req); err != nil {
		return err
	}
	var transport mcp.Transport
	if req.Server != "" {
		srv, err := loadPiManagedServer(os.Getenv(piMCPServersEnv), req.Server)
		if err != nil {
			return err
		}
		switch srv.Transport {
		case "stdio":
			cmd := device.Command(srv.Command, srv.Args...)
			if len(srv.Env) > 0 {
				extra := make([]string, 0, len(srv.Env))
				for _, k := range slices.Sorted(maps.Keys(srv.Env)) {
					extra = append(extra, k+"="+srv.Env[k])
				}
				cmd.Env = replaceEnv(os.Environ(), extra)
			}
			transport = &mcp.CommandTransport{Command: cmd}
		case "http":
			ht, _, err := remoteHTTPMCPTransport(srv.URL, srv.Headers)
			if err != nil {
				return err
			}
			transport = ht
		default:
			return fmt.Errorf("unsupported MCP transport %q", srv.Transport)
		}
	} else {
		ht, _, err := loopbackMCPTransport(endpoint, token)
		if err != nil {
			return err
		}
		transport = ht
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "lever-pi", Version: "1"}, nil).Connect(ctx, transport, nil)
	if err != nil {
		return err
	}
	defer session.Close()
	if req.Name == "" {
		tools := []*mcp.Tool{}
		for tool, err := range session.Tools(ctx, nil) {
			if err != nil {
				return err
			}
			tools = append(tools, tool)
		}
		return json.NewEncoder(output).Encode(tools)
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      req.Name,
		Arguments: req.Arguments,
	})
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(result)
}
