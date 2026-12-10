package app

import (
	"slices"
	"testing"

	"lever/internal/model"
	"lever/internal/notes"
)

func TestTaskNotesIndexConversationLinks(t *testing.T) {
	a := openForStarterAgentTest(t, t.TempDir())
	ctx := t.Context()

	noteID := "11111111-1111-4111-8111-111111111111"
	sessionA := "22222222-2222-4222-8222-222222222222"
	sessionB := "33333333-3333-4333-8333-333333333333"
	taskID := "44444444-4444-4444-8444-444444444444"

	initial := "- [ ] [@Deferred API work](lever-session:" + sessionA + ") <!-- lever:task=" + taskID + " -->\n\nNotes section"
	created, err := a.CreateTaskNote(ctx, model.TaskNote{
		ID:       noteID,
		Title:    "Backlog",
		Markdown: initial,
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

	tasks := notes.Tasks(created.Markdown)
	if len(tasks) != 1 || tasks[0].Title != "@Deferred API work" {
		t.Fatalf("notes.Tasks() = %+v, want title @Deferred API work", tasks)
	}
	snap, err := a.WorksSnapshot(ctx)
	if err != nil {
		t.Fatalf("WorksSnapshot: %v", err)
	}
	if got := findNote(snap.Notes); got == nil || got.TaskStats == nil || got.TaskStats.Total != 1 {
		t.Fatalf("WorksSnapshot().Notes = %+v, want TaskStats.Total == 1", got)
	}

	// Simulate an edit to the first task line while concurrently appending another conversationLink against base.
	edited := "- [ ] [@Deferred API work](lever-session:" + sessionA + ") waiting on schema <!-- lever:task=" + taskID + " -->\n\nNotes section"
	if _, err := a.SaveTaskNote(ctx, noteID, model.TaskNote{
		ID:       noteID,
		Title:    "Backlog",
		Version:  created.Version,
		Markdown: edited,
	}); err != nil {
		t.Fatalf("SaveTaskNote edited: %v", err)
	}

	appended := initial + "\n\n[@Followup chat](lever-session:" + sessionB + ")"
	if _, err := a.SaveTaskNote(ctx, noteID, model.TaskNote{
		ID:       noteID,
		Title:    "Backlog",
		Version:  created.Version,
		Markdown: appended,
		Base:     &model.TaskNoteBase{Title: "Backlog", Markdown: initial},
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
