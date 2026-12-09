package larkbot

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"lever/internal/plugin"
)

const (
	// CardKit element IDs must start with a letter and match [A-Za-z][A-Za-z0-9_-]{0,19}.
	CardThinkPanelID    = "think_panel"
	CardThinkElementID  = "think_live"
	CardAnswerElementID = "answer_live"

	// Safe byte budget for Card JSON 2.0 payloads (Feishu hard limit is ~30 KB).
	maxCardJSONBytes = 26 << 10

	// Fast block-oriented streaming print parameters: avoids slow char-by-char
	// typewriter lag while keeping CardKit streaming mode smooth and flicker-free.
	cardStreamPrintFrequencyMS = 30
	cardStreamPrintStep        = 24
	cardStreamPrintStrategy    = "fast"

	cardThinkingTruncatedNotice = "…已省略较早记录"
)

var (
	cardAtTagRe   = regexp.MustCompile(`(?is)<at\b[^>]*>.*?</at>`)
	cardMDImageRe = regexp.MustCompile(`!\[([^\]]*)\]\([^)]+\)`)
	cardFenceRe   = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
	cardMultiNLRe = regexp.MustCompile(`\n{3,}`)
)

// ReplyCardSpec describes a headerless Feishu Card JSON 2.0 reply card with an
// optional minimalist collapsible thinking/process panel above the Markdown answer.
type ReplyCardSpec struct {
	Live             bool
	Streaming        bool
	Summary          string
	ThinkingTitle    string
	ThinkingEntries  []string
	ThinkingExpanded bool
	Answer           string
}

func cardUUID(id string, seq int64) string {
	return "ck-" + id + "-" + strconv.FormatInt(seq, 10)
}

// IsCardStreamClosedError reports whether Feishu CardKit auto-closed streaming
// mode (e.g. after 10 minutes, error code 300309).
func IsCardStreamClosedError(err error) bool {
	var fe *feishuError
	return errors.As(err, &fe) && fe.code == feishuCardStreamClosedCode
}

// IsMessageGoneError reports whether the target message was withdrawn or deleted.
func IsMessageGoneError(err error) bool {
	var fe *feishuError
	return errors.As(err, &fe) && (fe.code == feishuMessageWithdrawnCode || fe.code == feishuMessageDeletedCode)
}

// IsMessageUpdateExpiredError reports whether the target message is too old to patch.
func IsMessageUpdateExpiredError(err error) bool {
	var fe *feishuError
	return errors.As(err, &fe) && fe.code == feishuMessageUpdateExpiredCode
}

// IsCardRateLimitError reports whether Feishu rate-limited a card update.
func IsCardRateLimitError(err error) bool {
	var fe *feishuError
	return errors.As(err, &fe) && (fe.status == http.StatusTooManyRequests || fe.code == feishuRateLimitCode || fe.code == feishuCardRateLimitCode)
}

// CreateCard creates a Feishu CardKit card entity from Card JSON 2.0 and returns its card_id.
func (b *Bot) CreateCard(ctx context.Context, cardJSON string) (string, error) {
	token, err := b.accessToken(ctx)
	if err != nil {
		return "", err
	}
	var out struct {
		Data struct {
			CardID string `json:"card_id"`
		} `json:"data"`
	}
	body := map[string]any{
		"type": "card_json",
		"data": cardJSON,
	}
	if err := b.request(ctx, http.MethodPost, "/open-apis/cardkit/v1/cards", token, body, &out); err != nil {
		return "", err
	}
	if out.Data.CardID == "" {
		return "", errors.New("Feishu CardKit returned no card_id")
	}
	return out.Data.CardID, nil
}

// UpdateCard replaces the full Card JSON 2.0 document of a CardKit entity.
func (b *Bot) UpdateCard(ctx context.Context, cardID, cardJSON string, seq int64) error {
	return b.cardKitWrite(ctx, http.MethodPut, "/open-apis/cardkit/v1/cards/"+url.PathEscape(cardID), map[string]any{
		"card":     map[string]any{"type": "card_json", "data": cardJSON},
		"sequence": seq,
		"uuid":     cardUUID(cardID, seq),
	})
}

