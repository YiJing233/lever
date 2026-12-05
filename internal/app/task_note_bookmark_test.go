package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"lever/internal/model"
)

func TestBookmarkNoteSettingAndSnapshot(t *testing.T) {
	a := openForStarterAgentTest(t, t.TempDir())
	ctx := t.Context()

	got, err := a.BookmarkNote(ctx)
	if err != nil {
		t.Fatalf("BookmarkNote default: %v", err)
	}
	if got.NoteID != "" {
		t.Fatalf("default BookmarkNote = %+v, want empty", got)
	}

	if _, err := a.SaveBookmarkNote(ctx, model.BookmarkNoteSettings{NoteID: "not-a-uuid"}); err == nil {
		t.Fatal("expected error for invalid UUID")
	}
	if _, err := a.SaveBookmarkNote(ctx, model.BookmarkNoteSettings{NoteID: "11111111-1111-4111-8111-111111111111"}); err == nil {
		t.Fatal("expected error for missing note")
	}

	noteID := "11111111-1111-4111-8111-111111111111"
	doc := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`)
	created, err := a.CreateTaskNote(ctx, model.TaskNote{
		ID:      noteID,
		Title:   "Bookmarks",
		Content: doc,
	})
	if err != nil {
		t.Fatalf("CreateTaskNote: %v", err)
	}

	// Raw Markdown source files cannot be set as the default bookmark note.
	mdPath := filepath.Join(a.notesDir, "raw.md")
	if err := os.WriteFile(mdPath, []byte("# raw\n"), 0o600); err != nil {
		t.Fatalf("write raw.md: %v", err)
	}
	summaries, err := a.TaskNotes(ctx)
	if err != nil {
		t.Fatalf("TaskNotes: %v", err)
	}
	var mdID string
	for _, s := range summaries {
		if s.Markdown {
			mdID = s.ID
		}
	}
	if mdID == "" {
		t.Fatal("expected raw.md summary")
	}
	if _, err := a.SaveBookmarkNote(ctx, model.BookmarkNoteSettings{NoteID: mdID}); err == nil {
		t.Fatal("expected error for markdown source note")
	}

	// Archived note cannot be set as default bookmark note.
	archivedID := "22222222-2222-4222-8222-222222222222"
	if _, err := a.CreateTaskNote(ctx, model.TaskNote{ID: archivedID, Title: "Old", Content: doc}); err != nil {
		t.Fatalf("CreateTaskNote archived: %v", err)
	}
	if _, err := a.SetTaskNoteState(ctx, archivedID, model.TaskNoteArchived, created.Directory); err != nil {
		t.Fatalf("SetTaskNoteState archived: %v", err)
	}
	if _, err := a.SaveBookmarkNote(ctx, model.BookmarkNoteSettings{NoteID: archivedID}); err == nil {
		t.Fatal("expected error for archived note")
	}

	saved, err := a.SaveBookmarkNote(ctx, model.BookmarkNoteSettings{NoteID: noteID})
	if err != nil || saved.NoteID != noteID {
		t.Fatalf("SaveBookmarkNote = (%+v, %v), want %s", saved, err, noteID)
	}
	got, err = a.BookmarkNote(ctx)
	if err != nil || got.NoteID != noteID {
		t.Fatalf("BookmarkNote = (%+v, %v), want %s", got, err, noteID)
	}
	snap, err := a.WorksSnapshot(ctx)
	if err != nil {
		t.Fatalf("WorksSnapshot: %v", err)
	}
	if snap.BookmarkNoteID != noteID {
		t.Fatalf("WorksSnapshot.BookmarkNoteID = %q, want %q", snap.BookmarkNoteID, noteID)
	}

	cleared, err := a.SaveBookmarkNote(ctx, model.BookmarkNoteSettings{})
	if err != nil || cleared.NoteID != "" {
		t.Fatalf("clear SaveBookmarkNote = (%+v, %v), want empty", cleared, err)
	}
	snap, err = a.WorksSnapshot(ctx)
	if err != nil {
		t.Fatalf("WorksSnapshot after clear: %v", err)
	}
	if snap.BookmarkNoteID != "" {
		t.Fatalf("WorksSnapshot.BookmarkNoteID after clear = %q, want empty", snap.BookmarkNoteID)
	}
}
