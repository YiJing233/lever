package larkbot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"lever/internal/plugin"
)

func TestExtractMessageTextAndSummary(t *testing.T) {
	cases := []struct {
		name        string
		msgType     string
		raw         string
		wantText    string
		wantSummary string
	}{
		{
			name:        "plain text",
			msgType:     "text",
			raw:         `{"text":"  你好世界  "}`,
			wantText:    "你好世界",
			wantSummary: "你好世界",
		},
		{
			name:    "flat post with mentions link and image",
			msgType: "post",
			raw: `{
				"title": "发布公告",
				"content": [
					[
						{"tag":"at","user_id":"@_user_1","user_name":"Bot"},
						{"tag":"text","text":" 请看 "},
						{"tag":"a","text":"文档","href":"https://example.com/doc"},
						{"tag":"img","image_key":"img_1"}
					]
				]
			}`,
			wantText:    "发布公告\n@_user_1 请看 文档 (https://example.com/doc)[图片]",
			wantSummary: "发布公告\n@_user_1 请看 文档 (https://example.com/doc)[图片]",
		},
		{
			name:    "locale wrapped post",
			msgType: "post",
			raw: `{
				"zh_cn": {
					"title": "周报",
					"content": [
						[{"tag":"at","user_id":"ou_alice","user_name":"张爱丽"},{"tag":"text","text":" 已完成压测"}]
					]
				}
			}`,
			wantText:    "周报\n@张爱丽 已完成压测",
			wantSummary: "周报\n@张爱丽 已完成压测",
		},
		{
			name:    "interactive stripped GET card format",
			msgType: "interactive",
			raw: `{
				"title": "告警通知",
				"elements": [
					[{"tag":"text","text":"订单服务 P99 升高至 1.8s"}]
				]
			}`,
			wantText:    "",
			wantSummary: "告警通知\n订单服务 P99 升高至 1.8s",
		},
		{
			name:    "interactive schema 2.0 markdown card",
			msgType: "interactive",
			raw: `{
				"schema": "2.0",
				"header": {"title": {"tag": "plain_text", "content": "排查结论"}},
				"body": {
					"elements": [
						{"tag": "markdown", "content": "Redis 连接池耗尽，建议扩容。"}
					]
				}
			}`,
			wantText:    "",
			wantSummary: "排查结论\nRedis 连接池耗尽，建议扩容。",
		},
		{
			name:    "interactive schema 1.0 div fields card",
			msgType: "interactive",
			raw: `{
				"header": {"title": {"tag": "plain_text", "content": "工单更新"}},
				"elements": [
					{"tag": "div", "text": {"tag": "lark_md", "content": "状态：**已解决**"}, "fields": [{"text": {"tag": "lark_md", "content": "负责人：李四"}}]}
				]
			}`,
			wantText:    "",
			wantSummary: "工单更新\n状态：**已解决**\n负责人：李四",
		},
		{
			name:        "file summary",
			msgType:     "file",
			raw:         `{"file_name":"架构设计.pdf"}`,
			wantText:    "",
			wantSummary: "[文件: 架构设计.pdf]",
		},
		{
			name:        "image summary",
			msgType:     "image",
			raw:         `{"image_key":"img_v2_abc"}`,
			wantText:    "",
			wantSummary: "[图片]",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := extractMessageText(tc.msgType, tc.raw); got != tc.wantText {
				t.Fatalf("extractMessageText() = %q, want %q", got, tc.wantText)
			}
			if got := extractMessageSummary(tc.msgType, tc.raw); got != tc.wantSummary {
				t.Fatalf("extractMessageSummary() = %q, want %q", got, tc.wantSummary)
			}
		})
	}
}

func TestExtractFeishuErrorScopes(t *testing.T) {
	got := extractFeishuErrorScopes(
		"Access denied. One of the following scopes is required: [im:message, im:message:readonly, im:message.group_msg].",
		[]string{"im:message:readonly"},
	)
	want := []string{"im:message:readonly", "im:message.group_msg"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("extractFeishuErrorScopes() = %v, want %v", got, want)
	}

	err230027 := &feishuError{code: feishuPermissionDeniedCode, status: http.StatusBadRequest, msg: "Lack of necessary permissions"}
	if !IsScopeError(err230027) {
		t.Fatal("expected code 230027 to be classified as scope error")
	}
}

