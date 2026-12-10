package app

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"lever/internal/model"
	"lever/internal/notes"
	"lever/internal/store"
)

// Note-backed and SQLite-backed suggestions load independently. An offline
// Notes folder must not hide other Kanban items or workspace files.
func (a *App) NoteReferences(ctx context.Context) ([]model.Reference, error) {
	a.notesMu.Lock()
	defer a.notesMu.Unlock()
	catalog, err := a.readNotes(ctx)
	if err != nil {
		return nil, err
	}
	refs := []model.Reference{}
	for _, summary := range catalog.summaries {
		if summary.State != model.TaskNoteDeleted && summary.Conflict == "" {
			note := catalog.notes[summary.ID]
			refs = append(refs, model.Reference{Kind: "note", ID: note.ID, Name: note.Title, Description: note.Project})
		}
	}
	for id, task := range catalog.tasks {
		if !task.Deleted && task.Title != "" && catalog.conflicts[task.NoteID] == nil {
			refs = append(refs, model.Reference{Kind: "noteTask", ID: id, Name: referenceTitle(task.Title), Description: catalog.notes[task.NoteID].Title})
		}
	}
	if len(refs) == 0 && catalog.unavailable != nil {
		return nil, catalog.unavailable
	}
	slices.SortFunc(refs, func(a, b model.Reference) int {
		if a.Name == b.Name {
			return strings.Compare(a.ID, b.ID)
		}
		return strings.Compare(a.Name, b.Name)
	})
	return refs, nil
}

func referenceTitle(text string) string {
	runes := []rune(text)
	if len(runes) > 160 {
		return string(runes[:159]) + "…"
	}
	return text
}

func (a *App) BoardReferences(ctx context.Context) ([]model.Reference, error) {
	refs, err := store.List[model.Reference](ctx, a.Store.ReadDB(), `SELECT json_object(
		'kind','workItem','id',i.id,'name',i.title,'description',json_extract(a.data,'$.name'))
		FROM issues i LEFT JOIN agents a ON a.id=i.assignee_agent_id
		WHERE i.source_kind='manual' AND i.deleted=0 ORDER BY i.rowid DESC`)
	if err != nil {
		return nil, err
	}
	issues, err := a.Issues(ctx)
	if err != nil {
		return nil, err
	}
	for _, iss := range issues {
		if iss.SourceKind == model.IssueSourceExternal {
			refs = append(refs, model.Reference{Kind: "externalTask", ID: iss.ID, Name: referenceTitle(iss.Title), Description: strings.TrimSpace(iss.Project + " " + iss.ExternalRef)})
		}
	}
	automations, err := store.List[model.Reference](ctx, a.Store.ReadDB(), `SELECT json_object('kind','automationTask','id',ar.id,'name',ar.name)
		FROM automation_runs ar WHERE ar.work_item=1 AND ar.run_id IS NOT NULL
		AND NOT EXISTS(SELECT 1 FROM issues i WHERE i.id=ar.id AND i.deleted=1) ORDER BY ar.rowid DESC`)
	return append(refs, automations...), err
}

func isNoteReference(ref model.Reference) bool { return ref.Kind == "note" || ref.Kind == "noteTask" }

func isDocumentReference(ref model.Reference) bool {
	return isNoteReference(ref) || ref.Kind == "workItem" || ref.Kind == "externalTask" || ref.Kind == "automationTask" || ref.Kind == "externalContext"
}

func (catalog noteCatalog) referencedNote(ref model.Reference) (model.TaskNote, error) {
	id := ref.ID
	if ref.Kind == "noteTask" {
		id = catalog.tasks[id].NoteID
	}
	note, err := catalog.lookupNote(id)
	if err != nil || note.State == model.TaskNoteDeleted {
		return model.TaskNote{}, invalid("Referenced note or task is unavailable: " + ref.Name)
	}
	return note, nil
}

// Take the filesystem snapshot before the message's SQLite transaction. Note
// saves take notesMu before writing SQLite. An accepted command can be replayed
// even after its note has been deleted.
func (a *App) validateNoteReferences(ctx context.Context, refs []model.Reference) error {
	if slices.ContainsFunc(refs, isNoteReference) {
		a.notesMu.Lock()
		catalog, err := a.readNotes(ctx)
		if err != nil {
			a.notesMu.Unlock()
			return err
		}
		for _, ref := range refs {
			if isNoteReference(ref) {
				if _, err := catalog.referencedNote(ref); err != nil {
					a.notesMu.Unlock()
					return err
				}
			}
		}
		a.notesMu.Unlock()
	}
	return a.validateExternalReferences(ctx, refs)
}

type ReadReferenceInput struct {
	Kind   string `json:"kind" jsonschema:"Reference kind supplied in the current message"`
	ID     string `json:"id" jsonschema:"Reference ID supplied in the current message"`
	Offset int    `json:"offset,omitempty" jsonschema:"UTF-8 byte offset returned as nextOffset"`
}

