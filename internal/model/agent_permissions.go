package model

import "strings"

// AgentPermissionPolicy is the Agent's intent. Selection.Permission holds a
// concrete mode for a single runtime instead.
type AgentPermissionPolicy string

const (
	AgentPermissionInherit    AgentPermissionPolicy = ""
	AgentPermissionAsk        AgentPermissionPolicy = "ask"
	AgentPermissionAuto       AgentPermissionPolicy = "auto"
	AgentPermissionFullAccess AgentPermissionPolicy = "full_access"
	// Kept for profiles saved before read-only was removed from the editor.
	AgentPermissionReadOnly AgentPermissionPolicy = "read_only"
)

var agentPermissionSeparators = strings.NewReplacer("-", "_", " ", "_")

// PendingPermission captures a queued turn's choices until an ACP runtime
// first advertises its native modes for the selected workspace.
type PendingPermission struct {
	Policy      AgentPermissionPolicy `json:"policy,omitempty"`
	DefaultMode DefaultPermissionMode `json:"defaultMode,omitempty"`
	Ceiling     string                `json:"ceiling,omitempty"`
}

// ParseAgentPermissionPolicy also understands IDs written by older clients.
func ParseAgentPermissionPolicy(raw string) (AgentPermissionPolicy, bool) {
	key := strings.ToLower(strings.TrimSpace(raw))
	switch agentPermissionSeparators.Replace(key) {
	case "":
		return AgentPermissionInherit, true
	case "ask", "default", "dont_ask", "dontask":
		return AgentPermissionAsk, true
	case "auto", "auto_review", "accept_edits", "acceptedits", "auto_edit", "workspace_edit":
		return AgentPermissionAuto, true
	case "full_access", "bypass_permissions", "bypasspermissions", "yolo", "turbo":
		return AgentPermissionFullAccess, true
	case "read_only", "plan", "request_review":
		return AgentPermissionReadOnly, true
	default:
		return AgentPermissionAsk, false
	}
}
