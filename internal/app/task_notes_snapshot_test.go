package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lever/internal/model"
)

func TestWorksSnapshotMetadataBrokenNotesAndThreeWayMerge(t *testing.T) {
	dir := t.TempDir()
	a := openForStarterAgentTest(t, dir)
	ctx := t.Context()

	noteID := "11111111-1111-4111-8111-111111111111"
	taskID := "22222222-2222-4222-8222-222222222222"
	baseContent := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","attrs":{"taskId":"` + taskID + `","done":false},"content":[{"type":"text","text":"initial"}]}]}`)

	created, err := a.CreateTaskNote(ctx, model.TaskNote{
		ID:      noteID,
		Title:   "Sprint Plan",
		Content: baseContent,
	})
	if err != nil {
		t.Fatalf("CreateTaskNote: %v", err)
	}

	// Write a broken XML note in the same library and verify WorksSnapshot surfaces it in NotesError.
	if err := os.WriteFile(filepath.Join(a.notesDir, "corrupt.xml"), []byte("<lever-note broken"), 0o644); err != nil {
		t.Fatalf("write corrupt xml: %v", err)
	}
	snap, err := a.WorksSnapshot(ctx)
	if err != nil {
		t.Fatalf("WorksSnapshot: %v", err)
	}
	var found *model.TaskNoteSummary
	for i := range snap.Notes {
		if snap.Notes[i].ID == noteID {
			found = &snap.Notes[i]
			break
		}
	}
	if found == nil || found.UpdatedAt <= 0 {
		t.Fatalf("expected note %s with positive UpdatedAt, got %+v", noteID, snap.Notes)
	}
	if !strings.Contains(snap.NotesError, "corrupt.xml") {
		t.Fatalf("expected NotesError to surface corrupt.xml, got %q", snap.NotesError)
	}

	// Simulate desktop editing wording while iOS toggles done and appends a paragraph against base.
	desktopContent := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","attrs":{"taskId":"` + taskID + `","done":false},"content":[{"type":"text","text":"refined"}]}]}`)
	desktopSaved, err := a.SaveTaskNote(ctx, noteID, model.TaskNote{
		ID:      noteID,
		Title:   "Sprint Plan",
		Version: created.Version,
		Content: desktopContent,
	})
	if err != nil {
		t.Fatalf("desktop SaveTaskNote: %v", err)
	}

	mobileContent := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","attrs":{"taskId":"` + taskID + `","done":true},"content":[{"type":"text","text":"initial"}]},{"type":"paragraph","content":[{"type":"text","text":"added on ios"}]}]}`)
	merged, err := a.SaveTaskNote(ctx, noteID, model.TaskNote{
		ID:      noteID,
		Title:   "Sprint Plan",
		Version: created.Version, // stale version, must trigger 3-way block merge
		Content: mobileContent,
		Base: &model.TaskNoteBase{
			Title:   created.Title,
			Project: created.Project,
			Content: created.Content,
		},
	})
	if err != nil {
		t.Fatalf("mobile 3-way SaveTaskNote failed: %v", err)
	}
	if merged.Version == desktopSaved.Version {
		t.Fatalf("expected merged version to advance beyond desktop version")
	}
	raw := string(merged.Content)
	if !strings.Contains(raw, `"done":true`) || !strings.Contains(raw, `"refined"`) || !strings.Contains(raw, `"added on ios"`) {
		t.Fatalf("merged content missing expected changes: %s", raw)
	}
}
