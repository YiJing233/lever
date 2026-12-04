package workspace

import "testing"

func TestLoopbackPreviewURLGuard(t *testing.T) {
	allowed := []string{
		"http://localhost:5173",
		"http://127.0.0.1:3000/app",
		"https://[::1]:8443",
		"http://sub.localhost:8080",
		"about:blank",
	}
	for _, u := range allowed {
		if !IsLoopbackPreviewURL(u) {
			t.Errorf("expected allowed loopback URL: %q", u)
		}
	}
	blocked := []string{
		"http://192.0.2.1/latest/meta-data/",
		"https://example.com",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"http://198.51.100.1:8080",
	}
	for _, u := range blocked {
		if IsLoopbackPreviewURL(u) {
			t.Errorf("expected blocked non-loopback URL: %q", u)
		}
	}
}