func TestGetMessageListMessagesAndDeliverWithReceipt(t *testing.T) {
	var seenContainerType, seenContainerID string
	var threadRetryCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal":
			_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"tok","expire":7200}`))
		case r.URL.Path == "/open-apis/im/v1/messages/om_merge":
			_, _ = w.Write([]byte(`{
				"code": 0,
				"data": {
					"items": [
						{"message_id":"om_merge","msg_type":"merge_forward","sender":{"id":"ou_a","sender_type":"user"},"body":{"content":"{}"}},
						{"message_id":"om_c1","upper_message_id":"om_merge","msg_type":"text","sender":{"id":"ou_b","sender_name":"李鲍勃","sender_type":"user"},"body":{"content":"{\"text\":\"@_user_1 帮我确认下发布时间\"}"},"mentions":[{"key":"@_user_1","id":"ou_c","id_type":"open_id","name":"王五"}]}
					]
				}
			}`))
		case r.URL.Path == "/open-apis/im/v1/messages" && r.Method == http.MethodGet:
			seenContainerType = r.URL.Query().Get("container_id_type")
			seenContainerID = r.URL.Query().Get("container_id")
			_, _ = w.Write([]byte(`{
				"code": 0,
				"data": {
					"items": [
						{"message_id":"om_3","msg_type":"interactive","create_time":"3000","sender":{"id":"cli_app","sender_type":"app"},"body":{"content":"{\"schema\":\"2.0\",\"body\":{\"elements\":[{\"tag\":\"markdown\",\"content\":\"卡片回复内容\"}]}}"}},
						{"message_id":"om_2","msg_type":"text","create_time":"2000","deleted":true,"sender":{"id":"ou_x","sender_type":"user"},"body":{"content":"{\"text\":\"已撤回\"}"}},
						{"message_id":"om_1","msg_type":"text","create_time":"1000","sender":{"id":"ou_alice","sender_type":"user"},"body":{"content":"{\"text\":\"第一条消息\"}"}}
					]
				}
			}`))
		case r.URL.Path == "/open-apis/im/v1/messages/om_agg/reply" && r.Method == http.MethodPost:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			threadRetryCount++
			if inThread, _ := body["reply_in_thread"].(bool); inThread {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"code":230072,"msg":"Aggregated messages do not support reply in thread"}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"message_id":"om_reply_1","root_id":"om_agg","thread_id":"omt_1"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	bot := New("cli_app", "sec", Feishu)
	bot.base = srv.URL

	merged, err := bot.GetMessage(context.Background(), "om_merge")
	if err != nil {
		t.Fatalf("GetMessage failed: %v", err)
	}
	if !strings.Contains(merged.Text, "[合并转发消息]") || !strings.Contains(merged.Text, "李鲍勃: @王五 帮我确认下发布时间") {
		t.Fatalf("unexpected merged forward text: %q", merged.Text)
	}

	msgs, err := bot.ListMessages(context.Background(), "thread", "omt_99", 10)
	if err != nil {
		t.Fatalf("ListMessages failed: %v", err)
	}
	if seenContainerType != "thread" || seenContainerID != "omt_99" {
		t.Fatalf("unexpected container query: type=%q id=%q", seenContainerType, seenContainerID)
	}
	if len(msgs) != 2 || msgs[0].MessageID != "om_1" || msgs[1].MessageID != "om_3" || msgs[1].Text != "卡片回复内容" {
		t.Fatalf("unexpected chronological messages (deleted should be skipped, card extracted): %+v", msgs)
	}

	receipt, err := bot.DeliverWithReceipt(context.Background(), plugin.ChannelSendOptions{
		MessageID:     "om_agg",
		DeliveryID:    "deliv-1",
		Text:          "收到",
		ReplyInThread: true,
	})
	if err != nil {
		t.Fatalf("DeliverWithReceipt failed: %v", err)
	}
	if threadRetryCount != 2 || receipt.MessageID != "om_reply_1" || receipt.RootID != "om_agg" || receipt.ThreadID != "omt_1" {
		t.Fatalf("unexpected receipt or fallback count=%d receipt=%+v", threadRetryCount, receipt)
	}
}
