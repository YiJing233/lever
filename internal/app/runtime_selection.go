package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"lever/internal/model"
	"lever/internal/provider"
	"lever/internal/store"
	"lever/internal/workspace"
)

const lastRuntimeSelectionKey = "last_runtime_selection"

func lastRuntimeSelection(ctx context.Context, q store.Queryer) (*model.Selection, error) {
	var raw string
	err := q.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", lastRuntimeSelectionKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var parsed model.Selection
	if json.Unmarshal([]byte(raw), &parsed) != nil || strings.TrimSpace(parsed.Provider) == "" {
		return nil, nil
	}
	parsed.Permission = ""
	parsed.SyncSpeed()
	return &parsed, nil
}

func saveLastRuntimeSelection(ctx context.Context, tx *sql.Tx, sel model.Selection) error {
	if strings.TrimSpace(sel.Provider) == "" {
		return nil
	}
	stored := model.Selection{
		Provider: sel.Provider,
		Model:    sel.Model,
		Effort:   sel.Effort,
		Fast:     sel.Fast,
		Speed:    sel.Speed,
	}
	stored.SyncSpeed()
	_, err := tx.ExecContext(ctx, `
INSERT INTO settings(key,value) VALUES(?,?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value`, lastRuntimeSelectionKey, store.JSON(stored))
	return err
}

func defaultRuntimeSelectionForNewAgent(ctx context.Context, q store.Queryer) (model.Selection, error) {
	if saved, err := lastRuntimeSelection(ctx, q); err != nil {
		return model.Selection{}, err
	} else if saved != nil {
		if config, available, err := lookupProvider(ctx, q, saved.Provider); err == nil && available {
			candidate := *saved
			if _, err := provider.ResolveSelectionWithDefault(candidate, model.Selection{}, config, ""); err != nil {
				candidate.Effort = ""
				candidate.Fast = false
				candidate.Speed = ""
			}
			candidate.Permission = ""
			return candidate, nil
		}
	}
	configs, err := store.List[model.Provider](ctx, q, "SELECT data FROM providers ORDER BY CASE id WHEN 'codex' THEN 0 WHEN 'claude' THEN 1 WHEN 'antigravity' THEN 2 WHEN 'pi' THEN 3 WHEN 'dsh' THEN 4 ELSE 5 END, rowid")
	if err != nil {
		return model.Selection{}, err
	}
	var fallback string
	for _, config := range configs {
		config, available, err := runtimeProvider(ctx, q, config)
		if err != nil {
			return model.Selection{}, err
		}
		if !available {
			continue
		}
		if fallback == "" {
			fallback = config.ID
		}
		if _, err := provider.Executable(ctx, config); err == nil {
			return model.Selection{Provider: config.ID}, nil
		}
	}
	if fallback != "" {
		return model.Selection{Provider: fallback}, nil
	}
	return model.Selection{}, invalid("Enable a runtime before creating an Agent")
}

func cachedCatalogForProvider(ctx context.Context, q store.Queryer, config model.Provider, scope model.Scope) (*model.Catalog, error) {
	if config.Type != "acp" && config.Type != "antigravity" {
		return nil, nil
	}
	saved, err := store.Get[model.Catalog](ctx, q,
		"SELECT data FROM provider_catalogs WHERE provider_id=? AND config_dir=? AND cwd=?",
		config.ID, provider.ConfigurationDirectory(config), workspace.CWD(scope))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if saved.Provider != config.ID {
		return nil, nil
	}
	normalized := provider.NormalizeCatalog(config, saved)
	return &normalized, nil
}

