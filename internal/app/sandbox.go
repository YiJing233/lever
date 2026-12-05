package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"lever/internal/device"
	"lever/internal/model"
	"lever/internal/provider"
)

const sandboxSettingsKey = "sandbox_settings"

func defaultSandboxSettings() model.SandboxSettings {
	probe := device.ProbeSandbox()
	return model.SandboxSettings{
		AgentSandbox:  false,
		PluginSandbox: probe.Supported,
	}
}

func (a *App) SandboxSettings(ctx context.Context) (model.SandboxSettings, error) {
	var raw string
	// Always read via ReadDB() so callers invoked inside a Store.Write transaction
	// (e.g. SaveAutomation -> eventSourceAdapter) never deadlock on MaxOpenConns(1).
	err := a.Store.ReadDB().QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", sandboxSettingsKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultSandboxSettings(), nil
	}
	if err != nil {
		return model.SandboxSettings{}, err
	}
	var cfg model.SandboxSettings
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return defaultSandboxSettings(), nil
	}
	return cfg, nil
}

func (a *App) SandboxStatus(ctx context.Context) (model.SandboxStatus, error) {
	cfg, err := a.SandboxSettings(ctx)
	if err != nil {
		return model.SandboxStatus{}, err
	}
	probe := device.ProbeSandbox()
	return model.SandboxStatus{
		Supported: probe.Supported,
		Backend:   probe.Backend,
		Detail:    probe.Detail,
		Settings:  cfg,
	}, nil
}

func (a *App) SaveSandboxSettings(ctx context.Context, cfg model.SandboxSettings) (model.SandboxStatus, error) {
	encoded, err := json.Marshal(cfg)
	if err != nil {
		return model.SandboxStatus{}, err
	}
	if err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value`, sandboxSettingsKey, string(encoded))
		return err
	}); err != nil {
		return model.SandboxStatus{}, err
	}
	// Evict pooled resident provider processes so the new sandbox setting applies immediately.
	a.evictRuntimeSessions(provider.EvictFilter{All: true})
	return a.SandboxStatus(ctx)
}

func (a *App) currentSandboxSettings(ctx context.Context) model.SandboxSettings {
	cfg, err := a.SandboxSettings(ctx)
	if err != nil {
		return defaultSandboxSettings()
	}
	return cfg
}