// StreamCardElement writes cumulative text into a streaming markdown element of a CardKit entity.
func (b *Bot) StreamCardElement(ctx context.Context, cardID, elementID, content string, seq int64) error {
	if content == "" {
		return errors.New("CardKit element stream content must be non-empty")
	}
	path := "/open-apis/cardkit/v1/cards/" + url.PathEscape(cardID) + "/elements/" + url.PathEscape(elementID) + "/content"
	return b.cardKitWrite(ctx, http.MethodPut, path, map[string]any{
		"content":  content,
		"sequence": seq,
		"uuid":     cardUUID(cardID, seq),
	})
}

// SetCardStreaming enables or disables streaming_mode on a CardKit entity.
func (b *Bot) SetCardStreaming(ctx context.Context, cardID string, streaming bool, summary string, seq int64) error {
	cfg := map[string]any{
		"streaming_mode": streaming,
	}
	if summary != "" {
		cfg["summary"] = map[string]any{"content": summary}
	}
	if streaming {
		cfg["streaming_config"] = cardStreamingConfig()
	}
	settingsRaw, _ := json.Marshal(map[string]any{"config": cfg})
	path := "/open-apis/cardkit/v1/cards/" + url.PathEscape(cardID) + "/settings"
	return b.cardKitWrite(ctx, http.MethodPatch, path, map[string]any{
		"settings": string(settingsRaw),
		"sequence": seq,
		"uuid":     cardUUID(cardID, seq),
	})
}

func (b *Bot) cardKitWrite(ctx context.Context, method, path string, body map[string]any) error {
	token, err := b.accessToken(ctx)
	if err != nil {
		return err
	}
	var out struct{}
	err = b.request(ctx, method, path, token, body, &out)
	var fe *feishuError
	if errors.As(err, &fe) && fe.code == feishuCardUUIDUsedCode {
		// Retry of a write that already landed.
		return nil
	}
	return err
}

// DeliverCardEntity sends an already-created CardKit entity as an IM interactive message.
func (b *Bot) DeliverCardEntity(ctx context.Context, opts plugin.ChannelSendOptions, cardID string) (DeliveryReceipt, error) {
	raw, _ := json.Marshal(map[string]any{
		"type": "card",
		"data": map[string]any{"card_id": cardID},
	})
	return b.deliverContent(ctx, opts, "interactive", string(raw))
}

// DeliverRawCard sends a pre-built Card JSON 2.0 string as an IM interactive message.
func (b *Bot) DeliverRawCard(ctx context.Context, opts plugin.ChannelSendOptions, cardJSON string) (DeliveryReceipt, error) {
	return b.deliverContent(ctx, opts, "interactive", cardJSON)
}

// PatchMessageCard updates an existing bot-sent interactive card message in place.
func (b *Bot) PatchMessageCard(ctx context.Context, messageID, cardJSON string) error {
	messageID = strings.TrimSpace(messageID)
	if messageID == "" {
		return errors.New("missing Feishu message id")
	}
	token, err := b.accessToken(ctx)
	if err != nil {
		return err
	}
	path := "/open-apis/im/v1/messages/" + url.PathEscape(messageID)
	var out struct{}
	return b.request(ctx, http.MethodPatch, path, token, map[string]any{
		"content": cardJSON,
	}, &out)
}

func cardStreamingConfig() map[string]any {
	return map[string]any{
		"print_frequency_ms": map[string]int{"default": cardStreamPrintFrequencyMS},
		"print_step":         map[string]int{"default": cardStreamPrintStep},
		"print_strategy":     cardStreamPrintStrategy,
	}
}

