package notes

import (
	"errors"
	"net/url"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

// Marker records the completion state and title of a task line in a note.
type Marker struct {
	Done  bool
	Title string
}

// Task is a tracked task line as the Works board reads it.
type Task struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Done       bool   `json:"done,omitempty"`
	AgentID    string `json:"agentId,omitempty"`
	Repository string `json:"repository,omitempty"`
}

// AssetRef describes an image or whiteboard preview referenced inside a task section.
type AssetRef struct {
	Path  string
	Name  string
	Image bool
}

var (
	headingRe          = regexp.MustCompile(`^\s{0,3}(#{1,6})(?:\s+(.*))?$`)
	taskItemRe         = regexp.MustCompile(`^(\s*)([-*+]|\d+[.)])(\s+)\[([ xX])\](\s+)(.*)$`)
	taskCommentRe      = regexp.MustCompile(`<!--\s*lever:task=([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\s*-->`)
	agentMentionRe     = regexp.MustCompile(`\[@([^\]]*)\]\(lever-agent:([^)\s]+)\)`)
	noteLinkRe         = regexp.MustCompile(`\[@?([^\]]*)\]\(lever-note:([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\)`)
	sessionLinkRe      = regexp.MustCompile(`\[@?([^\]]*)\]\(lever-session:([^)\s]+)\)`)
	whiteboardRe       = regexp.MustCompile(`\[!\[([^\]]*)\]\((\.assets/[a-f0-9]{64})\)\]\((\.assets/[a-f0-9]{64})\)`)
	assetImageRe       = regexp.MustCompile(`!\[([^\]]*)\]\((\.assets/[a-f0-9]{64})(?:\s+"[^"]*")?\)`)
	mdLinkRe           = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	fenceOpenRe        = regexp.MustCompile("^\\s{0,3}(`{3,}|~{3,})")
	inlineCodeSpanRe   = regexp.MustCompile("`([^`]+)`")
	emphasisMarkerRe   = regexp.MustCompile(`(\*\*|__|~~|\*|_)`)
)

type fenceState struct {
	active bool
	char   byte
	length int
}

func (f *fenceState) step(line string) bool {
	if !f.active {
		if m := fenceOpenRe.FindStringSubmatch(line); m != nil {
			f.active = true
			f.char = m[1][0]
			f.length = len(m[1])
			return true
		}
		return false
	}
	trimmed := strings.TrimSpace(line)
	if len(trimmed) >= f.length {
		allFence := true
		for i := 0; i < len(trimmed); i++ {
			if trimmed[i] != f.char {
				allFence = false
				break
			}
		}
		if allFence {
			f.active = false
			f.char = 0
			f.length = 0
		}
	}
	return true
}

func indentWidth(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\t' {
			n += 4
		} else {
			n++
		}
	}
	return n
}

func lastAgentMention(line string) string {
	matches := agentMentionRe.FindAllStringSubmatch(line, -1)
	if len(matches) == 0 {
		return ""
	}
	return strings.TrimSpace(matches[len(matches)-1][2])
}

func extractTaskTitle(raw string) string {
	s := taskCommentRe.ReplaceAllString(raw, "")
	s = agentMentionRe.ReplaceAllString(s, "")
	s = sessionLinkRe.ReplaceAllStringFunc(s, func(match string) string {
		parts := sessionLinkRe.FindStringSubmatch(match)
		if len(parts) < 2 {
			return ""
		}
		label := strings.TrimSpace(strings.TrimPrefix(parts[1], "@"))
		if label == "" {
			return ""
		}
		return "@" + label
	})
	s = noteLinkRe.ReplaceAllStringFunc(s, func(match string) string {
		parts := noteLinkRe.FindStringSubmatch(match)
		if len(parts) < 2 {
			return ""
		}
		label := strings.TrimSpace(strings.TrimPrefix(parts[1], "@"))
		if label == "" {
			return ""
		}
		return "@" + label
	})
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = inlineCodeSpanRe.ReplaceAllString(s, "$1")
	s = emphasisMarkerRe.ReplaceAllString(s, "")
	return strings.Join(strings.Fields(s), " ")
}