func migrateAgentPermissionPolicies(ctx context.Context, s *store.Store) error {
	return s.Write(ctx, func(tx *sql.Tx) error {
		agents, err := store.List[model.Agent](ctx, tx, `SELECT data FROM agents WHERE
COALESCE(json_extract(data,'$.profile.permission'), '') NOT IN (?,?,?,?,?)`,
			model.AgentPermissionInherit, model.AgentPermissionAsk, model.AgentPermissionAuto, model.AgentPermissionFullAccess, model.AgentPermissionReadOnly)
		if err != nil {
			return err
		}
		for _, agent := range agents {
			raw := string(agent.Profile.Permission)
			policy, known := model.ParseAgentPermissionPolicy(raw)
			if !known {
				// Old ACP profiles could store opaque IDs. Prefer the semantics the
				// runtime advertised. An unidentifiable mode migrates to Ask.
				config, err := store.Get[model.Provider](ctx, tx, "SELECT data FROM providers WHERE id=?", agent.Profile.Provider)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				catalog, err := cachedCatalogForProvider(ctx, tx, config, agent.Profile.Scope)
				if err != nil {
					return err
				}
				if catalog != nil {
					for _, option := range slices.Concat(catalog.Permissions, catalog.LegacyPermissions) {
						if option.ID == raw {
							meaning := option.Mode
							if meaning == "" {
								meaning = option.Name
							}
							if meaning != "" {
								policy, _ = model.ParseAgentPermissionPolicy(meaning)
							}
							break
						}
					}
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE agents SET data=json_set(data,'$.profile.permission',?) WHERE id=?", policy, agent.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

func profileRuntimeSelection(profile model.Profile) model.Selection {
	sel := model.Selection{Provider: profile.Provider, Model: profile.Model, Effort: profile.Effort, Fast: profile.Fast, Speed: profile.Speed}
	sel.SyncSpeed()
	return sel
}

func agentDefaultSelection(ctx context.Context, q store.Queryer, agent model.Agent) (model.Selection, error) {
	selection, _, err := resolveSelection(ctx, q, model.Selection{}, profileRuntimeSelection(agent.Profile), agent.Profile.Permission, agent.Profile.Scope, "")
	return selection, err
}

func (a *App) SaveAgentSelection(ctx context.Context, id string, input model.Selection) (model.Agent, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return model.Agent{}, invalid("Agent is required")
	}
	clean := model.Selection{
		Provider: strings.TrimSpace(input.Provider),
		Model:    strings.TrimSpace(input.Model),
		Effort:   strings.TrimSpace(input.Effort),
		Fast:     input.Fast,
		Speed:    strings.TrimSpace(input.Speed),
	}
	if clean.Provider == "" {
		return model.Agent{}, invalid("Runtime is required")
	}
	if err := validateSelection(&clean); err != nil {
		return model.Agent{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	config, err := configuredProvider(ctx, a.Store.DB, clean.Provider)
	if err != nil {
		return model.Agent{}, err
	}
	if _, err := provider.ResolveSelectionWithDefault(clean, model.Selection{}, config, ""); err != nil {
		return model.Agent{}, invalid(err.Error())
	}
	var agent model.Agent
	err = a.Store.Write(ctx, func(tx *sql.Tx) error {
		var err error
		agent, err = store.Get[model.Agent](ctx, tx, "SELECT data FROM agents WHERE id=?", id)
		if err != nil {
			return err
		}
		if agent.Archived {
			return conflict("Agent is archived")
		}
		if err := saveLastRuntimeSelection(ctx, tx, clean); err != nil {
			return err
		}
		changed := agent.Profile.Provider != clean.Provider ||
			agent.Profile.Model != clean.Model ||
			agent.Profile.Effort != clean.Effort ||
			agent.Profile.Fast != clean.Fast ||
			agent.Profile.Speed != clean.Speed
		if !changed {
			return nil
		}
		agent.Profile.Provider = clean.Provider
		agent.Profile.Model = clean.Model
		agent.Profile.Effort = clean.Effort
		agent.Profile.Fast = clean.Fast
		agent.Profile.Speed = clean.Speed
		agent.UpdatedAt = now()
		if _, err := tx.ExecContext(ctx, "UPDATE agents SET data=? WHERE id=?", store.JSON(agent), agent.ID); err != nil {
			return err
		}
		return store.Event(tx, model.Event{Type: "agents"})
	})
	return agent, err
}
