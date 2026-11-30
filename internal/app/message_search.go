package app

import (
	"bytes"
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"golang.org/x/net/html"

	"lever/internal/model"
	"lever/internal/store"
)

var searchMarkdown = goldmark.New(goldmark.WithExtensions(extension.GFM))

// SearchMessages returns the newest matching turns with one snippet per turn.
// A Chat also covers the comparison replies shown in its timeline. A non-empty
// kind keeps only main, topic, or comparison conversations.
func (a *App) SearchMessages(ctx context.Context, query, agentID, chatID, kind string) ([]model.MessageMatch, error) {
	matches := []model.MessageMatch{}
	query = strings.TrimSpace(query)
	if query == "" {
		return matches, nil
	}
	if !utf8.ValidString(query) || utf8.RuneCountInString(query) > 256 {
		return nil, invalid("Search query must be valid UTF-8 and at most 256 characters")
	}
	switch kind {
	case "", "main", "topic", "comparison":
	default:
		return nil, invalid("Message kind must be main, topic, or comparison")
	}
	match := regexp.MustCompile("(?i)" + regexp.QuoteMeta(query))
	const limit = 40
	// Emit at most one snippet per turn, and show a shared comparison prompt once.
	seenRuns := map[string]bool{}
	prompts := map[string]bool{}
	err := a.Store.WalkSearchableMessages(ctx, store.MessageSearchFilter{
		Query:              query,
		AgentID:            agentID,
		ChatID:             chatID,
		IncludeComparisons: true,
		Kind:               kind,
	}, func(message store.IndexedMessage) (bool, error) {
		if seenRuns[message.RunID] {
			return true, nil
		}
		hit := match.FindStringIndex(message.Text)
		if hit == nil {
			return true, nil
		}
		if message.ComparisonID != "" && message.ItemID == "" {
			if prompts[message.ComparisonID] {
				seenRuns[message.RunID] = true
				return true, nil
			}
			prompts[message.ComparisonID] = true
		}
		seenRuns[message.RunID] = true
		start, end := messageSnippetBounds(message.Text, hit)
		snippet := message.Text[start:end]
		if start > 0 {
			snippet = "…" + snippet
		}
		if end < len(message.Text) {
			snippet += "…"
		}
		result := model.MessageMatch{
			ChatID: message.ChatID, RunID: message.RunID, Text: snippet,
			Preview: markdownSearchPreview(message.Text, match),
		}
		if message.SessionKind == "topic" {
			result.TopicID = message.SessionID
		}
		matches = append(matches, result)
		return len(matches) < limit, nil
	})
	return matches, err
}

func messageSnippetBounds(text string, hit []int) (int, int) {
	return contextTextEnd(text, 0, max(0, hit[0]-80)), contextTextEnd(text, hit[1], 140)
}

// Parse the complete message so a clipped preview can start inside an emphasis
// span or link. Keep only inline formatting and text in a search result.
func markdownSearchPreview(source string, match *regexp.Regexp) []model.MessageMatchPart {
	var rendered bytes.Buffer
	if err := searchMarkdown.Convert([]byte(source), &rendered); err != nil {
		return nil
	}
	type span struct {
		start, end int
		tags       []string
	}
	var text strings.Builder
	var spans []span
	var tags []string
	var space bool
	appendText := func(value string) {
		start := text.Len()
		for _, char := range value {
			if unicode.IsSpace(char) {
				if text.Len() > 0 && !space {
					text.WriteByte(' ')
					space = true
				}
				continue
			}
			text.WriteRune(char)
			space = false
		}
		if text.Len() > start {
			spans = append(spans, span{start, text.Len(), slices.Clone(tags)})
		}
	}
	tokens := html.NewTokenizer(&rendered)
	for kind := tokens.Next(); kind != html.ErrorToken; kind = tokens.Next() {
		switch kind {
		case html.TextToken:
			appendText(string(tokens.Text()))
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			token := tokens.Token()
			switch token.Data {
			case "strong", "em", "del", "code", "a":
				if kind == html.StartTagToken {
					tags = append(tags, token.Data)
				} else if kind == html.EndTagToken {
					tags = tags[:len(tags)-1]
				}
			case "br", "hr", "td", "th":
				appendText(" ")
			case "img":
				for _, attr := range token.Attr {
					if attr.Key == "alt" {
						appendText(attr.Val)
					}
				}
			}
		}
	}
	visible := strings.TrimSuffix(text.String(), " ")
	hit := match.FindStringIndex(visible)
	if hit == nil {
		// A literal search can also hit markup, such as a link destination.
		return nil
	}
	start, end := messageSnippetBounds(visible, hit)
	var parts []model.MessageMatchPart
	appendPart := func(from, to int, tags []string, highlight bool) {
		if from < to {
			parts = append(parts, model.MessageMatchPart{Text: visible[from:to], Tags: tags, Highlight: highlight})
		}
	}
	if start > 0 {
		parts = append(parts, model.MessageMatchPart{Text: "…"})
	}
	for _, span := range spans {
		from, to := max(start, span.start), min(end, span.end)
		appendPart(from, min(to, hit[0]), span.tags, false)
		appendPart(max(from, hit[0]), min(to, hit[1]), span.tags, true)
		appendPart(max(from, hit[1]), to, span.tags, false)
	}
	if end < len(visible) {
		parts = append(parts, model.MessageMatchPart{Text: "…"})
	}
	return parts
}