// Markers extracts all tracked task markers (`<!-- lever:task=<uuid> -->`) from Markdown
// and rejects duplicate task IDs.
func Markers(md string) (map[string]Marker, error) {
	markers := map[string]Marker{}
	lines := strings.Split(NormalizeLineEndings(md), "\n")
	var fence fenceState
	for _, line := range lines {
		if fence.step(line) {
			continue
		}
		all := taskCommentRe.FindAllStringSubmatch(line, -1)
		if len(all) == 0 {
			continue
		}
		if len(all) > 1 {
			return nil, errors.New("multiple task markers on one line")
		}
		id := all[0][1]
		if _, exists := markers[id]; exists {
			return nil, errors.New("repeated task marker")
		}
		if m := taskItemRe.FindStringSubmatch(line); m != nil {
			done := m[4] == "x" || m[4] == "X"
			markers[id] = Marker{
				Done:  done,
				Title: extractTaskTitle(m[6]),
			}
		} else {
			markers[id] = Marker{
				Done:  false,
				Title: extractTaskTitle(line),
			}
		}
	}
	return markers, nil
}

// Tasks lists tracked task lines in document order. A task without its own
// agent mention inherits the Agent mentioned in the nearest enclosing heading.
func Tasks(md string) []Task {
	type heading struct {
		level int
		owner string
	}
	var headings []heading
	var tasks []Task
	lines := strings.Split(NormalizeLineEndings(md), "\n")
	var fence fenceState
	for _, line := range lines {
		if fence.step(line) {
			continue
		}
		if hm := headingRe.FindStringSubmatch(line); hm != nil {
			level := len(hm[1])
			for len(headings) > 0 && headings[len(headings)-1].level >= level {
				headings = headings[:len(headings)-1]
			}
			owner := lastAgentMention(hm[2])
			if owner == "" && len(headings) > 0 {
				owner = headings[len(headings)-1].owner
			}
			headings = append(headings, heading{level: level, owner: owner})
			continue
		}
		cm := taskCommentRe.FindStringSubmatch(line)
		if cm == nil {
			continue
		}
		id := cm[1]
		done := false
		body := line
		if m := taskItemRe.FindStringSubmatch(line); m != nil {
			done = m[4] == "x" || m[4] == "X"
			body = m[6]
		}
		owner := lastAgentMention(body)
		if owner == "" && len(headings) > 0 {
			owner = headings[len(headings)-1].owner
		}
		title := extractTaskTitle(body)
		if title != "" {
			tasks = append(tasks, Task{
				ID:      id,
				Title:   title,
				Done:    done,
				AgentID: owner,
			})
		}
	}
	return tasks
}

// SetTaskDone flips the GFM checkbox of the specified task line in place.
func SetTaskDone(md, id string, done bool) (string, bool) {
	if !IDPattern.MatchString(id) {
		return md, false
	}
	lines := strings.Split(NormalizeLineEndings(md), "\n")
	var fence fenceState
	for i, line := range lines {
		if fence.step(line) {
			continue
		}
		cm := taskCommentRe.FindStringSubmatch(line)
		if cm == nil || cm[1] != id {
			continue
		}
		m := taskItemRe.FindStringSubmatch(line)
		if m == nil {
			// Plain line with task marker: promote to task list item.
			box := "[ ] "
			if done {
				box = "[x] "
			}
			lines[i] = "- " + box + strings.TrimLeft(line, " \t")
			return strings.Join(lines, "\n"), true
		}
		mark := " "
		if done {
			mark = "x"
		}
		lines[i] = m[1] + m[2] + m[3] + "[" + mark + "]" + m[5] + m[6]
		return strings.Join(lines, "\n"), true
	}
	return md, false
}

