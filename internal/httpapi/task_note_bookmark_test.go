package httpapi_test

import (
	"encoding/json"
	"strings"
	"testing"

	"lever/internal/app"
	"lever/internal/model"
	"lever/internal/remoteproto"
)

func TestBookmarkNoteEndpointAndMailboxAllowlist(t *testing.T) {
	if !remoteproto.MailboxAllows("PUT", "/tasks/notes/bookmark") {
		t.Fatal("expected offline mailbox to allow PUT /tasks/notes/bookmark")
	}
	if !remoteproto.MailboxWritesNotes("/tasks/notes/bookmark") {
		t.Fatal("expected PUT /tasks/notes/bookmark to require writable notes grant")
	}

	f := newFixture(t)
	var settings model.BookmarkNoteSettings
	f.request("GET", "/tasks/notes/bookmark", nil, 200, &settings)
	if settings.NoteID != "" {
		t.Fatalf("initial bookmark setting = %+v, want empty", settings)
	}

	var note model.TaskNote
	f.request("POST", "/tasks/notes", model.TaskNoteSummary{ID: app.ID(), Title: "Bookmarks"}, 200, &note)
	f.request("PUT", "/tasks/notes/bookmark", model.BookmarkNoteSettings{NoteID: note.ID}, 200, &settings)
	if settings.NoteID != note.ID {
		t.Fatalf("saved bookmark setting = %+v, want %s", settings, note.ID)
	}

	var snap model.WorksSnapshot
	f.request("GET", "/tasks/snapshot", nil, 200, &snap)
	if snap.BookmarkNoteID != note.ID {
		t.Fatalf("snapshot bookmarkNoteId = %q, want %q", snap.BookmarkNoteID, note.ID)
	}

	var cleared model.BookmarkNoteSettings
	f.request("PUT", "/tasks/notes/bookmark", model.BookmarkNoteSettings{}, 200, &cleared)
	if cleared.NoteID != "" {
		t.Fatalf("cleared bookmark setting = %+v, want empty", cleared)
	}
	var after model.BookmarkNoteSettings
	f.request("GET", "/tasks/notes/bookmark", nil, 200, &after)
	if after.NoteID != "" {
		t.Fatalf("GET after clear = %+v, want empty", after)
	}
}

func TestReferencedNoteUnlocksLinkedConversationContext(t *testing.T) {
	f := newFixture(t)
	source := f.chat(f.agent("codex"))
	dest := f.chat(f.agent("codex"))

	taskRun := f.wait(f.send(source.ID, "topic", "", "remembered inside task clip").ID, "completed")
	otherRun := f.wait(f.send(source.ID, "topic", "", "remembered in another section").ID, "completed")
	privateRun := f.wait(f.send(source.ID, "topic", "", "unreferenced private topic").ID, "completed")

	taskID := app.ID()
	noteID := app.ID()
	content := json.RawMessage(`{"type":"doc","content":[` +
		`{"type":"bulletList","content":[{"type":"listItem","content":[` +
		`{"type":"paragraph","attrs":{"taskId":"` + taskID + `","done":false},"content":[` +
		`{"type":"conversationLink","attrs":{"id":"` + taskRun.SessionID + `","chatId":"` + source.ID + `","kind":"topic","label":"Task clip","agentId":"","runId":"` + taskRun.ID + `","role":"assistant"}},` +
		`{"type":"text","text":" revisit later"}` +
		`]},` +
		`{"type":"blockquote","content":[{"type":"paragraph","content":[{"type":"text","text":"key insight"}]}]}` +
		`]}]},` +
		`{"type":"paragraph","content":[` +
		`{"type":"conversationLink","attrs":{"id":"` + otherRun.SessionID + `","chatId":"` + source.ID + `","kind":"topic","label":"Other clip","agentId":"","runId":"` + otherRun.ID + `","role":"assistant"}}` +
		`]}` +
		`]}`)
	var note model.TaskNote
	f.request("POST", "/tasks/notes", model.TaskNote{ID: noteID, Title: "Bookmarks", Content: content}, 200, &note)

	readRef := func(kind, id string) historyCall {
		return historyCall{Name: "read_reference", Arguments: map[string]any{"kind": kind, "id": id}}
	}
	readCtx := func(sessionID, runID string) historyCall {
		return historyCall{
			Name: "read_chat_context",
			Arguments: map[string]any{
				"target": sessionID,
				"anchor": map[string]any{"runId": runID},
			},
		}
	}

	// Referencing the whole note exposes both session/run anchors and unlocks both linked sessions,
	// while still blocking unreferenced conversations.
	_, gotNote, _ := referencedHistoryTurn(
		f, dest.ID, "main",
		[]model.Reference{{Kind: "note", ID: noteID, Name: "Bookmarks"}},
		readRef("note", noteID),
		readCtx(taskRun.SessionID, taskRun.ID),
		readCtx(otherRun.SessionID, otherRun.ID),
		readCtx(privateRun.SessionID, privateRun.ID),
	)
	wantAnchor := "[session:" + taskRun.SessionID + " run:" + taskRun.ID + "]"
	if !strings.Contains(gotNote[0].Body.Text, wantAnchor) {
		t.Fatalf("read_reference output = %q, want anchor %s", gotNote[0].Body.Text, wantAnchor)
	}
	if gotNote[1].Error != "" || len(gotNote[1].Body.Messages) == 0 {
		t.Fatalf("expected task-linked session readable via note ref, got %+v", gotNote[1])
	}
	if gotNote[2].Error != "" || len(gotNote[2].Body.Messages) == 0 {
		t.Fatalf("expected second linked session readable via note ref, got %+v", gotNote[2])
	}
	if gotNote[3].Error == "" {
		t.Fatalf("expected unreferenced session to remain blocked, got %+v", gotNote[3])
	}

	// Referencing only the noteTask unlocks ONLY the session linked inside that task's listItem.
	_, gotTask, _ := referencedHistoryTurn(
		f, dest.ID, "main",
		[]model.Reference{{Kind: "noteTask", ID: taskID, Name: "revisit later"}},
		readCtx(taskRun.SessionID, taskRun.ID),
		readCtx(otherRun.SessionID, otherRun.ID),
	)
	if gotTask[0].Error != "" || len(gotTask[0].Body.Messages) == 0 {
		t.Fatalf("expected task-linked session readable via noteTask ref, got %+v", gotTask[0])
	}
	if gotTask[1].Error == "" {
		t.Fatalf("expected sibling-section session to remain blocked via noteTask ref, got %+v", gotTask[1])
	}
}
