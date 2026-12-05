package app

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"lever/internal/model"
	"lever/internal/store"
)

const bookmarkNoteSettingKey = "bookmark_note_id"

func (a *App) BookmarkNote(ctx context.Context) (model.BookmarkNoteSettings, error) {
	var noteID string
	err := a.Store.DB.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", bookmarkNoteSettingKey).Scan(&noteID)
	if errors.Is(err, sql.ErrNoRows) {
		return model.BookmarkNoteSettings{}, nil
	}
	if err != nil {
		return model.BookmarkNoteSettings{}, err
	}
	noteID = strings.TrimSpace(noteID)
	if !taskIDPattern.MatchString(noteID) {
		return model.BookmarkNoteSettings{}, nil
	}
	return model.BookmarkNoteSettings{NoteID: noteID}, nil
}

func (a *App) SaveBookmarkNote(ctx context.Context, input model.BookmarkNoteSettings) (model.BookmarkNoteSettings, error) {
	noteID := strings.TrimSpace(input.NoteID)
	a.notesMu.Lock()
	defer a.notesMu.Unlock()
	if noteID != "" {
		if !taskIDPattern.MatchString(noteID) {
			return model.BookmarkNoteSettings{}, invalid("Choose a valid note")
		}
		note, err := a.taskNote(ctx, noteID)
		if err != nil {
			return model.BookmarkNoteSettings{}, err
		}
		if note.State != model.TaskNoteActive || markdownPath(note.Path) {
			return model.BookmarkNoteSettings{}, invalid("Choose an active editable note")
		}
	}
	err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		if noteID == "" {
			if _, err := tx.ExecContext(ctx, "DELETE FROM settings WHERE key=?", bookmarkNoteSettingKey); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx, `
INSERT INTO settings(key,value) VALUES(?,?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value`, bookmarkNoteSettingKey, noteID); err != nil {
				return err
			}
		}
		return store.Event(tx, model.Event{Type: "task-bookmark-note"})
	})
	return model.BookmarkNoteSettings{NoteID: noteID}, err
}
