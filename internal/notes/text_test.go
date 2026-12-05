package notes

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestSessionLinksAndTextAndTaskTitles(t *testing.T) {
	sessionA := "11111111-1111-4111-8111-111111111111"
	sessionB := "22222222-2222-4222-8222-222222222222"
	noteA := "33333333-3333-4333-8333-333333333333"
	agentA := "44444444-4444-4444-8444-444444444444"
	taskOnlyLink := "55555555-5555-4555-8555-555555555555"
	taskWithAgent := "66666666-6666-4666-8666-666666666666"

	mustAttrs := func(v any) Attributes {
		t.Helper()
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return Attributes(raw)
	}

	blocks := []Node{
		{
			Type:  "paragraph",
			Attrs: mustAttrs(map[string]any{"taskId": taskOnlyLink, "done": false}),
			Content: []Node{
				{
					Type:  "conversationLink",
					Attrs: mustAttrs(map[string]any{"id": sessionA, "kind": "topic", "label": "Payment refactor"}),
				},
			},
		},
		{
			Type: "bulletList",
			Content: []Node{
				{
					Type: "listItem",
					Content: []Node{
						{
							Type:  "paragraph",
							Attrs: mustAttrs(map[string]any{"taskId": taskWithAgent, "done": false}),
							Content: []Node{
								{Type: "text", Text: "Follow up "},
								{
									Type:  "conversationLink",
									Attrs: mustAttrs(map[string]any{"id": sessionB, "kind": "chat", "label": "API spec"}),
								},
								{Type: "text", Text: " "},
								{
									Type:  "agentMention",
									Attrs: mustAttrs(map[string]any{"agentId": agentA, "label": "Architect"}),
								},
								{
									Type:  "conversationLink",
									Attrs: mustAttrs(map[string]any{"id": sessionA, "kind": "topic", "label": "Payment refactor"}),
								},
								{
									Type:  "conversationLink",
									Attrs: mustAttrs(map[string]any{"id": "not-a-uuid", "kind": "topic", "label": "Invalid"}),
								},
								{
									Type:  "noteLink",
									Attrs: mustAttrs(map[string]any{"id": noteA, "label": "Design doc"}),
								},
							},
						},
					},
				},
			},
		},
	}

	gotSessions := SessionLinks(blocks)
	wantSessions := []string{sessionA, sessionB}
	if !slices.Equal(gotSessions, wantSessions) {
		t.Fatalf("SessionLinks() = %v, want %v", gotSessions, wantSessions)
	}

	gotNotes := Links(blocks)
	if !slices.Equal(gotNotes, []string{noteA}) {
		t.Fatalf("Links() = %v, want [%s]", gotNotes, noteA)
	}

	markers, err := Markers(blocks)
	if err != nil {
		t.Fatalf("Markers() error = %v", err)
	}
	if got := markers[taskOnlyLink].Title; got != "@Payment refactor" {
		t.Fatalf("Markers()[taskOnlyLink].Title = %q, want %q", got, "@Payment refactor")
	}

	tasks := Tasks(blocks)
	if len(tasks) != 2 {
		t.Fatalf("len(Tasks()) = %d, want 2 (%+v)", len(tasks), tasks)
	}
	if tasks[0].Title != "@Payment refactor" || tasks[0].AgentID != "" {
		t.Fatalf("tasks[0] = %+v, want title @Payment refactor and empty agent", tasks[0])
	}
	if tasks[1].AgentID != agentA {
		t.Fatalf("tasks[1].AgentID = %q, want %q (conversationLink must not override agentMention)", tasks[1].AgentID, agentA)
	}
	if want := "Follow up @API spec @Payment refactor@Invalid"; tasks[1].Title != want {
		t.Fatalf("tasks[1].Title = %q, want %q", tasks[1].Title, want)
	}

	rendered := Text(blocks, taskOnlyLink)
	if rendered != "@Payment refactor" {
		t.Fatalf("Text(taskOnlyLink) = %q, want %q", rendered, "@Payment refactor")
	}
}

func TestReferenceTextIncludesConversationAnchors(t *testing.T) {
	sessionA := "11111111-1111-4111-8111-111111111111"
	runA := "77777777-7777-4777-8777-777777777777"
	sessionB := "22222222-2222-4222-8222-222222222222"

	mustAttrs := func(v any) Attributes {
		t.Helper()
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return Attributes(raw)
	}

	blocks := []Node{
		{
			Type: "blockquote",
			Content: []Node{
				{Type: "paragraph", Content: []Node{{Type: "text", Text: "Defer migration until v2."}}},
			},
		},
		{
			Type: "paragraph",
			Content: []Node{
				{
					Type: "conversationLink",
					Attrs: mustAttrs(map[string]any{
						"id":    sessionA,
						"runId": runA,
						"role":  "assistant",
						"kind":  "topic",
						"label": "Schema plan",
					}),
				},
				{Type: "text", Text: " and "},
				{
					Type: "conversationLink",
					Attrs: mustAttrs(map[string]any{
						"id":    sessionB,
						"runId": "not-a-uuid",
						"kind":  "chat",
						"label": "Main chat",
					}),
				},
				{Type: "text", Text: " and "},
				{
					Type: "conversationLink",
					Attrs: mustAttrs(map[string]any{
						"id":    "invalid",
						"kind":  "topic",
						"label": "Broken",
					}),
				},
			},
		},
	}

	plain := Text(blocks, "")
	wantPlain := "Defer migration until v2.\n@Schema plan and @Main chat and @Broken"
	if plain != wantPlain {
		t.Fatalf("Text() = %q, want %q", plain, wantPlain)
	}

	ref := ReferenceText(blocks, "")
	wantRef := "Defer migration until v2.\n@Schema plan [session:" + sessionA + " run:" + runA + "] and @Main chat [session:" + sessionB + "] and @Broken"
	if ref != wantRef {
		t.Fatalf("ReferenceText() = %q, want %q", ref, wantRef)
	}
}
