package notes

import (
	"encoding/json"
	"strings"

	"github.com/google/uuid"
)

func markerID(node Node) string {
	var attrs struct{ TaskID string }
	if node.Type == "paragraph" && len(node.Attrs) > 0 {
		_ = json.Unmarshal(node.Attrs, &attrs)
	}
	return attrs.TaskID
}

// Task is a task line as the Works board reads it.
type Task struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Done       bool   `json:"done,omitempty"`
	AgentID    string `json:"agentId,omitempty"`
	Repository string `json:"repository,omitempty"`
}

func lastMention(node Node) string {
	for i := len(node.Content) - 1; i >= 0; i-- {
		if child := node.Content[i]; child.Type == "agentMention" {
			var attrs struct{ AgentID string }
			_ = json.Unmarshal(child.Attrs, &attrs)
			return attrs.AgentID
		}
	}
	return ""
}

// Tasks lists task lines in document order. A task without its own mention is
// owned by the Agent mentioned in the nearest enclosing top-level heading.
func Tasks(blocks []Node) []Task {
	type heading struct {
		level int
		owner string
	}
	var headings []heading
	var tasks []Task
	var walk func([]Node, bool)
	walk = func(nodes []Node, top bool) {
		for _, node := range nodes {
			if top && node.Type == "heading" {
				var attrs struct{ Level int }
				_ = json.Unmarshal(node.Attrs, &attrs)
				for len(headings) > 0 && headings[len(headings)-1].level >= attrs.Level {
					headings = headings[:len(headings)-1]
				}
				owner := lastMention(node)
				if owner == "" && len(headings) > 0 {
					owner = headings[len(headings)-1].owner
				}
				headings = append(headings, heading{attrs.Level, owner})
				continue
			}
			if node.Type != "paragraph" {
				walk(node.Content, false)
				continue
			}
			var attrs struct {
				TaskID string
				Done   bool
				Issue  *struct{ Repository string }
			}
			if len(node.Attrs) == 0 || json.Unmarshal(node.Attrs, &attrs) != nil || attrs.TaskID == "" {
				continue
			}
			task := Task{ID: attrs.TaskID, Done: attrs.Done, AgentID: lastMention(node)}
			if task.AgentID == "" && len(headings) > 0 {
				task.AgentID = headings[len(headings)-1].owner
			}
			if attrs.Issue != nil {
				task.Repository = attrs.Issue.Repository
			}
			var title strings.Builder
			for _, inline := range node.Content {
				appendInlineTitle(&title, inline)
			}
			if task.Title = strings.Join(strings.Fields(title.String()), " "); task.Title != "" {
				tasks = append(tasks, task)
			}
		}
	}
	walk(blocks, true)
	return tasks
}

// SetTaskDone changes the completion state of a task line in place.
func SetTaskDone(blocks []Node, id string, done bool) bool {
	for i := range blocks {
		node := &blocks[i]
		if markerID(*node) == id {
			var attrs map[string]any
			if json.Unmarshal(node.Attrs, &attrs) != nil {
				return false
			}
			attrs["done"] = done
			raw, _ := json.Marshal(attrs)
			node.Attrs = raw
			return true
		}
		if SetTaskDone(node.Content, id, done) {
			return true
		}
	}
	return false
}

// RenewTasks gives every task line a new ID, as for a copied note.
func RenewTasks(blocks []Node) {
	for i := range blocks {
		node := &blocks[i]
		if markerID(*node) != "" {
			var attrs map[string]any
			_ = json.Unmarshal(node.Attrs, &attrs)
			attrs["taskId"] = uuid.NewString()
			attrs["done"] = false
			node.Attrs, _ = json.Marshal(attrs)
		}
		RenewTasks(node.Content)
	}
}

// A list task owns the blocks in its list item. Other task markers own just
// their paragraph (including paragraphs in table cells).
func TaskBlocks(blocks []Node, id string) []Node {
	for i, block := range blocks {
		if block.Type == "listItem" && len(block.Content) > 0 && markerID(block.Content[0]) == id {
			return block.Content
		}
		if markerID(block) == id {
			return blocks[i : i+1]
		}
		if body := TaskBlocks(block.Content, id); body != nil {
			return body
		}
	}
	return nil
}

