package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"lever/internal/model"
	"lever/internal/store"
)

const (
	taskDispatchSettingsKey = "task_dispatch_settings"
	maxDefaultDispatchNote  = 500
)

var defaultTaskDispatchSettings = model.TaskDispatchSettings{
	ChatMode:    model.TaskChatModeSingle,
	DefaultMode: model.TaskDispatchModeExecute,
}

func normalizeTaskDispatchSettings(s model.TaskDispatchSettings) (model.TaskDispatchSettings, error) {
	if !s.ChatMode.Valid() {
		return model.TaskDispatchSettings{}, invalid("Choose a valid work conversation mode")
	}
	if !s.DefaultMode.Valid() {
		return model.TaskDispatchSettings{}, invalid("Choose a valid default dispatch mode")
	}
	if s.DefaultMode == "" {
		s.DefaultMode = model.TaskDispatchModeExecute
	}
	s.DefaultNote = strings.TrimSpace(s.DefaultNote)
	if utf8.RuneCountInString(s.DefaultNote) > maxDefaultDispatchNote || strings.ContainsRune(s.DefaultNote, 0) {
		return model.TaskDispatchSettings{}, invalid("Keep the default dispatch note within 500 characters")
	}
	return s, nil
}

func taskDispatchSettings(ctx context.Context, q store.Queryer) (model.TaskDispatchSettings, error) {
	var raw string
	err := q.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", taskDispatchSettingsKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultTaskDispatchSettings, nil
	}
	if err != nil {
		return defaultTaskDispatchSettings, err
	}
	var parsed model.TaskDispatchSettings
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil || !parsed.ChatMode.Valid() {
		return defaultTaskDispatchSettings, nil
	}
	if !parsed.DefaultMode.Valid() || parsed.DefaultMode == "" {
		parsed.DefaultMode = model.TaskDispatchModeExecute
	}
	parsed.DefaultNote = strings.TrimSpace(parsed.DefaultNote)
	return parsed, nil
}

func (a *App) TaskDispatchSettings(ctx context.Context) (model.TaskDispatchSettings, error) {
	return taskDispatchSettings(ctx, a.Store.DB)
}

func (a *App) SaveTaskDispatchSettings(ctx context.Context, input model.TaskDispatchSettings) (model.TaskDispatchSettings, error) {
	if input.ChatMode == "" {
		current, err := taskDispatchSettings(ctx, a.Store.DB)
		if err != nil {
			return model.TaskDispatchSettings{}, err
		}
		input.ChatMode = current.ChatMode
	}
	clean, err := normalizeTaskDispatchSettings(input)
	if err != nil {
		return model.TaskDispatchSettings{}, err
	}
	err = a.Store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO settings(key,value) VALUES(?,?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value`, taskDispatchSettingsKey, store.JSON(clean)); err != nil {
			return err
		}
		return store.Event(tx, model.Event{Type: "task-dispatch-settings"})
	})
	return clean, err
}
