package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"lever/internal/analytics"
	"lever/internal/model"
	"lever/internal/notes"
	"lever/internal/store"
	"lever/internal/workspace"
)

var ErrTaskNoteVersion = errors.New("The task note has a newer version")

type noteCatalog struct {
	summaries   []model.TaskNoteSummary
	noteTasks   map[string][]notes.Task
	notes       map[string]model.TaskNote
	tasks       map[string]noteTask
	broken      map[string]error
	conflicts   map[string]error
	unavailable error
}

type parsedNote struct {
	info         fs.FileInfo
	links        []string
	sessionLinks []string
	note         model.TaskNote
	markers      map[string]notes.Marker
	tasks        []notes.Task
}

func (p parsedNote) matches(info fs.FileInfo) bool {
	return p.info != nil && os.SameFile(info, p.info) && info.Size() == p.info.Size() && info.ModTime().Equal(p.info.ModTime()) && info.Mode() == p.info.Mode()
}

type noteTask struct {
	Title   string `json:"-"`
	NoteID  string `json:"noteId"`
	Done    bool   `json:"done"`
	Deleted bool   `json:"deleted,omitempty"`
}

// The file library is authoritative. Every snapshot can be rebuilt after an
// external move or edit without updating the Chat database.
func (a *App) readNotes(ctx context.Context) (noteCatalog, error) {
	catalog := noteCatalog{
		summaries: []model.TaskNoteSummary{},
		notes:     map[string]model.TaskNote{},
		tasks:     map[string]noteTask{},
		broken:    map[string]error{},
		conflicts: map[string]error{},
		noteTasks: map[string][]notes.Task{},
	}
	root := a.notesDir
	files := make(map[string]parsedNote)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return fmt.Errorf("%w: %w", ErrTaskNotesUnavailable, err)
			}
			if !errors.Is(err, os.ErrNotExist) && catalog.unavailable == nil {
				catalog.unavailable = fmt.Errorf("%w: %w", ErrTaskNotesUnavailable, err)
			}
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == root {
			if !entry.IsDir() {
				return ErrTaskNotesUnavailable
			}
			return nil
		}
		if entry.IsDir() {
			if filepath.Dir(path) == root && taskNoteState(entry.Name()) != model.TaskNoteActive {
				return nil
			}
			if strings.HasPrefix(entry.Name(), ".") || strings.HasSuffix(entry.Name(), ".assets") {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || strings.HasPrefix(entry.Name(), ".") || (!strings.EqualFold(filepath.Ext(path), ".xml") && !markdownPath(path)) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if markdownPath(rel) && taskNoteState(rel) != model.TaskNoteActive {
			return nil
		}
		info, err := entry.Info()
		parsed := a.noteFiles[rel]
		if err == nil && !parsed.matches(info) {
			var file model.FileContent
			file, err = workspace.Read(root, rel)
			if err == nil {
				if markdownPath(rel) {
					parsed, err = decodeMarkdownNote(file)
				} else {
					parsed, err = decodeTaskNote(file)
				}
				if err != nil {
					catalog.broken[rel] = &Error{409, fmt.Sprintf("%s: %s", rel, err)}
					return nil
				}
				parsed.info = info
			}
		}
		if err != nil {
			catalog.broken[rel] = fmt.Errorf("%w: %w", ErrTaskNotesUnavailable, err)
			if catalog.unavailable == nil {
				catalog.unavailable = catalog.broken[rel]
			}
			return nil
		}
		files[rel] = parsed
		note := parsed.note
		note.Path = rel
		note.Directory = root
		note.State = taskNoteState(rel)
		if previous, exists := catalog.notes[note.ID]; exists {
			catalog.conflicts[note.ID] = conflict(fmt.Sprintf("Resolve the duplicate note files %q and %q in the Notes folder, then retry.", previous.Path, rel))
		} else {
			catalog.notes[note.ID] = note
			var updatedAt int64
			if parsed.info != nil {
				updatedAt = parsed.info.ModTime().UnixMilli()
			}
			catalog.summaries = append(catalog.summaries, model.TaskNoteSummary{
				ID: note.ID, Title: note.Title, Project: note.Project, Version: note.Version, UpdatedAt: updatedAt, State: note.State, Directory: root, Markdown: markdownPath(rel), Links: parsed.links, SessionLinks: parsed.sessionLinks,
			})
			catalog.noteTasks[note.ID] = parsed.tasks
		}
		for id, marker := range parsed.markers {
			if previous, exists := catalog.tasks[id]; exists {
				if previous.NoteID != note.ID {
					other := catalog.notes[previous.NoteID]
					issue := conflict(fmt.Sprintf("Resolve the duplicate task in %q and %q, then retry.", other.Path, rel))
					for _, noteID := range []string{other.ID, note.ID} {
						if catalog.conflicts[noteID] == nil {
							catalog.conflicts[noteID] = issue
						}
					}
				}
				continue
			}
			catalog.tasks[id] = noteTask{NoteID: note.ID, Title: marker.Title, Done: marker.Done, Deleted: note.State == model.TaskNoteDeleted}
		}
		return nil
	})
	if err == nil {
		a.noteFiles = files
	}
	for i := range catalog.summaries {
		summary := &catalog.summaries[i]
		if issue := catalog.conflicts[summary.ID]; issue != nil {
			// Conflicted copies have no authoritative lifecycle state.
			summary.State, summary.Conflict = model.TaskNoteActive, issue.Error()
		}
	}
	return catalog, err
}