// BuildReplyCard renders a Card JSON 2.0 document matching spec within Feishu's byte budget.
// Answer text always takes priority over thinking entries when fitting inside maxCardJSONBytes.
func BuildReplyCard(spec ReplyCardSpec) string {
	answer := clipForFeishu(spec.Answer)
	entries := sanitizeThinkingEntries(spec.ThinkingEntries)
	hasPanel := strings.TrimSpace(spec.ThinkingTitle) != "" && (len(entries) > 0 || spec.Live || spec.Streaming)

	if !hasPanel {
		return marshalReplyCard(spec, "", answer, false)
	}

	// Try full entries first, then keep progressively fewer newest entries.
	if len(entries) == 0 {
		return marshalReplyCard(spec, "正在思考…", answer, true)
	}

	fullBody := strings.Join(entries, "\n\n")
	raw := marshalReplyCard(spec, fullBody, answer, true)
	if len(raw) <= maxCardJSONBytes {
		return raw
	}

	// Keep the newest entries that fit with a concise truncation notice.
	for keep := len(entries) - 1; keep >= 1; keep-- {
		body := cardThinkingTruncatedNotice + "\n\n" + strings.Join(entries[len(entries)-keep:], "\n\n")
		raw = marshalReplyCard(spec, body, answer, true)
		if len(raw) <= maxCardJSONBytes {
			return raw
		}
	}

	// Even the single newest entry was too large: trim its prefix/tail cleanly.
	newest := entries[len(entries)-1]
	baseWithoutThink := marshalReplyCard(spec, cardThinkingTruncatedNotice, answer, true)
	avail := maxCardJSONBytes - len(baseWithoutThink) - 64
	if avail > 64 {
		clipped := clipUTF8WithFence(newest, avail)
		if clipped != "" {
			raw = marshalReplyCard(spec, cardThinkingTruncatedNotice+"\n\n"+clipped, answer, true)
			if len(raw) <= maxCardJSONBytes {
				return raw
			}
		}
	}
	if len(baseWithoutThink) <= maxCardJSONBytes {
		return baseWithoutThink
	}

	// Extreme answer size: drop the thinking panel so the answer itself still lands.
	return marshalReplyCard(spec, "", answer, false)
}

// ReplyCardShapeHash hashes every visual field of spec except Answer so callers
// can tell whether a CardKit entity needs a whole-card UpdateCard before streaming Answer.
func ReplyCardShapeHash(spec ReplyCardSpec) [32]byte {
	probe := spec
	probe.Answer = ""
	return sha256.Sum256([]byte(BuildReplyCard(probe)))
}

func marshalReplyCard(spec ReplyCardSpec, thinkingMD, answerMD string, includePanel bool) string {
	cfg := map[string]any{
		"update_multi": true,
	}
	if spec.Streaming {
		cfg["streaming_mode"] = true
		cfg["streaming_config"] = cardStreamingConfig()
	}
	if summary := strings.TrimSpace(spec.Summary); summary != "" {
		cfg["summary"] = map[string]any{"content": summary}
	}

	elements := make([]map[string]any, 0, 2)
	if includePanel {
		elements = append(elements, map[string]any{
			"tag":        "collapsible_panel",
			"element_id": CardThinkPanelID,
			"expanded":   spec.ThinkingExpanded,
			"header": map[string]any{
				"title": map[string]any{
					"tag":        "plain_text",
					"content":    spec.ThinkingTitle,
					"text_color": "grey",
				},
				"vertical_align": "center",
				"icon": map[string]any{
					"tag":   "standard_icon",
					"token": "down-small-ccm_outlined",
					"color": "grey",
					"size":  "16px 16px",
				},
				"icon_position":       "follow_text",
				"icon_expanded_angle": -180,
			},
			"border": map[string]any{
				"color":         "grey",
				"corner_radius": "6px",
			},
			"vertical_spacing": "8px",
			"padding":          "8px 12px 8px 12px",
			"elements": []map[string]any{
				{
					"tag":        "markdown",
					"element_id": CardThinkElementID,
					"text_size":  "notation",
					"content":    thinkingMD,
				},
			},
		})
	}

	if spec.Streaming || strings.TrimSpace(answerMD) != "" || len(elements) == 0 {
		elements = append(elements, map[string]any{
			"tag":        "markdown",
			"element_id": CardAnswerElementID,
			"content":    answerMD,
		})
	}

	payload := map[string]any{
		"schema": "2.0",
		"config": cfg,
		"body": map[string]any{
			"elements": elements,
		},
	}
	raw, _ := json.Marshal(payload)
	return string(raw)
}