// RenewTasks replaces every task marker ID with a fresh UUID and resets done to false.
func RenewTasks(md string) string {
	lines := strings.Split(NormalizeLineEndings(md), "\n")
	var fence fenceState
	for i, line := range lines {
		if fence.step(line) {
			continue
		}
		if !taskCommentRe.MatchString(line) {
			continue
		}
		fresh := uuid.NewString()
		line = taskCommentRe.ReplaceAllString(line, "<!-- lever:task="+fresh+" -->")
		if m := taskItemRe.FindStringSubmatch(line); m != nil {
			line = m[1] + m[2] + m[3] + "[ ]" + m[5] + m[6]
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

// TaskSection returns the Markdown slice owned by a tracked task line (including
// its indented continuation blocks while excluding nested child tasks that carry
// their own task markers). Returns "" if taskID is not found.
func TaskSection(md, taskID string) string {
	if !IDPattern.MatchString(taskID) {
		return ""
	}
	lines := strings.Split(NormalizeLineEndings(md), "\n")
	var fence fenceState
	start := -1
	baseIndent := 0
	isList := false
	for i, line := range lines {
		if fence.step(line) {
			continue
		}
		cm := taskCommentRe.FindStringSubmatch(line)
		if cm != nil && cm[1] == taskID {
			start = i
			if m := taskItemRe.FindStringSubmatch(line); m != nil {
				baseIndent = indentWidth(m[1])
				isList = true
			}
			break
		}
	}
	if start < 0 {
		return ""
	}
	if !isList {
		return lines[start]
	}

	var out []string
	out = append(out, lines[start])
	var subFence fenceState
	skippingSubtask := false
	subtaskIndent := 0

	for i := start + 1; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if subFence.active {
			subFence.step(line)
			if !skippingSubtask {
				out = append(out, line)
			}
			continue
		}
		if trimmed == "" {
			// Peek ahead: keep blank line only if followed by a line indented deeper than baseIndent.
			hasContinuation := false
			for j := i + 1; j < len(lines); j++ {
				t := strings.TrimSpace(lines[j])
				if t == "" {
					continue
				}
				if indentWidth(lines[j][:len(lines[j])-len(strings.TrimLeft(lines[j], " \t"))]) > baseIndent {
					hasContinuation = true
				}
				break
			}
			if !hasContinuation {
				break
			}
			if !skippingSubtask {
				out = append(out, line)
			}
			continue
		}
		leading := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		col := indentWidth(leading)
		if col <= baseIndent {
			break
		}
		if skippingSubtask {
			if col <= subtaskIndent {
				skippingSubtask = false
			} else {
				subFence.step(line)
				continue
			}
		}
		if cm := taskCommentRe.FindStringSubmatch(line); cm != nil && cm[1] != taskID {
			skippingSubtask = true
			subtaskIndent = col
			continue
		}
		subFence.step(line)
		out = append(out, line)
	}

	for len(out) > 1 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

// TaskImages extracts direct image assets and whiteboard previews inside a task section.
func TaskImages(md, taskID string) []AssetRef {
	section := TaskSection(md, taskID)
	if section == "" {
		return nil
	}
	var out []AssetRef
	lines := strings.Split(section, "\n")
	var fence fenceState
	for _, line := range lines {
		if fence.step(line) {
			continue
		}
		// Match whiteboards and plain asset images in document order.
		type span struct {
			start, end int
			ref        AssetRef
		}
		var spans []span
		for _, loc := range whiteboardRe.FindAllStringSubmatchIndex(line, -1) {
			title := strings.TrimSpace(line[loc[2]:loc[3]])
			if title == "" {
				title = "Whiteboard"
			}
			preview := line[loc[4]:loc[5]]
			spans = append(spans, span{
				start: loc[0],
				end:   loc[1],
				ref:   AssetRef{Path: preview, Name: title + ".png", Image: true},
			})
		}
		for _, loc := range assetImageRe.FindAllStringSubmatchIndex(line, -1) {
			insideBoard := false
			for _, b := range spans {
				if loc[0] >= b.start && loc[1] <= b.end {
					insideBoard = true
					break
				}
			}
			if insideBoard {
				continue
			}
			rawAlt := line[loc[2]:loc[3]]
			name := ParseImageAltName(rawAlt)
			if name == "" {
				name = "image.png"
			}
			path := line[loc[4]:loc[5]]
			spans = append(spans, span{
				start: loc[0],
				end:   loc[1],
				ref:   AssetRef{Path: path, Name: name, Image: true},
			})
		}
		// Emit in left-to-right order.
		for i := 0; i < len(spans); i++ {
			for j := i + 1; j < len(spans); j++ {
				if spans[j].start < spans[i].start {
					spans[i], spans[j] = spans[j], spans[i]
				}
			}
		}
		for _, s := range spans {
			out = append(out, s.ref)
		}
	}
	return out
}

// ParseImageAltName extracts the display name before optional Obsidian-style
// `|width` or `|width|align` suffixes in image alt text.
func ParseImageAltName(alt string) string {
	name := alt
	if idx := strings.IndexByte(name, '|'); idx >= 0 {
		suffix := name[idx+1:]
		if isImageLayoutSuffix(suffix) {
			name = name[:idx]
		}
	}
	return strings.TrimSpace(name)
}

func isImageLayoutSuffix(suffix string) bool {
	parts := strings.Split(suffix, "|")
	if len(parts) == 0 || len(parts) > 2 {
		return false
	}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "left" || p == "center" || p == "right" {
			continue
		}
		if len(p) == 0 {
			return false
		}
		for i := 0; i < len(p); i++ {
			if p[i] < '0' || p[i] > '9' {
				return false
			}
		}
	}
	return true
}

func parseSessionHref(raw string) (sessionID, runID string, ok bool) {
	id, query, hasQuery := strings.Cut(raw, "?")
	if !IDPattern.MatchString(id) {
		return "", "", false
	}
	if hasQuery {
		if vals, err := url.ParseQuery(query); err == nil {
			if r := vals.Get("run"); IDPattern.MatchString(r) {
				runID = r
			}
		}
	}
	return id, runID, true
}

// Links lists unique note IDs referenced via `lever-note:<id>` links.
func Links(md string) []string {
	seen := map[string]bool{}
	var ids []string
	var fence fenceState
	for _, line := range strings.Split(NormalizeLineEndings(md), "\n") {
		if fence.step(line) {
			continue
		}
		for _, m := range noteLinkRe.FindAllStringSubmatch(line, -1) {
			id := m[2]
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// SessionLinks lists unique conversation session IDs referenced via `lever-session:<id>` links.
func SessionLinks(md string) []string {
	seen := map[string]bool{}
	var ids []string
	var fence fenceState
	for _, line := range strings.Split(NormalizeLineEndings(md), "\n") {
		if fence.step(line) {
			continue
		}
		for _, m := range sessionLinkRe.FindAllStringSubmatch(line, -1) {
			if id, _, ok := parseSessionHref(m[2]); ok && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// Text renders readable Markdown for a note (or one task section when taskID != ""),
// stripping Lever task anchor comments and agent mention links.
func Text(md, taskID string) string {
	return renderText(md, taskID, false)
}

// ReferenceText renders a referenced note or task for Agents, expanding
// `lever-session:` links with explicit `[session:<id>]` / `[session:<id> run:<runId>]`
// anchors so `read_chat_context` can inspect linked history on demand.
func ReferenceText(md, taskID string) string {
	return renderText(md, taskID, true)
}

func renderText(md, taskID string, includeSessionAnchors bool) string {
	src := NormalizeLineEndings(md)
	if taskID != "" {
		src = TaskSection(src, taskID)
		if src == "" {
			return ""
		}
	}
	lines := strings.Split(src, "\n")
	var fence fenceState
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if fence.step(line) {
			out = append(out, line)
			continue
		}
		cleaned := taskCommentRe.ReplaceAllString(line, "")
		if !includeSessionAnchors {
			cleaned = agentMentionRe.ReplaceAllString(cleaned, "")
		} else {
			cleaned = agentMentionRe.ReplaceAllString(cleaned, "@$1")
		}
		cleaned = noteLinkRe.ReplaceAllStringFunc(cleaned, func(match string) string {
			m := noteLinkRe.FindStringSubmatch(match)
			label := strings.TrimPrefix(m[1], "@")
			return "@" + label
		})
		cleaned = sessionLinkRe.ReplaceAllStringFunc(cleaned, func(match string) string {
			m := sessionLinkRe.FindStringSubmatch(match)
			label := strings.TrimPrefix(m[1], "@")
			if !includeSessionAnchors {
				return "@" + label
			}
			id, runID, ok := parseSessionHref(m[2])
			if !ok {
				return "@" + label
			}
			if runID != "" {
				return "@" + label + " [session:" + id + " run:" + runID + "]"
			}
			return "@" + label + " [session:" + id + "]"
		})
		cleaned = whiteboardRe.ReplaceAllStringFunc(cleaned, func(match string) string {
			m := whiteboardRe.FindStringSubmatch(match)
			title := strings.TrimSpace(m[1])
			return "[Whiteboard: " + title + "]"
		})
		cleaned = strings.TrimRight(cleaned, " \t")
		out = append(out, cleaned)
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n")
}
