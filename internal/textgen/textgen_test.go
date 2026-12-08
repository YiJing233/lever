package textgen

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestValidateBaseURL(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"https://api.openai.com/v1/", "https://api.openai.com/v1"},
		{"http://localhost:11434/v1///", "http://localhost:11434/v1"},
		{"https://openrouter.ai/api/v1", "https://openrouter.ai/api/v1"},
	}
	for _, tc := range valid {
		got, err := ValidateBaseURL(tc.in)
		if err != nil {
			t.Fatalf("ValidateBaseURL(%q) error = %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ValidateBaseURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	invalid := []string{
		"",
		"ftp://example.com/v1",
		"https://user:pass@example.com/v1",
		"https://api.openai.com/v1?foo=bar",
		"https://api.openai.com/v1#frag",
		"https://api.openai.com/v1?",
		"not-a-url",
	}
	for _, raw := range invalid {
		if _, err := ValidateBaseURL(raw); err == nil {
			t.Fatalf("expected error for ValidateBaseURL(%q)", raw)
		}
	}
}

func TestParseTitleReplyAndExtractJSON(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"plain json", `{"title":"排查 429 限流恢复"}`, "排查 429 限流恢复"},
		{"fenced json", "```json\n{\"title\": \"Fix retry backoff\"}\n```", "Fix retry backoff"},
		{"think tag + json", "<think>let me summarize {not json}</think>\n{\"title\":\"解耦辅助文本模型\"}", "解耦辅助文本模型"},
		{"nested braces inside string", `Here you go: {"title": "Parse {a, b} tokens"}`, "Parse {a, b} tokens"},
		{"plain text fallback", "标题：「重构侧栏导航」\n额外说明", "重构侧栏导航"},
		{"whitespace collapse & 80 rune cap", `{"title":"` + strings.Repeat("测", 95) + `"}`, strings.Repeat("测", 80)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseTitleReply(tc.raw)
			if err != nil {
				t.Fatalf("ParseTitleReply error = %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}

	for _, bad := range []string{"", `{"title":"title"}`, `{"title":"   "}`, `{broken`, "<think>only thinking"} {
		if got, err := ParseTitleReply(bad); err == nil {
			t.Fatalf("expected error for %q, got %q", bad, got)
		}
	}
}

func TestOpenAICompatibleDriverAndRedirectBlock(t *testing.T) {
	var modelsCalls atomic.Int32
	var gotAuth string
	var usedMaxCompletion bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			modelsCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4.1-mini"},{"id":"gpt-4.1-nano","name":"GPT-4.1 nano"}]}`))
		case "/array/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"id":"deepseek/deepseek-flash","name":"DeepSeek Flash"},{"id":"gpt-4.1-mini"}]`))
		case "/v1/chat/completions":
			gotAuth = r.Header.Get("Authorization")
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode body: %v", err)
			}
			if _, hasOld := body["max_tokens"]; hasOld && body["model"] == "o-reasoning" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"Unsupported parameter: use max_completion_tokens"}}`))
				return
			}
			if _, hasNew := body["max_completion_tokens"]; hasNew {
				usedMaxCompletion = true
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"{\"title\":\"Fast title\"}"}}]}`))
		case "/redirect/chat/completions":
			http.Redirect(w, r, "https://other.example/steal", http.StatusTemporaryRedirect)
		case "/err/chat/completions":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid key sk-secret-9999"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.Client().Transport)
	conn := Connection{
		Protocol: ProtocolOpenAICompatible,
		BaseURL:  srv.URL + "/v1",
		APIKey:   "sk-secret-9999",
		Label:    "OpenAI",
	}

	// Explicit model in Test skips /models.
	tested, ms, err := client.Test(context.Background(), conn, "gpt-4.1-mini")
	if err != nil {
		t.Fatalf("Test error = %v", err)
	}
	if tested != "gpt-4.1-mini" || ms < 1 {
		t.Fatalf("unexpected Test result: model=%q ms=%d", tested, ms)
	}
	if modelsCalls.Load() != 0 {
		t.Fatalf("expected /models to be skipped when explicit model given, got %d calls", modelsCalls.Load())
	}
	if gotAuth != "Bearer sk-secret-9999" {
		t.Fatalf("unexpected Authorization header: %q", gotAuth)
	}

	// Empty model in Test fetches /models and picks a fast model.
	tested, _, err = client.Test(context.Background(), conn, "")
	if err != nil {
		t.Fatalf("Test(auto model) error = %v", err)
	}
	if tested != "gpt-4.1-mini" || modelsCalls.Load() != 1 {
		t.Fatalf("unexpected auto-picked model=%q calls=%d", tested, modelsCalls.Load())
	}

	// Retry with max_completion_tokens when endpoint requires it.
	title, _, err := client.GenerateConversationTitle(context.Background(), conn, "o-reasoning", "Summarize this")
	if err != nil {
		t.Fatalf("GenerateConversationTitle error = %v", err)
	}
	if title != "Fast title" || !usedMaxCompletion {
		t.Fatalf("title=%q usedMaxCompletion=%v", title, usedMaxCompletion)
	}

	// Redirects are blocked to protect API keys.
	redirConn := conn
	redirConn.BaseURL = srv.URL + "/redirect"
	if _, err := client.Generate(context.Background(), redirConn, Request{Model: "m", Prompt: "hi"}); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("expected redirect error, got %v", err)
	}

	// Bare JSON array /models responses are also parsed cleanly.
	arrayConn := conn
	arrayConn.BaseURL = srv.URL + "/array"
	arrayModels, err := client.ListModels(context.Background(), arrayConn)
	if err != nil {
		t.Fatalf("ListModels(array) error = %v", err)
	}
	if len(arrayModels) != 2 || arrayModels[0].ID != "deepseek/deepseek-flash" || arrayModels[0].Name != "DeepSeek Flash" {
		t.Fatalf("unexpected array models: %+v", arrayModels)
	}

	// Secrets are scrubbed from API error messages.
	errConn := conn
	errConn.BaseURL = srv.URL + "/err"
	_, err = client.Generate(context.Background(), errConn, Request{Model: "m", Prompt: "hi"})
	if err == nil || strings.Contains(err.Error(), "sk-secret-9999") || !strings.Contains(err.Error(), "[redacted]") {
		t.Fatalf("expected scrubbed 401 error, got %v", err)
	}
}