func sanitizeThinkingEntries(entries []string) []string {
	if len(entries) == 0 {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		clean := sanitizeThinkingMarkdown(entry)
		if clean != "" {
			out = append(out, clean)
		}
	}
	return out
}

func sanitizeThinkingMarkdown(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if s == "" {
		return ""
	}
	// Never execute @mentions from thinking/tool entries.
	s = cardAtTagRe.ReplaceAllString(s, "[mention]")
	// Strip Markdown image syntax outside code fences so invalid image keys cannot reject the card.
	s = stripUnfencedMarkdownImages(s)
	s = cardMultiNLRe.ReplaceAllString(s, "\n\n")
	s = closeMarkdownCodeFence(s)
	return strings.TrimSpace(s)
}

func stripUnfencedMarkdownImages(s string) string {
	lines := strings.Split(s, "\n")
	openFence := ""
	for i, line := range lines {
		if m := cardFenceRe.FindStringSubmatch(line); m != nil {
			marker, info := m[1], m[2]
			if openFence == "" {
				if marker[0] != '`' || !strings.ContainsRune(info, '`') {
					openFence = marker
				}
			} else if marker[0] == openFence[0] && len(marker) >= len(openFence) && strings.TrimSpace(info) == "" {
				openFence = ""
			}
			continue
		}
		if openFence == "" {
			lines[i] = cardMDImageRe.ReplaceAllStringFunc(line, func(match string) string {
				sub := cardMDImageRe.FindStringSubmatch(match)
				if len(sub) > 1 && strings.TrimSpace(sub[1]) != "" {
					return "[" + strings.TrimSpace(sub[1]) + "]"
				}
				return "[图片]"
			})
		}
	}
	return strings.Join(lines, "\n")
}

// closeMarkdownCodeFence appends a matching closing fence if s ends inside an
// open Markdown code block (preventing truncated thinking text from swallowing later content).
func closeMarkdownCodeFence(s string) string {
	openFence := ""
	for _, line := range strings.Split(s, "\n") {
		m := cardFenceRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		marker, info := m[1], m[2]
		if openFence == "" {
			if marker[0] != '`' || !strings.ContainsRune(info, '`') {
				openFence = marker
			}
		} else if marker[0] == openFence[0] && len(marker) >= len(openFence) && strings.TrimSpace(info) == "" {
			openFence = ""
		}
	}
	if openFence != "" {
		return strings.TrimRightFunc(s, unicode.IsSpace) + "\n" + openFence
	}
	return s
}

func clipUTF8WithFence(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	// Account for JSON escaping overhead conservatively (~1.25x for ASCII/CJK + newlines).
	limit := maxBytes * 3 / 4
	if limit < 32 {
		limit = 32
	}
	if len(s) <= limit {
		return closeMarkdownCodeFence(s)
	}
	// Keep the tail of a long entry so the latest reasoning stays visible.
	cut := len(s) - limit
	for cut < len(s) && (s[cut]&0xc0) == 0x80 {
		cut++
	}
	trimmed := strings.TrimSpace(s[cut:])
	if trimmed == "" {
		return ""
	}
	return closeMarkdownCodeFence("…" + trimmed)
}

// FormatDurationZH formats elapsed durations cleanly for the collapsible panel header:
// "12 秒", "3 分 15 秒", "1 小时 19 分".
func FormatDurationZH(d time.Duration) string {
	if d < time.Second {
		d = time.Second
	}
	totalSec := int(d.Round(time.Second) / time.Second)
	if totalSec < 60 {
		return fmt.Sprintf("%d 秒", totalSec)
	}
	hours := totalSec / 3600
	mins := (totalSec % 3600) / 60
	secs := totalSec % 60
	if hours > 0 {
		if mins == 0 {
			return fmt.Sprintf("%d 小时", hours)
		}
		return fmt.Sprintf("%d 小时 %d 分", hours, mins)
	}
	if secs == 0 {
		return fmt.Sprintf("%d 分", mins)
	}
	return fmt.Sprintf("%d 分 %d 秒", mins, secs)
}
