package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"lever/internal/model"
	"lever/internal/store"
)

const changeActionSettingsKey = "change_actions_settings"

func defaultChangeActionSettings() model.ChangeActionSettings {
	return model.ChangeActionSettings{Actions: []model.ChangeAction{}}
}

func cloneChangeActions(actions []model.ChangeAction) []model.ChangeAction {
	if len(actions) == 0 {
		return nil
	}
	return slices.Clone(actions)
}

func normalizeChangeActions(actions []model.ChangeAction) ([]model.ChangeAction, error) {
	if len(actions) > model.MaxChangeActions {
		return nil, invalid(fmt.Sprintf("At most %d quick actions can be configured", model.MaxChangeActions))
	}
	out := make([]model.ChangeAction, 0, len(actions))
	seen := make(map[string]bool, len(actions))
	for _, item := range actions {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			id = ID()
		}
		if len(id) > 100 || strings.ContainsAny(id, "\r\n\x00") {
			return nil, invalid("Quick action ID is invalid")
		}
		if seen[id] {
			return nil, invalid("Quick action IDs must be unique")
		}
		seen[id] = true

		label := strings.TrimSpace(item.Label)
		if label == "" || utf8.RuneCountInString(label) > model.MaxChangeActionLabel || strings.ContainsAny(label, "\r\n\x00") {
			return nil, invalid(fmt.Sprintf("Enter a single-line quick action label of up to %d characters", model.MaxChangeActionLabel))
		}
		prompt := strings.TrimSpace(item.Prompt)
		if prompt == "" || len(prompt) > model.MaxChangeActionPrompt || strings.ContainsRune(prompt, 0) {
			return nil, invalid("Enter a quick action prompt up to 16 KiB")
		}
		mode := item.Mode
		if mode == "" {
			mode = model.ChangeActionModeFill
		}
		switch mode {
		case model.ChangeActionModeFill,
			model.ChangeActionModeSend,
			model.ChangeActionModeTopic,
			model.ChangeActionModeSilentTopic:
		default:
			return nil, invalid("Quick action mode must be 'fill', 'send', 'topic', or 'silent_topic'")
		}
		out = append(out, model.ChangeAction{
			ID:      id,
			Label:   label,
			Prompt:  prompt,
			Mode:    mode,
			Enabled: item.Enabled,
		})
	}
	return out, nil
}

func normalizeScopedChangeActions(actions []model.ChangeAction) ([]model.ChangeAction, error) {
	normalized, err := normalizeChangeActions(actions)
	if err != nil {
		return nil, err
	}
	if len(normalized) == 0 {
		return nil, nil
	}
	return normalized, nil
}

func changeActionSettings(ctx context.Context, q store.Queryer) (model.ChangeActionSettings, error) {
	var raw string
	err := q.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", changeActionSettingsKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultChangeActionSettings(), nil
	}
	if err != nil {
		return defaultChangeActionSettings(), err
	}
	var parsed model.ChangeActionSettings
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return defaultChangeActionSettings(), nil
	}
	if !parsed.Customized {
		return defaultChangeActionSettings(), nil
	}
	normalized, err := normalizeChangeActions(parsed.Actions)
	if err != nil {
		return defaultChangeActionSettings(), nil
	}
	return model.ChangeActionSettings{
		Customized: true,
		Actions:    normalized,
	}, nil
}

func (a *App) ChangeActionSettings(ctx context.Context) (model.ChangeActionSettings, error) {
	return changeActionSettings(ctx, a.Store.DB)
}

func (a *App) SaveChangeActionSettings(ctx context.Context, input model.ChangeActionSettings) (model.ChangeActionSettings, error) {
	stored := defaultChangeActionSettings()
	if input.Customized {
		normalized, err := normalizeChangeActions(input.Actions)
		if err != nil {
			return model.ChangeActionSettings{}, err
		}
		stored = model.ChangeActionSettings{
			Customized: true,
			Actions:    normalized,
		}
	}
	err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO settings(key,value) VALUES(?,?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value`, changeActionSettingsKey, store.JSON(stored)); err != nil {
			return err
		}
		return store.Event(tx, model.Event{Type: "change-actions-settings"})
	})
	return stored, err
}