func TestAnthropicDriverAndPagination(t *testing.T) {
	var pages int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "ant-key-1234" {
			t.Errorf("missing x-api-key header: %q", r.Header.Get("x-api-key"))
		}
		if r.Header.Get("anthropic-version") != anthropicVersion {
			t.Errorf("unexpected anthropic-version: %q", r.Header.Get("anthropic-version"))
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			pages++
			if r.URL.Query().Get("after_id") == "" {
				_, _ = w.Write([]byte(`{"data":[{"id":"claude-haiku-4-5","display_name":"Claude Haiku 4.5"}],"has_more":true,"last_id":"claude-haiku-4-5"}`))
			} else {
				_, _ = w.Write([]byte(`{"data":[{"id":"claude-3-5-haiku","display_name":"Claude 3.5 Haiku"}],"has_more":false}`))
			}
		case "/v1/messages":
			_, _ = w.Write([]byte(`{"stop_reason":"end_turn","content":[{"type":"text","text":"{\"title\":\"Anthropic 标题\"}"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.Client().Transport)
	conn := Connection{
		Protocol: ProtocolAnthropic,
		BaseURL:  srv.URL + "/v1",
		APIKey:   "ant-key-1234",
		Label:    "Anthropic",
	}
	models, err := client.ListModels(context.Background(), conn)
	if err != nil {
		t.Fatalf("ListModels error = %v", err)
	}
	if pages != 2 || len(models) != 2 || models[0].ID != "claude-3-5-haiku" || models[1].ID != "claude-haiku-4-5" {
		t.Fatalf("unexpected paginated models (pages=%d): %+v", pages, models)
	}

	title, _, err := client.GenerateConversationTitle(context.Background(), conn, "claude-haiku-4-5", "hello")
	if err != nil || title != "Anthropic 标题" {
		t.Fatalf("title=%q err=%v", title, err)
	}
}
