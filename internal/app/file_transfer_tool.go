package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"lever/internal/model"
)

// RemoteFileTransferer bridges App MCP tools to paired Hub/LAN devices without
// introducing an import cycle between internal/app and internal/remote.
type RemoteFileTransferer interface {
	ListTransferNodes() []model.TransferNodeSummary
	TransferFile(ctx context.Context, req model.FileTransferRequest) (model.FileTransferResult, error)
}

func (a *App) SetRemoteFileTransferer(ft RemoteFileTransferer) {
	a.mu.Lock()
	a.remoteTransfer = ft
	a.mu.Unlock()
}

func (a *App) remoteFileTransferer() RemoteFileTransferer {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.remoteTransfer
}

type fileTransferInput struct {
	Action     string `json:"action" jsonschema:"One of 'list' (list paired devices), 'send' (send a workspace file/directory to a paired device), or 'fetch' (fetch a file/directory from a paired device into this workspace)."`
	Node       string `json:"node,omitempty" jsonschema:"Target paired device ID or name (required for send and fetch)."`
	SourcePath string `json:"sourcePath,omitempty" jsonschema:"Path to the source file or directory (required for send and fetch)."`
	DestPath   string `json:"destPath,omitempty" jsonschema:"Optional destination path. For fetch, defaults inside this session's primary workspace root."`
	Overwrite  bool   `json:"overwrite,omitempty" jsonschema:"Whether to replace an existing file or directory at destPath."`
}

type fileTransferOutput struct {
	Nodes  []model.TransferNodeSummary `json:"nodes,omitempty"`
	Result *model.FileTransferResult   `json:"result,omitempty"`
}

