package app

import (
	"strings"
	"testing"

	"lever/internal/model"
)

func TestComposePersonalPrompt(t *testing.T) {
	t.Run("builtin feishu group thread without custom prompt", func(t *testing.T) {
		got := composePersonalPrompt(true, "Larkx", "feishu", "group", true, "/ai", "   ")
		for _, want := range []string{
			"飞书群聊中的 /ai 指令触发",
			"自动以当前用户账号直接发送到该群聊话题",
			"直接输出要发送的正文",
			"不要再调用发消息工具重复发送本轮回复",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("expected %q in prompt: %q", want, got)
			}
		}
		if strings.Contains(got, "\n\n") {
			t.Fatalf("expected no trailing separator when custom prompt is blank: %q", got)
		}
	})

	t.Run("builtin lark dm with custom prompt", func(t *testing.T) {
		got := composePersonalPrompt(true, "Larkx", "lark", "dm", false, "/review", "  Keep replies concise.  ")
		if !strings.Contains(got, "Lark私聊中的 /review 指令触发") || !strings.Contains(got, "直接发送到该私聊，") {
			t.Fatalf("unexpected lark dm prompt: %q", got)
		}
		if !strings.HasSuffix(got, "\n\nKeep replies concise.") {
			t.Fatalf("expected trimmed custom prompt appended after blank line: %q", got)
		}
	})

	t.Run("third-party personal channel fallback", func(t *testing.T) {
		named := composePersonalPrompt(false, "MyChannel", "feishu", "group", false, "/ask", "")
		if !strings.Contains(named, "MyChannel群聊中的 /ask 指令触发") || !strings.Contains(named, "直接发送到该群聊，") {
			t.Fatalf("unexpected custom channel prompt: %q", named)
		}
		unnamed := composePersonalPrompt(false, "   ", "feishu", "dm", true, "/ask", "")
		if !strings.Contains(unnamed, "外部渠道私聊中的 /ask 指令触发") || !strings.Contains(unnamed, "直接发送到该私聊话题，") {
			t.Fatalf("unexpected fallback channel prompt: %q", unnamed)
		}
	})
}

func TestChannelReplyRetainsFinalPhaseRepliesAcrossTools(t *testing.T) {
	got := channelReply(channelDelivery{
		part: "answer",
		run: model.Run{
			Status: "completed",
			Items: []model.Item{
				{ID: "c1", Kind: "text", Phase: model.ItemPhaseCommentary, Text: "Let me check...", Status: "completed"},
				{ID: "t1", Kind: "tool", Title: "Read", Status: "completed"},
				{ID: "f1", Kind: "text", Phase: model.ItemPhaseFinal, Text: "Full checklist.", Status: "completed"},
				{ID: "t2", Kind: "tool", Title: "Background scan", Status: "completed"},
				{ID: "f2", Kind: "text", Phase: model.ItemPhaseFinal, Text: "Scan done, see above.", Status: "completed"},
			},
		},
	})
	want := "Full checklist.\n\nScan done, see above."
	if got != want {
		t.Fatalf("channelReply() = %q, want %q", got, want)
	}
}