func (catalog noteCatalog) lookupNote(id string) (model.TaskNote, error) {
	if err := catalog.conflicts[id]; err != nil {
		return model.TaskNote{}, err
	}
	if note, ok := catalog.notes[id]; ok {
		return note, nil
	}
	if catalog.unavailable != nil {
		return model.TaskNote{}, catalog.unavailable
	}
	return model.TaskNote{}, os.ErrNotExist
}

func decodeTaskNote(file model.FileContent) (parsedNote, error) {
	if file.Truncated {
		return parsedNote{}, errors.New("note exceeds the file size limit")
	}
	doc, err := notes.Decode(file.Content)
	if err != nil {
		return parsedNote{}, err
	}
	body, err := notes.Content(doc.Blocks)
	if err != nil {
		return parsedNote{}, err
	}
	if len(body) > notes.MaxContent {
		return parsedNote{}, errors.New("note content exceeds 1 MiB")
	}
	markers, err := notes.Markers(doc.Blocks)
	return parsedNote{
		note:         model.TaskNote{ID: doc.ID, Title: doc.Title, Project: doc.Project, Version: file.Version, Content: body},
		markers:      markers,
		links:        notes.Links(doc.Blocks),
		sessionLinks: notes.SessionLinks(doc.Blocks),
		tasks:        notes.Tasks(doc.Blocks),
	}, err
}

func (a *App) TaskNotes(ctx context.Context) ([]model.TaskNoteSummary, error) {
	a.notesMu.Lock()
	defer a.notesMu.Unlock()
	catalog, err := a.readNotes(ctx)
	if err == nil && len(catalog.summaries) == 0 {
		err = catalog.unavailable
	}
	return catalog.summaries, err
}

func (a *App) TaskNote(ctx context.Context, id string) (model.TaskNote, error) {
	a.notesMu.Lock()
	defer a.notesMu.Unlock()
	return a.taskNote(ctx, id)
}

// The caller holds notesMu for the complete operation on this directory.
func (a *App) taskNote(ctx context.Context, id string) (model.TaskNote, error) {
	catalog, err := a.readNotes(ctx)
	if err != nil {
		return model.TaskNote{}, err
	}
	note, err := catalog.lookupNote(id)
	if note.State == model.TaskNoteDeleted {
		return model.TaskNote{}, os.ErrNotExist
	}
	return note, err
}

func validTaskLabel(title string) bool {
	return utf8.RuneCountInString(title) <= 100 && !strings.ContainsAny(title, "\r\n\x00")
}

func noteFilename(title string) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '-'
		}
		return r
	}, title)
	name = strings.Trim(name, ". ")
	for len(name) > 200 {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	if name == "" || !filepath.IsLocal(name+".xml") {
		name = "Note"
	}
	return name
}