func isPathWithinWorkspaceRoots(candidate string, scope model.Scope) bool {
	if len(scope.Roots) == 0 {
		return false
	}
	absCandidate, err := filepath.Abs(candidate)
	if err != nil {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(absCandidate); err == nil {
		absCandidate = resolved
	} else if resolvedParent, err := filepath.EvalSymlinks(filepath.Dir(absCandidate)); err == nil {
		absCandidate = filepath.Join(resolvedParent, filepath.Base(absCandidate))
	}
	for _, root := range scope.Roots {
		if strings.TrimSpace(root.Path) == "" {
			continue
		}
		absRoot, err := filepath.Abs(root.Path)
		if err != nil {
			continue
		}
		if resolvedRoot, err := filepath.EvalSymlinks(absRoot); err == nil {
			absRoot = resolvedRoot
		}
		rel, err := filepath.Rel(absRoot, absCandidate)
		if err == nil && (rel == "." || (!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != "..")) {
			return true
		}
	}
	return false
}

func primaryScopeRootPath(scope model.Scope) string {
	for _, r := range scope.Roots {
		if r.ID == scope.PrimaryRootID && strings.TrimSpace(r.Path) != "" {
			return r.Path
		}
	}
	for _, r := range scope.Roots {
		if strings.TrimSpace(r.Path) != "" {
			return r.Path
		}
	}
	return ""
}

func (a *App) authorizeFileTransferTool(ctx context.Context, owner *execution, title, detail string) error {
	if owner.ctx.Err() != nil {
		return owner.ctx.Err()
	}
	owner.mu.Lock()
	writeToolsDisabled := owner.run.DisableWriteTools
	owner.mu.Unlock()
	if writeToolsDisabled {
		return errors.New("cross-device file transfer is disabled in read-only mode")
	}
	mode, err := a.delegationPermissionMode(ctx, owner)
	if err != nil {
		return err
	}
	if mode == "read_only" {
		return errors.New("cross-device file transfer is disabled in read-only mode")
	}
	if mode == "ask" {
		ans, err := owner.Ask(ctx, model.Request{
			ID:     ID(),
			Kind:   "approval",
			Title:  title,
			Detail: detail,
			Options: []model.RequestOption{
				{ID: "allow", Name: "Allow", Allow: true},
				{ID: "deny", Name: "Deny", Allow: false},
			},
			AllowOnce: &model.Answer{Allow: true, OptionID: "allow"},
		})
		if err != nil {
			return err
		}
		if !ans.Allow {
			return errors.New("file transfer denied by user")
		}
	}
	return nil
}

func (a *App) addFileTransferTool(server *mcp.Server, owner *execution) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "file_transfer",
		Description: "List paired Lever devices or transfer files/directories between this Agent's workspace and another paired device over Lever's encrypted peer/Hub transport. " +
			"Transfers are SHA-256 verified, confined to the active workspace on this machine, and block private keys, secret credential directories, and startup files.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in fileTransferInput) (*mcp.CallToolResult, *fileTransferOutput, error) {
		ft := a.remoteFileTransferer()
		if ft == nil {
			return nil, nil, errors.New("cross-device file transfer is unavailable on this host")
		}
		action := strings.ToLower(strings.TrimSpace(in.Action))
		switch action {
		case "list":
			return nil, &fileTransferOutput{Nodes: ft.ListTransferNodes()}, nil
		case "send":
			node := strings.TrimSpace(in.Node)
			src := strings.TrimSpace(in.SourcePath)
			if node == "" || src == "" {
				return nil, nil, errors.New("send requires both node and sourcePath")
			}
			owner.mu.Lock()
			scope := owner.session.Scope
			owner.mu.Unlock()
			if !filepath.IsAbs(src) {
				if root := primaryScopeRootPath(scope); root != "" {
					src = filepath.Join(root, src)
				}
			}
			if !isPathWithinWorkspaceRoots(src, scope) {
				return nil, nil, errors.New("sourcePath must reside within this Agent's workspace directories")
			}
			if err := a.authorizeFileTransferTool(
				ctx,
				owner,
				fmt.Sprintf("Send %s to %s", filepath.Base(src), node),
				fmt.Sprintf("Source: %s\nDestination device: %s\nDestination path: %s", src, node, in.DestPath),
			); err != nil {
				return nil, nil, err
			}
			res, err := ft.TransferFile(ctx, model.FileTransferRequest{
				SourceNode: "local",
				SourcePath: src,
				DestNode:   node,
				DestPath:   in.DestPath,
				Overwrite:  in.Overwrite,
			})
			if err != nil {
				return nil, nil, err
			}
			return nil, &fileTransferOutput{Result: &res}, nil
		case "fetch":
			node := strings.TrimSpace(in.Node)
			src := strings.TrimSpace(in.SourcePath)
			if node == "" || src == "" {
				return nil, nil, errors.New("fetch requires both node and sourcePath")
			}
			owner.mu.Lock()
			scope := owner.session.Scope
			owner.mu.Unlock()
			root := primaryScopeRootPath(scope)
			if root == "" {
				return nil, nil, errors.New("Agent has no writable workspace directory")
			}
			dest := strings.TrimSpace(in.DestPath)
			if dest == "" {
				dest = filepath.Join(root, filepath.Base(src))
			} else if !filepath.IsAbs(dest) {
				dest = filepath.Join(root, dest)
			}
			if !isPathWithinWorkspaceRoots(dest, scope) {
				return nil, nil, errors.New("destPath must reside within this Agent's workspace directories")
			}
			if err := a.authorizeFileTransferTool(
				ctx,
				owner,
				fmt.Sprintf("Fetch %s from %s", filepath.Base(src), node),
				fmt.Sprintf("Source device: %s\nSource path: %s\nLocal destination: %s", node, src, dest),
			); err != nil {
				return nil, nil, err
			}
			res, err := ft.TransferFile(ctx, model.FileTransferRequest{
				SourceNode: node,
				SourcePath: src,
				DestNode:   "local",
				DestPath:   dest,
				Overwrite:  in.Overwrite,
			})
			if err != nil {
				return nil, nil, err
			}
			return nil, &fileTransferOutput{Result: &res}, nil
		default:
			return nil, nil, errors.New("action must be 'list', 'send', or 'fetch'")
		}
	})
}
