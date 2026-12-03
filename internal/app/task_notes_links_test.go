package app

import (
	"encoding/json"
	"slices"
	"testing"

	"lever/internal/model"
)

func TestTaskNotesIndexConversationLinks(t *testing.T) {
	a := openForStarterAgentTest(t, t.TempDir())
	ctx := t.Context()

	noteID := "11111111-1111-4111-8111-111111111111"
	sessionA := "22222222-2222-4222-8222-222222222222"
	sessionB := "33333333-3333-4333-8333-333333333333"
	taskID := "44444444-4444-4444-8444-444444444444"

	initial := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","attrs":{"taskId":"` + taskID + `","done":false},"content":[{"type":"conversationLink","attrs":{"id":"` + sessionA + `","chatId":"55555555-5555-4555-8555-555555555555","kind":"topic","label":"Deferred API work","agentId":""}}]}]}`)
	created, err := a.CreateTaskNote(ctx, model.TaskNote{
		ID:      noteID,
		Title:   "Backlog",
		Content: initial,
	})
	if err != nil {
		t.Fatalf("CreateTaskNote: %v", err)
	}

	findNote := func(items []model.TaskNoteSummary) *model.TaskNoteSummary {
		for i := range items {
			if items[i].ID == noteID {
				return &items[i]
			}
		}
		return nil
	}

	summaries, err := a.TaskNotes(ctx)
	if err != nil {
		t.Fatalf("TaskNotes: %v", err)
	}
	if got := findNote(summaries); got == nil || !slices.Equal(got.SessionLinks, []string{sessionA}) {
		t.Fatalf("TaskNotes() note = %+v, want SessionLinks [%s]", got, sessionA)
	}

	snap, err := a.WorksSnapshot(ctx)
	if err != nil {
		t.Fatalf("WorksSnapshot: %v", err)
	}
	if len(snap.NoteTasks) != 1 || snap.NoteTasks[0].Title != "@Deferred API work" {
		t.Fatalf("WorksSnapshot().NoteTasks = %+v, want title @Deferred API work", snap.NoteTasks)
	}

	// Simulate an edit to the first paragraph while concurrently appending another conversationLink against base.
	edited := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","attrs":{"taskId":"` + taskID + `","done":false},"content":[{"type":"conversationLink","attrs":{"id":"` + sessionA + `","chatId":"55555555-5555-4555-8555-555555555555","kind":"topic","label":"Deferred API work","agentId":""}},{"type":"text","text":" waiting on schema"}]}]}`)
	if _, err := a.SaveTaskNote(ctx, noteID, model.TaskNote{
		ID:      noteID,
		Title:   "Backlog",
		Version: created.Version,
		Content: edited,
	}); err != nil {
		t.Fatalf("SaveTaskNote edited: %v", err)
	}

	appended := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","attrs":{"taskId":"` + taskID + `","done":false},"content":[{"type":"conversationLink","attrs":{"id":"` + sessionA + `","chatId":"55555555-5555-4555-8555-555555555555","kind":"topic","label":"Deferred API work","agentId":""}}]},{"type":"paragraph","content":[{"type":"conversationLink","attrs":{"id":"` + sessionB + `","chatId":"66666666-6666-4666-8666-666666666666","kind":"chat","label":"Followup chat","agentId":""}}]}]}`)
	if _, err := a.SaveTaskNote(ctx, noteID, model.TaskNote{
		ID:      noteID,
		Title:   "Backlog",
		Version: created.Version,
		Content: appended,
		Base:    &model.TaskNoteBase{Title: "Backlog", Content: initial},
	}); err != nil {
		t.Fatalf("SaveTaskNote merged append: %v", err)
	}

	summaries, err = a.TaskNotes(ctx)
	if err != nil {
		t.Fatalf("TaskNotes after merge: %v", err)
	}
	if got := findNote(summaries); got == nil || !slices.Equal(got.SessionLinks, []string{sessionA, sessionB}) {
		t.Fatalf("TaskNotes() after merge = %+v, want SessionLinks [%s %s]", got, sessionA, sessionB)
	}
}