// Text renders the saved document without opening links or attachment files.
// Within a selected task, nested tasks are separate cards.
func Text(blocks []Node, taskID string) string {
	return renderText(blocks, taskID, false)
}

// ReferenceText renders a referenced note or note task for Agents, keeping
// session/run anchors on conversationLink nodes so read_chat_context can fetch
// surrounding historical dialogue on demand.
func ReferenceText(blocks []Node, taskID string) string {
	return renderText(blocks, taskID, true)
}

func renderText(blocks []Node, taskID string, includeSessionAnchors bool) string {
	var out strings.Builder
	var write func([]Node)
	write = func(nodes []Node) {
		for _, node := range nodes {
			if taskID != "" {
				title := node
				if node.Type == "listItem" && len(node.Content) > 0 {
					title = node.Content[0]
				}
				if id := markerID(title); id != "" && id != taskID {
					continue
				}
			}
			switch node.Type {
			case "text":
				out.WriteString(node.Text)
				for _, mark := range node.Marks {
					var link struct{ Href string }
					if mark.Type == "link" && json.Unmarshal(mark.Attrs, &link) == nil && link.Href != node.Text {
						out.WriteString(" (" + link.Href + ")")
					}
				}
			case "noteWhiteboard":
				var attrs struct{ Title string }
				_ = json.Unmarshal(node.Attrs, &attrs)
				out.WriteString("[Whiteboard: " + attrs.Title + "]\n")
			case "agentMention", "noteAsset", "noteLink", "conversationLink":
				var attrs struct {
					ID    string `json:"id"`
					RunID string `json:"runId"`
					Label string `json:"label"`
					Name  string `json:"name"`
				}
				_ = json.Unmarshal(node.Attrs, &attrs)
				if node.Type == "noteAsset" {
					out.WriteString("[" + attrs.Name + "]")
				} else {
					out.WriteString("@" + attrs.Label)
					if includeSessionAnchors && node.Type == "conversationLink" && IDPattern.MatchString(attrs.ID) {
						if IDPattern.MatchString(attrs.RunID) {
							out.WriteString(" [session:" + attrs.ID + " run:" + attrs.RunID + "]")
						} else {
							out.WriteString(" [session:" + attrs.ID + "]")
						}
					}
				}
			case "hardBreak":
				out.WriteByte('\n')
			default:
				write(node.Content)
				switch node.Type {
				case "paragraph", "heading", "codeBlock", "horizontalRule":
					out.WriteByte('\n')
				}
			}
		}
	}
	write(blocks)
	return strings.TrimRight(out.String(), "\n")
}

func appendInlineTitle(out *strings.Builder, inline Node) {
	out.WriteString(inline.Text)
	switch inline.Type {
	case "hardBreak":
		out.WriteByte(' ')
	case "conversationLink":
		var attrs struct{ Label string }
		if len(inline.Attrs) > 0 && json.Unmarshal(inline.Attrs, &attrs) == nil {
			if label := strings.TrimSpace(attrs.Label); label != "" {
				out.WriteByte('@')
				out.WriteString(label)
			}
		}
	}
}

func collectNodeIDs(blocks []Node, nodeType string) []string {
	seen := map[string]bool{}
	var ids []string
	var visit func([]Node)
	visit = func(nodes []Node) {
		for _, node := range nodes {
			if node.Type == nodeType {
				var attrs struct{ ID string }
				if json.Unmarshal(node.Attrs, &attrs) == nil && IDPattern.MatchString(attrs.ID) && !seen[attrs.ID] {
					ids = append(ids, attrs.ID)
					seen[attrs.ID] = true
				}
			}
			visit(node.Content)
		}
	}
	visit(blocks)
	return ids
}

func Links(blocks []Node) []string {
	return collectNodeIDs(blocks, "noteLink")
}

// SessionLinks lists unique conversation session IDs referenced via conversationLink nodes.
func SessionLinks(blocks []Node) []string {
	return collectNodeIDs(blocks, "conversationLink")
}
