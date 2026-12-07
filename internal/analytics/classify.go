package analytics

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"os"
	"regexp"
	"strings"
)

const (
	ModelDefault  = "default"
	ModelRedacted = "redacted"
	maxModelLen   = 120
)

var (
	modelIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@/+[\]-]{0,119}$`)
	emailSuffixRe  = regexp.MustCompile(`@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+\b`)
	operationRe    = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)
	secretPrefixes = []string{
		"sk-", "phc_", "phx_", "phs_",
		"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_",
		"akia", "asia", "xox", "eyj",
	}
)

// SanitizeModel returns a bounded, privacy-checked model identifier for run
// telemetry. Empty inputs map to "default"; strings resembling paths, URLs,
// emails, secrets, or arbitrary free text map to "redacted".
func SanitizeModel(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ModelDefault
	}
	if len(trimmed) > maxModelLen || !modelIDPattern.MatchString(trimmed) {
		return ModelRedacted
	}
	if strings.Contains(trimmed, "://") || strings.Contains(trimmed, "..") {
		return ModelRedacted
	}
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "users/") || strings.Contains(lower, "home/") {
		return ModelRedacted
	}
	if emailSuffixRe.MatchString(trimmed) {
		return ModelRedacted
	}
	for _, segment := range strings.FieldsFunc(lower, func(r rune) bool {
		return r == '/' || r == ':' || r == '@'
	}) {
		for _, prefix := range secretPrefixes {
			if strings.HasPrefix(segment, prefix) && len(segment) >= 12 {
				return ModelRedacted
			}
		}
	}
	return trimmed
}

// ClassifyRuntime maps a provider type and plugin ID onto the closed set of
// supported Lever runtimes without leaking custom plugin IDs or commands.
func ClassifyRuntime(providerType, pluginID string) Runtime {
	if strings.EqualFold(strings.TrimSpace(pluginID), "lever.dsh") {
		return RuntimeDSH
	}
	switch strings.ToLower(strings.TrimSpace(providerType)) {
	case "codex":
		return RuntimeCodex
	case "claude":
		return RuntimeClaude
	case "pi":
		return RuntimePi
	case "antigravity":
		return RuntimeAntigravity
	case "dsh":
		return RuntimeDSH
	default:
		return RuntimeACP
	}
}

// ClassifyError converts a local execution error into a closed telemetry code
// without ever retaining raw error messages or stack traces.
func ClassifyError(err error, retryReason string) ErrorCode {
	switch retryReason {
	case "usage_limit":
		return ErrorUsageLimit
	case "transient":
		return ErrorTransient
	}
	if err == nil {
		return ErrorUnknown
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrorTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		if netErr.Timeout() {
			return ErrorTimeout
		}
		return ErrorNetwork
	}
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, sql.ErrNoRows) {
		return ErrorNotFound
	}
	if errors.Is(err, os.ErrPermission) {
		return ErrorPermissionDenied
	}
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "auth") || strings.Contains(lower, "login") || strings.Contains(lower, "unauthorized") || strings.Contains(lower, "api key") || strings.Contains(lower, "credential"):
		return ErrorAuthRequired
	case strings.Contains(lower, "rate limit") || strings.Contains(lower, "usage limit") || strings.Contains(lower, "quota") || strings.Contains(lower, "429"):
		return ErrorUsageLimit
	case strings.Contains(lower, "timed out") || strings.Contains(lower, "timeout") || strings.Contains(lower, "deadline exceeded"):
		return ErrorTimeout
	case strings.Contains(lower, "permission denied") || strings.Contains(lower, "forbidden"):
		return ErrorPermissionDenied
	case strings.Contains(lower, "executable file not found") || strings.Contains(lower, "failed to start") || strings.Contains(lower, "fork/exec") || strings.Contains(lower, "spawn"):
		return ErrorProcessStart
	case strings.Contains(lower, "exited") || strings.Contains(lower, "exit status") || strings.Contains(lower, "signal:") || strings.Contains(lower, "broken pipe") || strings.Contains(lower, "eof"):
		return ErrorProcessExit
	case strings.Contains(lower, "sqlite") || strings.Contains(lower, "database"):
		return ErrorStore
	case strings.Contains(lower, "connection refused") || strings.Contains(lower, "connection reset") || strings.Contains(lower, "no such host") || strings.Contains(lower, "tls") || strings.Contains(lower, "network"):
		return ErrorNetwork
	default:
		return ErrorUnknown
	}
}

// ClassifyHTTPStatus maps an HTTP error status onto a closed ErrorCode.
func ClassifyHTTPStatus(status int) ErrorCode {
	switch status {
	case 400, 413, 415, 422:
		return ErrorBadRequest
	case 401:
		return ErrorAuthRequired
	case 403:
		return ErrorPermissionDenied
	case 404:
		return ErrorNotFound
	case 408, 504:
		return ErrorTimeout
	case 409:
		return ErrorConflict
	case 429:
		return ErrorUsageLimit
	default:
		if status >= 500 {
			return ErrorInternal
		}
		return ErrorUnknown
	}
}

func validOperation(op string) bool {
	return operationRe.MatchString(op)
}