type ReferencePage struct {
	Title           string `json:"title"`
	Text            string `json:"text"`
	Done            *bool  `json:"done,omitempty"`
	AssigneeAgentID string `json:"assigneeAgentId,omitempty"`
	State           string `json:"state,omitempty"`
	NextOffset      int    `json:"nextOffset,omitempty"`
}

func (a *App) readReference(ctx context.Context, refs []model.Reference, in ReadReferenceInput) (ReferencePage, error) {
	i := slices.IndexFunc(refs, func(ref model.Reference) bool {
		return ref.ID == in.ID && ref.Kind == in.Kind && isDocumentReference(ref)
	})
	if i < 0 {
		return ReferencePage{}, invalid("This source was not referenced in the current message")
	}
	page, err := a.referenceContent(ctx, refs[i])
	if errors.Is(err, sql.ErrNoRows) {
		return ReferencePage{}, invalid("The referenced source is unavailable")
	}
	if err != nil {
		return ReferencePage{}, err
	}
	body := page.Text
	if in.Offset < 0 || in.Offset > len(body) || (in.Offset < len(body) && !utf8.RuneStart(body[in.Offset])) {
		return ReferencePage{}, invalid("Invalid reference offset")
	}
	end := contextTextEnd(body, in.Offset, contextTextBytes)
	page.Title = referenceTitle(page.Title)
	page.Text = body[in.Offset:end]
	if end < len(body) {
		page.NextOffset = end
	}
	return page, nil
}

func (a *App) referenceContent(ctx context.Context, ref model.Reference) (ReferencePage, error) {
	switch ref.Kind {
	case "workItem":
		item, err := a.Issue(ctx, ref.ID)
		if err == nil && item.SourceKind != model.IssueSourceManual {
			return ReferencePage{}, sql.ErrNoRows
		}
		return ReferencePage{Title: item.Title, Text: item.Body, Done: &item.Done, AssigneeAgentID: item.AssigneeAgentID}, err
	case "externalTask":
		item, err := a.Issue(ctx, ref.ID)
		if err == nil && item.SourceKind != model.IssueSourceExternal {
			return ReferencePage{}, sql.ErrNoRows
		}
		return ReferencePage{Title: item.Title, Text: taskMessage(item.Body, item.ExternalURL), Done: &item.Done, State: item.ExternalState}, err
	case "automationTask":
		var page ReferencePage
		err := a.Store.DB.QueryRowContext(ctx, "SELECT ar.name,r.status,ar.done,r.agent_id"+automationRunJoin+" WHERE ar.id=? AND ar.work_item=1 AND r.id IS NOT NULL", ref.ID).Scan(&page.Title, &page.State, &page.Done, &page.AssigneeAgentID)
		return page, err
	case "externalContext":
		doc, err := a.ReadResourceDocument(ctx, model.ResourceReadInput{ID: ref.ID, Limit: 128 << 10})
		return ReferencePage{Title: doc.Title, Text: doc.Text}, err
	}
	a.notesMu.Lock()
	defer a.notesMu.Unlock()
	catalog, err := a.readNotes(ctx)
	if err != nil {
		return ReferencePage{}, err
	}
	note, err := catalog.referencedNote(ref)
	if err != nil {
		return ReferencePage{}, err
	}
	if ref.Kind == "noteTask" {
		task := catalog.tasks[ref.ID]
		return ReferencePage{Title: task.Title, Text: notes.ReferenceText(note.Markdown, ref.ID), Done: &task.Done}, nil
	}
	return ReferencePage{Title: note.Title, Text: notes.ReferenceText(note.Markdown, "")}, nil
}

// noteReferencesSession reports whether sessionID is linked via a
// conversationLink node inside any note or noteTask explicitly referenced in
// refs. Callers must invoke this before opening a SQLite transaction to match
// Lever's notesMu -> SQLite lock order.
func (a *App) noteReferencesSession(ctx context.Context, refs []model.Reference, sessionID string) bool {
	if !notes.IDPattern.MatchString(sessionID) || !slices.ContainsFunc(refs, isNoteReference) {
		return false
	}
	a.notesMu.Lock()
	defer a.notesMu.Unlock()
	catalog, err := a.readNotes(ctx)
	if err != nil {
		return false
	}
	for _, ref := range refs {
		if !isNoteReference(ref) {
			continue
		}
		note, err := catalog.referencedNote(ref)
		if err != nil {
			continue
		}
		md := note.Markdown
		if ref.Kind == "noteTask" {
			md = notes.TaskSection(note.Markdown, ref.ID)
		}
		if slices.Contains(notes.SessionLinks(md), sessionID) {
			return true
		}
	}
	return false
}
