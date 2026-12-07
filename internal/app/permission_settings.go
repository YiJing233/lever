package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"lever/internal/model"
	"lever/internal/store"
)

const permissionSettingsKey = "permission_settings"

var defaultPermissionSettings = model.PermissionSettings{
	DefaultMode: model.DefaultPermissionAuto,
}

func permissionSettings(ctx context.Context, q store.Queryer) (model.PermissionSettings, error) {
	settings := defaultPermissionSettings
	var raw string
	err := q.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", permissionSettingsKey).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return settings, err
	}
	if err == nil {
		var parsed model.PermissionSettings
		if json.Unmarshal([]byte(raw), &parsed) == nil && parsed.DefaultMode.Valid() {
			settings.DefaultMode = parsed.DefaultMode
		}
	}
	var pending bool
	if err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM settings WHERE key=?)", store.PermissionSetupPending).Scan(&pending); err != nil {
		return settings, err
	}
	settings.NeedsSetup = pending
	return settings, nil
}

func (a *App) PermissionSettings(ctx context.Context) (model.PermissionSettings, error) {
	return permissionSettings(ctx, a.Store.DB)
}

func (a *App) SavePermissionSettings(ctx context.Context, input model.PermissionSettings) (model.PermissionSettings, error) {
	if !input.DefaultMode.Valid() {
		return model.PermissionSettings{}, invalid("Default permission mode must be 'auto' or 'yolo'")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	stored := model.PermissionSettings{DefaultMode: input.DefaultMode}
	err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO settings(key,value) VALUES(?,?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value`, permissionSettingsKey, store.JSON(stored)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM settings WHERE key=?", store.PermissionSetupPending); err != nil {
			return err
		}
		return store.Event(tx, model.Event{Type: "permission-settings"})
	})
	if err == nil {
		a.analytics.SettingChanged("permission_preset", string(stored.DefaultMode))
	}
	return stored, err
}
