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
	if !merged.Merged {
		t.Fatalf("expected merged=true when concurrent desktop edit was combined")
	}
	if desktopSaved.Merged {
		t.Fatalf("expected merged=false on uncontested save")
	}
	raw := string(merged.Content)
	if !strings.Contains(raw, `"done":true`) || !strings.Contains(raw, `"refined"`) || !strings.Contains(raw, `"added on ios"`) {
		t.Fatalf("merged content missing expected changes: %s", raw)
	}
}

func TestTaskNoteMutationIdempotencyAndVersionedEvent(t *testing.T) {
	dir := t.TempDir()
	a := openForStarterAgentTest(t, dir)
	ctx := t.Context()

	noteID := "33333333-3333-4333-8333-333333333333"
	initContent := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"hello"}]}]}`)
	v1Content := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"hello world"}]}]}`)
	v2Content := json.RawMessage(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"hello world!"}]}]}`)

	created, err := a.CreateTaskNote(ctx, model.TaskNote{
		ID:         noteID,
		Title:      "Draft",
		Content:    initContent,
		MutationID: "mut-create-1",
	})
	if err != nil {
		t.Fatalf("CreateTaskNote: %v", err)
	}
	if created.Merged || created.MutationID != "" {
		t.Fatalf("unexpected create response flags: merged=%v mutationId=%q", created.Merged, created.MutationID)
	}

	// Retry same create mutationId after a dropped ACK must succeed idempotently.
	retriedCreate, err := a.CreateTaskNote(ctx, model.TaskNote{
		ID:         noteID,
		Title:      "Draft",
		Content:    initContent,
		MutationID: "mut-create-1",
	})
	if err != nil {
		t.Fatalf("CreateTaskNote retry: %v", err)
	}
	if retriedCreate.Version != created.Version {
		t.Fatalf("expected idempotent create version %s, got %s", created.Version, retriedCreate.Version)
	}

	saved1, err := a.SaveTaskNote(ctx, noteID, model.TaskNote{
		ID:         noteID,
		Title:      "Draft",
		Version:    created.Version,
		Content:    v1Content,
		MutationID: "mut-save-1",
		Base: &model.TaskNoteBase{
			Title:   created.Title,
			Content: created.Content,
		},
	})
	if err != nil {
		t.Fatalf("SaveTaskNote v1: %v", err)
	}
	if saved1.Merged {
		t.Fatalf("expected merged=false for normal save")
	}

	// Even after another edit advances the file to v2, retrying mut-save-1
	// (e.g. from a dropped ACK) returns saved1 idempotently instead of 409.
	saved2, err := a.SaveTaskNote(ctx, noteID, model.TaskNote{
		ID:         noteID,
		Title:      "Draft",
		Version:    saved1.Version,
		Content:    v2Content,
		MutationID: "mut-save-2",
	})
	if err != nil {
		t.Fatalf("SaveTaskNote v2: %v", err)
	}
	retriedSave1, err := a.SaveTaskNote(ctx, noteID, model.TaskNote{
		ID:         noteID,
		Title:      "Draft",
		Version:    created.Version,
		Content:    v1Content,
		MutationID: "mut-save-1",
	})
	if err != nil {
		t.Fatalf("SaveTaskNote mut-save-1 retry: %v", err)
	}
	if retriedSave1.Version != saved1.Version {
		t.Fatalf("expected idempotent save version %s, got %s", saved1.Version, retriedSave1.Version)
	}

	// Verify latest task-note event carries TaskNoteVersion == saved2.Version.
	page, err := a.Store.ReplayPage(ctx, 0)
	if err != nil {
		t.Fatalf("ReplayPage: %v", err)
	}
	var lastNoteEvent *model.Event
	for i := range page.Events {
		if page.Events[i].Type == "task-note" && page.Events[i].TaskNoteID == noteID {
			ev := page.Events[i]
			lastNoteEvent = &ev
		}
	}
	if lastNoteEvent == nil || lastNoteEvent.TaskNoteVersion != saved2.Version {
		t.Fatalf("expected task-note event with version %s, got %+v", saved2.Version, lastNoteEvent)
	}
}
