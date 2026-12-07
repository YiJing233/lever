package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strings"
	"time"

	"lever/internal/device"
	"lever/internal/model"
	"lever/internal/store"
)

const (
	keepAwakeSettingsKey  = "keep_awake_settings"
	keepAwakeReleaseGrace = 60 * time.Second
)

var defaultKeepAwakeSettings = model.KeepAwakeSettings{
	Enabled: true,
}

func keepAwakeSettings(ctx context.Context, q store.Queryer) (model.KeepAwakeSettings, error) {
	var raw string
	err := q.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", keepAwakeSettingsKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultKeepAwakeSettings, nil
	}
	if err != nil {
		return defaultKeepAwakeSettings, err
	}
	var parsed model.KeepAwakeSettings
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return defaultKeepAwakeSettings, nil
	}
	return parsed, nil
}

func (a *App) KeepAwakeSettings(ctx context.Context) (model.KeepAwakeSettings, error) {
	return keepAwakeSettings(ctx, a.Store.ReadDB())
}

func (a *App) SaveKeepAwakeSettings(ctx context.Context, input model.KeepAwakeSettings) (model.KeepAwakeSettings, error) {
	stored := model.KeepAwakeSettings{Enabled: input.Enabled}
	err := a.Store.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO settings(key,value) VALUES(?,?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value`, keepAwakeSettingsKey, store.JSON(stored)); err != nil {
			return err
		}
		return store.Event(tx, model.Event{Type: "keep-awake-settings"})
	})
	if err == nil {
		a.wakeKeepAwake()
	}
	return stored, err
}

func (a *App) wakeKeepAwake() {
	if a == nil || a.keepAwakeWake == nil {
		return
	}
	select {
	case a.keepAwakeWake <- struct{}{}:
	default:
	}
}

func (a *App) wantsKeepAwake(ctx context.Context) (bool, bool) {
	if raw := strings.TrimSpace(os.Getenv("LEVER_DISABLE_KEEP_AWAKE")); raw == "1" || strings.EqualFold(raw, "true") {
		return false, false
	}
	cfg, err := keepAwakeSettings(ctx, a.Store.ReadDB())
	if err != nil || !cfg.Enabled {
		return false, false
	}
	a.mu.Lock()
	activeHook := len(a.preRunActive) > 0
	closed := a.closed
	a.mu.Unlock()
	if closed {
		return false, false
	}
	// Active provider turns already acquire their own per-turn PreventIdleSleep
	// assertion in provider.Run (released immediately when turns stop). This loop
	// bridges the idle gaps across active session watches and async pre-run hooks.
	if activeHook {
		return true, true
	}
	var hasWatch bool
	if err := a.Store.ReadDB().QueryRowContext(ctx, `SELECT EXISTS(
SELECT 1 FROM automations
WHERE state='active' AND coalesce(json_extract(data,'$.sessionBound'),0)=1
  AND (coalesce(json_extract(data,'$.trigger.schedule.expiresAt'),0)=0 OR json_extract(data,'$.trigger.schedule.expiresAt') > ?)
)`, time.Now().Unix()).Scan(&hasWatch); err == nil && hasWatch {
		return true, true
	}
	return false, true
}

func (a *App) runKeepAwakeLoop() {
	inhibitor := a.preventIdleSleep
	if inhibitor == nil {
		inhibitor = device.PreventIdleSleep
	}
	grace := a.keepAwakeGrace
	if grace <= 0 {
		grace = keepAwakeReleaseGrace
	}

	var release func()
	var releaseTimer *time.Timer
	var releaseCh <-chan time.Time
	unsupported := false

	stopTimer := func() {
		if releaseTimer != nil {
			releaseTimer.Stop()
			releaseTimer = nil
		}
		releaseCh = nil
	}
	drop := func() {
		stopTimer()
		if release != nil {
			release()
			release = nil
		}
	}
	defer drop()

	reconcile := func() {
		if unsupported {
			return
		}
		wanted, enabled := a.wantsKeepAwake(a.ctx)
		if !enabled {
			drop()
			return
		}
		if wanted {
			stopTimer()
			if release == nil {
				cancel, err := inhibitor(a.ctx)
				if err != nil {
					if errors.Is(err, errors.ErrUnsupported) {
						unsupported = true
						return
					}
					slog.Warn("start automatic keep-awake", "error", err)
					return
				}
				release = cancel
			}
			return
		}
		if release != nil && releaseTimer == nil {
			releaseTimer = time.NewTimer(grace)
			releaseCh = releaseTimer.C
		}
	}

	reconcile()
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-a.keepAwakeWake:
			reconcile()
		case <-tick.C:
			reconcile()
		case <-releaseCh:
			releaseTimer = nil
			releaseCh = nil
			if wanted, _ := a.wantsKeepAwake(a.ctx); !wanted {
				drop()
			}
		}
	}
}
