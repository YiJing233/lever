package remoteproto

import "testing"

func TestMailboxAllowsWorkflowSingleAndBatch(t *testing.T) {
	allowed := []struct {
		method string
		path   string
	}{
		{"PATCH", "/tasks/workflows/task-123"},
		{"POST", "/tasks/workflows/batch"},
	}
	for _, tc := range allowed {
		if !MailboxAllows(tc.method, tc.path) {
			t.Fatalf("expected MailboxAllows(%q, %q) to be true", tc.method, tc.path)
		}
	}
	disallowed := []struct {
		method string
		path   string
	}{
		{"POST", "/tasks/dispatch"},
		{"POST", "/tasks/queue"},
		{"GET", "/tasks/workflows/batch"},
		{"POST", "/tasks/workflows/batch/extra"},
	}
	for _, tc := range disallowed {
		if MailboxAllows(tc.method, tc.path) {
			t.Fatalf("expected MailboxAllows(%q, %q) to be false", tc.method, tc.path)
		}
	}
}
