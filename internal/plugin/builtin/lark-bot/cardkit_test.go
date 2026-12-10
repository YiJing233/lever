package larkbot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"lever/internal/plugin"
)

func TestCardKitLifecycleAndUUIDIdempotency(t *testing.T) {
	type call struct {
		method string
		path   string
		body   map[string]any
	}
	var (
		mu         sync.Mutex
		calls      []call
		returnUsed bool
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
			_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"tok","expire":7200}`))
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		calls = append(calls, call{method: r.Method, path: r.URL.Path, body: body})
		used := returnUsed
		mu.Unlock()

		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/open-apis/cardkit/v1/cards":
			_, _ = w.Write([]byte(`{"code":0,"data":{"card_id":"card_123"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/open-apis/im/v1/messages/om_parent/reply":
			_, _ = w.Write([]byte(`{"code":0,"data":{"message_id":"om_reply","root_id":"om_root","thread_id":"omt_1"}}`))
		case strings.HasPrefix(r.URL.Path, "/open-apis/cardkit/v1/cards/"):
			if used {
				_, _ = w.Write([]byte(`{"code":200770,"msg":"uuid already used"}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{}}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/open-apis/im/v1/messages/om_reply":
			_, _ = w.Write([]byte(`{"code":0,"data":{}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	bot := New("cli_test", "secret", Feishu)
	bot.base = srv.URL

	ctx := context.Background()
	cardJSON := BuildReplyCard(ReplyCardSpec{
		Streaming:        true,
		Summary:          "思考中，已用 2 秒",
		ThinkingTitle:    "思考中，已用 2 秒 · 1 次工具调用",
		ThinkingEntries:  []string{"先看日志。", "- Read bot.go"},
		ThinkingExpanded: true,
		Answer:           "",
	})

	cardID, err := bot.CreateCard(ctx, cardJSON)
	if err != nil || cardID != "card_123" {
		t.Fatalf("CreateCard = (%q, %v), want card_123", cardID, err)
	}

	receipt, err := bot.DeliverCardEntity(ctx, plugin.ChannelSendOptions{
		MessageID:  "om_parent",
		DeliveryID: "run-1-stream",
	}, cardID)
	if err != nil || receipt.MessageID != "om_reply" || receipt.RootID != "om_root" {
		t.Fatalf("DeliverCardEntity = (%+v, %v)", receipt, err)
	}

	if err := bot.UpdateCard(ctx, cardID, cardJSON, 10); err != nil {
		t.Fatalf("UpdateCard: %v", err)
	}
	if err := bot.StreamCardElement(ctx, cardID, CardAnswerElementID, "第一段答复", 11); err != nil {
		t.Fatalf("StreamCardElement: %v", err)
	}
	if err := bot.StreamCardElement(ctx, cardID, CardAnswerElementID, "", 12); err == nil {
		t.Fatal("expected empty StreamCardElement to fail without hitting API")
	}

	// Code 200770 (UUID already used) should be treated as idempotent success.
	mu.Lock()
	returnUsed = true
	mu.Unlock()
	if err := bot.StreamCardElement(ctx, cardID, CardAnswerElementID, "第一段答复", 11); err != nil {
		t.Fatalf("expected 200770 to succeed idempotently, got %v", err)
	}
	mu.Lock()
	returnUsed = false
	mu.Unlock()

	if err := bot.SetCardStreaming(ctx, cardID, false, "第一段答复", 13); err != nil {
		t.Fatalf("SetCardStreaming(false): %v", err)
	}
	if err := bot.PatchMessageCard(ctx, receipt.MessageID, BuildReplyCard(ReplyCardSpec{
		ThinkingTitle:    "已完成，用时 5 秒 · 1 次工具调用",
		ThinkingEntries:  []string{"先看日志。", "- Read bot.go"},
		ThinkingExpanded: false,
		Answer:           "最终完整答复",
	})); err != nil {
		t.Fatalf("PatchMessageCard: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 7 {
		t.Fatalf("expected 7 API calls, got %d: %+v", len(calls), calls)
	}
	if calls[1].body["msg_type"] != "interactive" || !strings.Contains(calls[1].body["content"].(string), `"card_id":"card_123"`) {
		t.Fatalf("unexpected DeliverCardEntity payload: %+v", calls[1].body)
	}
	if calls[3].path != "/open-apis/cardkit/v1/cards/card_123/elements/answer_live/content" {
		t.Fatalf("unexpected stream path: %s", calls[3].path)
	}
	settingsStr, _ := calls[5].body["settings"].(string)
	if !strings.Contains(settingsStr, `"streaming_mode":false`) {
		t.Fatalf("expected streaming_mode:false in settings, got %s", settingsStr)
	}
}

func TestCheckScopesReportsMissingCardKitScope(t *testing.T) {
	var cardProbes int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"tok","expire":7200}`))
		case "/open-apis/im/v1/chats":
			_, _ = w.Write([]byte(`{"code":0,"data":{"items":[]}}`))
		case "/open-apis/cardkit/v1/cards":
			cardProbes++
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"code":99991672,"msg":"Access denied. Required scopes: [cardkit:card:write]"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	bot := New("cli_test", "secret", Feishu)
	bot.base = srv.URL
	missing := bot.CheckScopes(context.Background(), ScopeCheckOptions{NeedsCardKit: true})
	if len(missing) != 1 || missing[0] != "cardkit:card:write" {
		t.Fatalf("CheckScopes(NeedsCardKit=true) = %v, want [cardkit:card:write]", missing)
	}
	if cardProbes != 1 {
		t.Fatalf("expected 1 card probe, got %d", cardProbes)
	}

	// Text-only bots skip CardKit probe completely.
	missingText := bot.CheckScopes(context.Background(), ScopeCheckOptions{})
	if len(missingText) != 0 || cardProbes != 1 {
		t.Fatalf("CheckScopes(NeedsCardKit=false) = %v (probes=%d), want [] (probes=1)", missingText, cardProbes)
	}
}

func TestBuildReplyCardMinimalistPanelAndBudget(t *testing.T) {
	// 1. Minimalist panel structure matches reference screenshot (headerless, grey outline, follow_text chevron).
	raw := BuildReplyCard(ReplyCardSpec{
		Streaming:        false,
		Summary:          "最终结论",
		ThinkingTitle:    "已完成，用时 1 小时 19 分 · 86 次工具调用",
		ThinkingEntries:  []string{"分析日志中提到 <at id=ou_123>某人</at> 和 ![bad](https://example.com/x.png)", "- Read `main.go`"},
		ThinkingExpanded: false,
		Answer:           "最终结论",
	})
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("invalid card JSON: %v", err)
	}
	if doc["schema"] != "2.0" {
		t.Fatalf("expected schema 2.0, got %v", doc["schema"])
	}
	if _, hasHeader := doc["header"]; hasHeader {
		t.Fatalf("expected headerless card, got header: %v", doc["header"])
	}
	body := doc["body"].(map[string]any)
	els := body["elements"].([]any)
	if len(els) != 2 {
		t.Fatalf("expected 2 elements (panel + answer), got %d", len(els))
	}
	panel := els[0].(map[string]any)
	if panel["tag"] != "collapsible_panel" || panel["expanded"] != false {
		t.Fatalf("unexpected panel: %+v", panel)
	}
	border := panel["border"].(map[string]any)
	if border["color"] != "grey" || border["corner_radius"] != "6px" {
		t.Fatalf("unexpected panel border: %+v", border)
	}
	hdr := panel["header"].(map[string]any)
	if hdr["icon_position"] != "follow_text" {
		t.Fatalf("expected follow_text icon_position, got %v", hdr["icon_position"])
	}
	title := hdr["title"].(map[string]any)
	if title["content"] != "已完成，用时 1 小时 19 分 · 86 次工具调用" || title["text_color"] != "grey" {
		t.Fatalf("unexpected panel header title: %+v", title)
	}
	panelMD := panel["elements"].([]any)[0].(map[string]any)["content"].(string)
	if strings.Contains(panelMD, "<at ") || strings.Contains(panelMD, "![bad]") {
		t.Fatalf("expected @mentions and markdown images sanitized from thinking panel: %s", panelMD)
	}

	// 2. Budget fitting prioritizes answer, truncates older thinking entries, and closes open code fences.
	var huge []string
	for i := 0; i < 40; i++ {
		huge = append(huge, "```json\n{\"step\":"+strings.Repeat("x", 900)+"}")
	}
	bounded := BuildReplyCard(ReplyCardSpec{
		ThinkingTitle:    "已完成，用时 2 分 · 40 次工具调用",
		ThinkingEntries:  huge,
		ThinkingExpanded: false,
		Answer:           "完整答复正文必须保留",
	})
	if len(bounded) > maxCardJSONBytes {
		t.Fatalf("bounded card exceeded maxCardJSONBytes: %d > %d", len(bounded), maxCardJSONBytes)
	}
	if !strings.Contains(bounded, "完整答复正文必须保留") {
		t.Fatal("answer was lost during budget fitting")
	}
	if !strings.Contains(bounded, cardThinkingTruncatedNotice) {
		t.Fatal("expected truncation notice when thinking entries overflow budget")
	}
	// Verify every opened code fence in thinking content is balanced.
	var boundedDoc map[string]any
	if err := json.Unmarshal([]byte(bounded), &boundedDoc); err != nil {
		t.Fatalf("bounded card invalid JSON: %v", err)
	}
	boundedPanel := boundedDoc["body"].(map[string]any)["elements"].([]any)[0].(map[string]any)
	boundedThink := boundedPanel["elements"].([]any)[0].(map[string]any)["content"].(string)
	if strings.Count(boundedThink, "```")%2 != 0 {
		t.Fatalf("unbalanced code fence in bounded thinking panel:\n%s", boundedThink)
	}
}

func TestFormatDurationZH(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{200 * time.Millisecond, "1 秒"},
		{12 * time.Second, "12 秒"},
		{3 * time.Minute, "3 分"},
		{3*time.Minute + 15*time.Second, "3 分 15 秒"},
		{time.Hour, "1 小时"},
		{time.Hour + 19*time.Minute + 42*time.Second, "1 小时 19 分"},
	}
	for _, tc := range cases {
		if got := FormatDurationZH(tc.d); got != tc.want {
			t.Errorf("FormatDurationZH(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}