func (a *App) CreateTaskNote(ctx context.Context, input model.TaskNote) (model.TaskNote, error) {
	input.Title = strings.TrimSpace(input.Title)
	input.Project = strings.TrimSpace(input.Project)
	if input.Title == "" {
		return model.TaskNote{}, invalid("Enter a note title up to 100 characters")
	}
	if len(input.Content) == 0 {
		input.Content = json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`)
	}
	note, err := a.writeTaskNote(ctx, input.ID, input, true)
	if err == nil {
		surface := analyticsSurfaceFromContext(ctx)
		if surface == "" {
			surface = analytics.SurfaceDesktop
		}
		a.Analytics().RecordCoreWork(analytics.FeatureWorks, "note_create", surface)
	}
	return note, err
}

func (a *App) SaveTaskNote(ctx context.Context, id string, input model.TaskNote) (model.TaskNote, error) {
	var (
		note model.TaskNote
		err  error
	)
	if markdownPath(input.Path) {
		note, err = a.saveMarkdownNote(ctx, id, input)
	} else {
		input.Project = strings.TrimSpace(input.Project)
		note, err = a.writeTaskNote(ctx, id, input, false)
	}
	if err == nil {
		surface := analyticsSurfaceFromContext(ctx)
		if surface == "" {
			surface = analytics.SurfaceDesktop
		}
		a.Analytics().RecordCoreWork(analytics.FeatureWorks, "note_save", surface)
	}
	return note, err
}

const maxNoteMutationRecords = 256

type noteMutationRecord struct {
	noteID string
	result model.TaskNote
}

func (a *App) lookupNoteMutationLocked(mutationID, noteID string) (model.TaskNote, bool) {
	if mutationID == "" || a.noteMutations == nil {
		return model.TaskNote{}, false
	}
	rec, ok := a.noteMutations[mutationID]
	if !ok || rec.noteID != noteID {
		return model.TaskNote{}, false
	}
	return rec.result, true
}

func (a *App) recordNoteMutationLocked(mutationID, noteID string, result model.TaskNote) {
	if mutationID == "" {
		return
	}
	if a.noteMutations == nil {
		a.noteMutations = make(map[string]noteMutationRecord, 32)
	}
	if _, exists := a.noteMutations[mutationID]; !exists {
		if len(a.noteMutationOrder) >= maxNoteMutationRecords {
			evict := a.noteMutationOrder[0]
			copy(a.noteMutationOrder, a.noteMutationOrder[1:])
			a.noteMutationOrder = a.noteMutationOrder[:len(a.noteMutationOrder)-1]
			delete(a.noteMutations, evict)
		}
		a.noteMutationOrder = append(a.noteMutationOrder, mutationID)
	}
	a.noteMutations[mutationID] = noteMutationRecord{noteID: noteID, result: result}
}

func (a *App) writeTaskNote(ctx context.Context, id string, input model.TaskNote, create bool) (model.TaskNote, error) {
	var result model.TaskNote
	mutationID := strings.TrimSpace(input.MutationID)
	input.MutationID = ""
	input.Merged = false
	if input.ID != id || !notes.IDPattern.MatchString(id) || !validTaskLabel(input.Title) || !validTaskLabel(input.Project) {
		return result, invalid("Enter a valid note ID, title and project name")
	}
	blocks, _, err := notes.ParseContent(input.Content)
	if err != nil {
		return result, invalid(err.Error())
	}
	submittedContent, err := notes.Content(blocks)
	if err != nil {
		return result, invalid(err.Error())
	}
	submittedTitle := input.Title
	submittedProject := input.Project
	var base []notes.Node
	if input.Base != nil {
		if base, _, err = notes.ParseContent(input.Base.Content); err != nil {
			return result, invalid(err.Error())
		}
	}

	a.notesMu.Lock()
	defer a.notesMu.Unlock()
	if prev, ok := a.lookupNoteMutationLocked(mutationID, id); ok {
		return prev, nil
	}
	if input.Directory != "" && input.Directory != a.notesDir {
		return result, ErrTaskNotesDirectoryChanged
	}
	catalog, err := a.readNotes(ctx)
	if err != nil {
		return result, err
	}
	if err := catalog.conflicts[id]; err != nil {
		return result, err
	}
	current, exists := catalog.notes[id]
	if exists && markdownPath(current.Path) {
		return result, conflict("Reopen the Markdown file before saving")
	}
	if current.State == model.TaskNoteDeleted {
		if create {
			return result, conflict("This note ID is already in use")
		}
		return result, conflict("Restore the deleted note before saving changes")
	}
	isSameAsSubmitted := func(note model.TaskNote) bool {
		return note.Title == submittedTitle && note.Project == submittedProject && string(note.Content) == string(submittedContent)
	}
	unchanged := func() (bool, error) {
		input.Content, err = notes.Content(blocks)
		if err != nil {
			return false, invalid(err.Error())
		}
		return exists && current.Title == input.Title && current.Project == input.Project && string(current.Content) == string(input.Content), nil
	}
	if same, err := unchanged(); err != nil || same {
		if err == nil {
			current.Merged = false
			a.recordNoteMutationLocked(mutationID, id, current)
		}
		return current, err
	}
	if !create && exists && input.Version != current.Version {
		if input.Base == nil {
			return result, ErrTaskNoteVersion
		}
		if input, blocks, err = mergeTaskNote(input, blocks, base, current); err != nil {
			return result, err
		}
		if same, err := unchanged(); err != nil || same {
			if err == nil {
				current.Merged = !isSameAsSubmitted(current)
				a.recordNoteMutationLocked(mutationID, id, current)
			}
			return current, err
		}
	}
	if create && exists {
		return result, conflict("This note ID is already in use")
	}
	if !create && !exists {
		if err := catalog.broken[input.Path]; err != nil {
			return result, err
		}
		if catalog.unavailable != nil {
			return result, catalog.unavailable
		}
		return result, os.ErrNotExist
	}
	source, err := notes.Encode(notes.Document{ID: id, Title: input.Title, Project: input.Project, Blocks: blocks})
	if err != nil {
		return result, invalid(err.Error())
	}
	if len(source) > workspace.MaxFileBytes {
		return result, invalid("The serialized note exceeds 2 MiB")
	}
	markers, err := notes.Markers(blocks)
	if err != nil {
		return result, invalid(err.Error())
	}
	for taskID, marker := range markers {
		if task := catalog.tasks[taskID]; task.NoteID != "" && task.NoteID != id {
			return result, conflict("This task is already in another note")
		}
		if marker.Done && !catalog.tasks[taskID].Done {
			if err := checkTaskInBoard(ctx, a.Store.DB, taskID); errors.Is(err, sql.ErrNoRows) {
				continue // Removed from Works. The original note is still editable.
			} else if err != nil {
				return result, err
			}
			if err := checkTaskNotClosed(ctx, a.Store.DB, taskID); err != nil {
				return result, err
			}
			if err := checkTaskNotQueued(ctx, a.Store.DB, taskID); err != nil {
				return result, err
			}
		}
	}
	sum := sha256.Sum256([]byte(source))
	input.Version = hex.EncodeToString(sum[:])
	input.Directory = a.notesDir
	input.Base = nil
	input.Merged = !isSameAsSubmitted(input)
	if create {
		input.State = model.TaskNoteActive
		name := noteFilename(input.Title)
		for n := 1; ; n++ {
			input.Path = name + ".xml"
			if n > 1 {
				input.Path = fmt.Sprintf("%s %d.xml", name, n)
			}
			err = workspace.CreateText(a.notesDir, input.Path, source)
			if !errors.Is(err, os.ErrExist) {
				break
			}
		}
	} else {
		input.Path = current.Path
		input.State = current.State
		_, err = workspace.Write(a.notesDir, current.Path, source, current.Version)
		if errors.Is(err, workspace.ErrFileConflict) {
			delete(a.noteFiles, current.Path)
			return result, ErrTaskNoteVersion
		}
	}
	if err != nil {
		return result, err
	}
	a.recordNoteMutationLocked(mutationID, id, input)
	if !create {
		a.syncPromotedNoteIssues(ctx, id, input.Project, notes.Tasks(blocks))
	}
	a.notifyTaskNote(ctx, id, input.Version)
	return input, nil
}

func (a *App) syncPromotedNoteIssues(ctx context.Context, noteID, noteProject string, noteTasks []notes.Task) {
	byID := make(map[string]notes.Task, len(noteTasks))
	for _, item := range noteTasks {
		byID[item.ID] = item
	}
	_ = a.Store.Write(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT id, status FROM issues WHERE source_kind='note' AND note_id=? AND deleted=0", noteID)
		if err != nil {
			return err
		}
		type existingNoteIssue struct {
			id     string
			status string
		}
		var existing []existingNoteIssue
		for rows.Next() {
			var row existingNoteIssue
			if err := rows.Scan(&row.id, &row.status); err != nil {
				rows.Close()
				return err
			}
			existing = append(existing, row)
		}
		rows.Close()
		if len(existing) == 0 {
			return nil
		}
		changed := false
		ts := now()
		for _, item := range existing {
			marker, present := byID[item.id]
			if !present {
				if _, err := tx.ExecContext(ctx, "UPDATE issue_queue SET state='withdrawn', dispatch_json='{}' WHERE issue_id=? AND state='queued'", item.id); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "UPDATE issues SET deleted=1, snoozed_until=0, updated_at=? WHERE id=?", ts, item.id); err != nil {
					return err
				}
				changed = true
				continue
			}
			nextStatus := item.status
			clearSnooze := false
			if marker.Done && item.status != string(model.IssueStatusDone) {
				nextStatus = string(model.IssueStatusDone)
				clearSnooze = true
			} else if !marker.Done && item.status == string(model.IssueStatusDone) {
				nextStatus = string(model.IssueStatusTodo)
			}
			project := noteProject
			if marker.Repository != "" {
				project = marker.Repository
			}
			query := "UPDATE issues SET title=?, project=?, status=?, updated_at=?"
			if clearSnooze {
				query += ", snoozed_until=0"
			}
			query += " WHERE id=?"
			if _, err := tx.ExecContext(ctx, query, clipIssueTitle(marker.Title), project, nextStatus, ts, item.id); err != nil {
				return err
			}
			changed = true
		}
		if changed {
			return store.Event(tx, model.Event{Type: "issues"})
		}
		return nil
	})
}

// mergeTaskNote rebases an edit of an older version onto the saved note.
func mergeTaskNote(input model.TaskNote, blocks, base []notes.Node, current model.TaskNote) (model.TaskNote, []notes.Node, error) {
	saved, _, err := notes.ParseContent(current.Content)
	if err != nil {
		return input, nil, err
	}
	if blocks, err = notes.Merge(base, blocks, saved); err != nil {
		return input, nil, ErrTaskNoteVersion
	}
	if input.Title, err = notes.MergeText(input.Base.Title, input.Title, current.Title); err != nil {
		return input, nil, ErrTaskNoteVersion
	}
	if input.Project, err = notes.MergeText(input.Base.Project, input.Project, current.Project); err != nil {
		return input, nil, ErrTaskNoteVersion
	}
	input.Version = current.Version
	return input, blocks, nil
}

// SetNoteTaskDone changes one task line without sending the whole note.
func (a *App) SetNoteTaskDone(ctx context.Context, noteID, taskID string, done bool) (model.TaskNote, error) {
	for attempt := 0; ; attempt++ {
		note, err := a.TaskNote(ctx, noteID)
		if err != nil {
			return note, err
		}
		blocks, _, err := notes.ParseContent(note.Content)
		if err != nil {
			return note, err
		}
		if !notes.SetTaskDone(blocks, taskID, done) {
			return note, os.ErrNotExist
		}
		if note.Content, err = notes.Content(blocks); err != nil {
			return note, err
		}
		saved, err := a.writeTaskNote(ctx, noteID, note, false)
		if errors.Is(err, ErrTaskNoteVersion) && attempt == 0 {
			continue
		}
		return saved, err
	}
}

func (a *App) notifyTaskNote(ctx context.Context, id, version string) {
	// The notification is a hint to refresh from disk. A failed event write
	// cannot roll back a file change.
	_ = a.Store.Write(ctx, func(tx *sql.Tx) error {
		return store.Event(tx, model.Event{Type: "task-note", TaskNoteID: id, TaskNoteVersion: version})
	})
}
