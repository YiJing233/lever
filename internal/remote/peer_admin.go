package remote

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"lever/internal/app"
	"lever/internal/model"
	p "lever/internal/remoteproto"
	"lever/internal/store"
	"lever/internal/workspace"
)

type browseRoot struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path,omitempty"`
}

func (h *Host) browseRoots(ctx context.Context) ([]browseRoot, error) {
	return store.List[browseRoot](ctx, h.App.Store.DB, `SELECT json_object('id',id,'name',name,'path',path) FROM remote_browse_roots ORDER BY name,id`)
}
func (h *Host) addBrowseRoot(ctx context.Context, path string) (any, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("select an absolute directory")
	}
	root, err := workspace.Canonical(path)
	if err != nil {
		return nil, err
	}
	data, err := workspace.Canonical(h.App.Store.Dir)
	if err != nil {
		return nil, err
	}
	if !workspace.PeerAllowsRoot(root, data) {
		return nil, os.ErrPermission
	}
	_, err = h.App.Store.DB.ExecContext(ctx, "INSERT INTO remote_browse_roots(id,name,path) VALUES(?,?,?) ON CONFLICT(path) DO NOTHING", p.NewID(), filepath.Base(root), root)
	return true, err
}

func (q *peerRequest) adminExposedAgent(ctx context.Context, id string) (model.Agent, error) {
	return store.Get[model.Agent](ctx, q.host.App.Store.DB, `SELECT a.data FROM remote_memberships m JOIN agents a
		WHERE m.hub=?1 AND m.space=?2 AND a.id=?3
		AND NOT coalesce(json_extract(a.data,'$.localOnly'),0)
		AND (m.expose_all OR EXISTS(SELECT 1 FROM hub_exposed_agents e WHERE (e.hub,e.space,e.agent_id)=(m.hub,m.space,a.id)))`,
		q.actor.scope.HubID, q.actor.scope.SpaceID, id)
}

func (q *peerRequest) archivedAgents(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	items, err := store.List[model.Agent](ctx, q.host.App.Store.DB, `SELECT a.data FROM remote_memberships m JOIN agents a
		WHERE m.hub=?1 AND m.space=?2
		AND coalesce(json_extract(a.data,'$.archived'),0)=1
		AND NOT coalesce(json_extract(a.data,'$.localOnly'),0)
		AND (m.expose_all OR EXISTS(SELECT 1 FROM hub_exposed_agents e WHERE (e.hub,e.space,e.agent_id)=(m.hub,m.space,a.id)))
		ORDER BY json_extract(a.data,'$.updatedAt') DESC, a.id ASC`,
		q.actor.scope.HubID, q.actor.scope.SpaceID)
	if err != nil {
		return nil, err
	}
	for i := range items {
		sanitizePeerAgent(&items[i], p.AccessAdmin)
		items[i].NodeID = q.host.App.Store.DeviceID
	}
	if items == nil {
		items = []model.Agent{}
	}
	return items, nil
}

func (q *peerRequest) getAgentMemory(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	if _, err := q.adminExposedAgent(ctx, r.PathValue("id")); err != nil {
		return nil, err
	}
	mem, err := q.host.App.AgentMemory(ctx, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	mem.Path = ""
	return mem, nil
}

func (q *peerRequest) saveAgentMemory(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	if _, err := q.adminExposedAgent(ctx, r.PathValue("id")); err != nil {
		return nil, err
	}
	var in model.AgentMemoryUpdate
	if err := peerBody(w, r, &in); err != nil {
		return nil, err
	}
	mem, err := q.host.App.SaveAgentMemory(ctx, r.PathValue("id"), in.Content)
	if err != nil {
		return nil, err
	}
	mem.Path = ""
	return mem, nil
}

func (q *peerRequest) resolveAgentMemorySuggestion(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	if _, err := q.adminExposedAgent(ctx, r.PathValue("id")); err != nil {
		return nil, err
	}
	var in model.MemorySuggestionAction
	if err := peerBody(w, r, &in); err != nil {
		return nil, err
	}
	mem, err := q.host.App.ResolveAgentMemorySuggestion(ctx, r.PathValue("id"), r.PathValue("suggestionId"), in)
	if err != nil {
		return nil, err
	}
	mem.Path = ""
	return mem, nil
}

func (q *peerRequest) removeAgentMemoryIgnored(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	if _, err := q.adminExposedAgent(ctx, r.PathValue("id")); err != nil {
		return nil, err
	}
	var in model.MemoryIgnoredRemove
	if err := peerBody(w, r, &in); err != nil {
		return nil, err
	}
	mem, err := q.host.App.RemoveAgentMemoryIgnored(ctx, r.PathValue("id"), in.Text)
	if err != nil {
		return nil, err
	}
	mem.Path = ""
	return mem, nil
}

func (q *peerRequest) actOnAgentMemoryAutoUpdate(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	if _, err := q.adminExposedAgent(ctx, r.PathValue("id")); err != nil {
		return nil, err
	}
	var in model.MemoryAutoUpdateAction
	if err := peerBody(w, r, &in); err != nil {
		return nil, err
	}
	mem, err := q.host.App.ActOnAgentMemoryAutoUpdate(ctx, r.PathValue("id"), in)
	if err != nil {
		return nil, err
	}
	mem.Path = ""
	return mem, nil
}

func (q *peerRequest) openAvatar(w http.ResponseWriter, r *http.Request) (any, error) {
	file, mediaType, err := q.host.App.OpenAvatarImage(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, "", time.Time{}, file)
	return nil, nil
}

func (q *peerRequest) uploadAvatar(w http.ResponseWriter, r *http.Request) (any, error) {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		r.Body = http.MaxBytesReader(w, r.Body, app.MaxAvatarBytes+(64<<10))
		reader, err := r.MultipartReader()
		if err != nil {
			return nil, &app.Error{Status: 400, Message: "Expected a file upload"}
		}
		part, err := reader.NextPart()
		if err != nil || part.FormName() != "file" || part.FileName() == "" {
			return nil, &app.Error{Status: 400, Message: "Expected one image"}
		}
		data, err := io.ReadAll(io.LimitReader(part, app.MaxAvatarBytes+1))
		if err != nil || len(data) > app.MaxAvatarBytes {
			return nil, &app.Error{Status: 400, Message: "Avatar images are limited to 5 MiB"}
		}
		if _, err := reader.NextPart(); !errors.Is(err, io.EOF) {
			return nil, &app.Error{Status: 400, Message: "Upload one image at a time"}
		}
		return q.host.App.SaveAvatarImage(data)
	}
	var in struct {
		Data string `json:"data"`
	}
	if err := peerBody(w, r, &in); err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(in.Data))
	if err != nil || len(raw) == 0 {
		return nil, &app.Error{Status: 400, Message: "Expected base64 image data"}
	}
	return q.host.App.SaveAvatarImage(raw)
}

func (q *peerRequest) resolveBrowseSubdir(ctx context.Context, rootID, relative, dataDir string) (string, error) {
	var base string
	if err := q.host.App.Store.DB.QueryRowContext(ctx, "SELECT path FROM remote_browse_roots WHERE id=?", rootID).Scan(&base); err != nil {
		return "", err
	}
	if relative == "" {
		relative = "."
	}
	if !filepath.IsLocal(relative) || strings.Contains(relative, "\\") {
		return "", os.ErrPermission
	}
	target, err := workspace.Canonical(filepath.Join(base, relative))
	if err != nil || !workspace.Contains(base, target) || !workspace.PeerAllowsRoot(target, dataDir) {
		return "", os.ErrPermission
	}
	return target, nil
}

func (q *peerRequest) adminInfo(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	a := q.host.App
	switch r.Pattern {
	case "GET /peer/v1/providers":
		items, err := a.Providers(ctx, false)
		if err != nil {
			return nil, err
		}
		type choice struct {
			ID           string                     `json:"id"`
			Name         string                     `json:"name"`
			Type         string                     `json:"type"`
			Available    bool                       `json:"available"`
			Capabilities model.ProviderCapabilities `json:"capabilities"`
		}
		out := []choice{}
		for _, v := range items {
			out = append(out, choice{v.ID, v.Name, v.Type, v.Available && v.Enabled, v.Capabilities})
		}
		return out, nil
	case "GET /peer/v1/providers/{id}/models":
		c, err := a.Catalog(ctx, r.PathValue("id"), "", false)
		if err != nil {
			return nil, err
		}
		if c == nil {
			return []model.ModelInfo{}, nil
		}
		return c.Models, nil
	case "GET /peer/v1/mcp-servers":
		return a.MCPServers(ctx)
	case "GET /peer/v1/text-generators":
		return a.TextGenerators(ctx)
	case "GET /peer/v1/skills":
		agentID := r.URL.Query().Get("agent")
		var agentObj *model.Agent
		if agentID != "" {
			loaded, err := q.adminExposedAgent(ctx, agentID)
			if err != nil {
				return nil, err
			}
			agentObj = &loaded
		}
		items, err := a.Skills(ctx)
		if err != nil {
			return nil, err
		}
		type choice struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Title       string `json:"title,omitempty"`
			Description string `json:"description"`
			Selected    bool   `json:"selected,omitempty"`
			Disabled    bool   `json:"disabled,omitempty"`
			AutoLoaded  bool   `json:"autoLoaded,omitempty"`
			Source      string `json:"source,omitempty"`
		}
		out := []choice{}
		seenIDs := map[string]bool{}
		isDisabled := func(name string) bool {
			if agentObj == nil {
				return false
			}
			return slices.ContainsFunc(agentObj.Profile.DisabledSkills, func(n string) bool {
				return strings.EqualFold(n, name)
			})
		}
		for _, s := range items {
			if !s.Available {
				continue
			}
			seenIDs[s.ID] = true
			auto := !s.Managed && s.Origin != nil
			src := ""
			if s.Managed {
				src = "托管技能"
			} else if s.Origin != nil {
				src = filepath.Base(s.Origin.Directory)
			}
			selected := slices.Contains(s.AgentIDs, agentID)
			if agentObj != nil && slices.Contains(agentObj.Profile.Skills, s.Path) {
				selected = true
			}
			out = append(out, choice{
				ID:          s.ID,
				Name:        s.Name,
				Title:       s.Title,
				Description: s.Description,
				Selected:    selected,
				Disabled:    isDisabled(s.Name),
				AutoLoaded:  auto,
				Source:      src,
			})
		}
		if agentObj != nil && len(agentObj.Profile.Roots) > 0 {
			if sources, sErr := a.SkillSources(ctx, agentObj.Profile.Scope, agentObj.Profile.Provider); sErr == nil {
				for _, group := range sources {
					label := filepath.Base(group.Path)
					for _, s := range group.Skills {
						if !s.Available || seenIDs[s.ID] {
							continue
						}
						seenIDs[s.ID] = true
						out = append(out, choice{
							ID:          s.ID,
							Name:        s.Name,
							Title:       s.Title,
							Description: s.Description,
							Selected:    false,
							Disabled:    isDisabled(s.Name),
							AutoLoaded:  true,
							Source:      label,
						})
					}
				}
			}
		}
		return out, nil
	case "GET /peer/v1/projects":
		dataDir, err := workspace.Canonical(a.Store.Dir)
		if err != nil {
			return nil, err
		}
		projects, err := store.List[model.Project](ctx, a.Store.DB, `SELECT data FROM projects ORDER BY json_extract(data,'$.name'), id`)
		if err != nil {
			return nil, err
		}
		type projectChoice struct {
			ID            string       `json:"id"`
			Name          string       `json:"name"`
			Roots         []model.Root `json:"roots,omitempty"`
			PrimaryRootID string       `json:"primaryRootId,omitempty"`
		}
		out := []projectChoice{}
		for _, proj := range projects {
			allowed := true
			for _, root := range proj.Roots {
				if !workspace.PeerAllowsRoot(root.Path, dataDir) {
					allowed = false
					break
				}
			}
			if allowed {
				out = append(out, projectChoice{
					ID:            proj.ID,
					Name:          proj.Name,
					Roots:         proj.Roots,
					PrimaryRootID: proj.PrimaryRootID,
				})
			}
		}
		return out, nil
	default:
		roots, err := q.host.browseRoots(ctx)
		if err != nil {
			return nil, err
		}
		if r.URL.Query().Get("root") == "" {
			for i := range roots {
				roots[i].Path = ""
			}
			return roots, nil
		}
		dataDir, err := workspace.Canonical(a.Store.Dir)
		if err != nil {
			return nil, err
		}
		for _, root := range roots {
			if root.ID == r.URL.Query().Get("root") {
				return workspace.PeerList(ctx, root.Path, r.URL.Query().Get("path"), dataDir)
			}
		}
		return nil, os.ErrPermission
	}
}

type peerRootInput struct {
	ID        string `json:"id"`
	RootID    string `json:"rootId,omitempty"`
	Directory string `json:"directory,omitempty"`
	Path      string `json:"path,omitempty"`
}

type agentEdit struct {
	SkillIDs                 *[]string                    `json:"skillIds"`
	DisabledSkills           *[]string                    `json:"disabledSkills"`
	UpdatedAt                string                       `json:"updatedAt"`
	Avatar                   *model.Avatar                `json:"avatar"`
	LocalOnly                *bool                        `json:"localOnly"`
	Name                     *string                      `json:"name"`
	Description              *string                      `json:"description"`
	Instructions             *string                      `json:"instructions"`
	Provider                 *string                      `json:"provider"`
	Model                    *string                      `json:"model"`
	Effort                   *string                      `json:"effort"`
	Fast                     *bool                        `json:"fast"`
	Speed                    *string                      `json:"speed"`
	Permission               *model.AgentPermissionPolicy `json:"permission"`
	ProjectID                *string                      `json:"projectId"`
	RootID                   string                       `json:"rootId"`
	Directory                string                       `json:"directory"`
	Roots                    *[]peerRootInput             `json:"roots"`
	PrimaryRootID            *string                      `json:"primaryRootId"`
	DelegationPolicy         *model.DelegationPolicy      `json:"delegationPolicy"`
	Delegations              *[]model.DelegationRule      `json:"delegations"`
	AcceptDelegations        *bool                        `json:"acceptDelegations"`
	AllowRemoteDelegation    *bool                        `json:"allowRemoteDelegation"`
	MaxDelegationDepth       *int                         `json:"maxDelegationDepth"`
	DelegationWaitMode       *model.DelegationWaitMode    `json:"delegationWaitMode"`
	TaskConcurrency          *int                         `json:"taskConcurrency"`
	TaskStartIntervalMinutes *int                         `json:"taskStartIntervalMinutes"`
	TaskQueuePaused          *bool                        `json:"taskQueuePaused"`
	MemoryEnabled            *bool                        `json:"memoryEnabled"`
	MemoryIsolateExternal    *bool                        `json:"memoryIsolateExternal"`
	DisableNativeMemory      *bool                        `json:"disableNativeMemory"`
	Archived                 *bool                        `json:"archived"`
}

func (q *peerRequest) saveAgent(w http.ResponseWriter, r *http.Request) (any, error) {
	var in agentEdit
	if err := peerBody(w, r, &in); err != nil {
		return nil, err
	}
	q.host.configMu.Lock()
	defer q.host.configMu.Unlock()
	ctx := r.Context()
	a := q.host.App
	policy, err := q.host.peerPolicy(ctx, q.actor)
	if err != nil || !policy.level.Allows(p.AccessAdmin) {
		return nil, os.ErrPermission
	}
	var saved model.Agent
	if id := r.PathValue("id"); id != "" {
		saved, err = q.adminExposedAgent(ctx, id)
		if err != nil {
			return nil, err
		}
		if in.UpdatedAt == "" || in.UpdatedAt != saved.UpdatedAt {
			return nil, &app.Error{Status: 409, Message: "Agent configuration changed"}
		}
	}
	dataDir, err := workspace.Canonical(a.Store.Dir)
	if err != nil {
		return nil, err
	}

	existingPaths := map[string]bool{}
	for _, existing := range saved.Profile.Roots {
		if canon, cErr := workspace.Canonical(existing.Path); cErr == nil && workspace.PeerAllowsRoot(canon, dataDir) {
			existingPaths[canon] = true
		}
	}

	if in.ProjectID != nil && *in.ProjectID != "" {
		project, err := store.Get[model.Project](ctx, a.Store.DB, "SELECT data FROM projects WHERE id=?", *in.ProjectID)
		if err != nil {
			return nil, err
		}
		for _, root := range project.Roots {
			if !workspace.PeerAllowsRoot(root.Path, dataDir) {
				return nil, os.ErrPermission
			}
		}
		saved.Profile.ProjectID = project.ID
		saved.Profile.Scope = project.Scope
	} else if in.Roots != nil && len(*in.Roots) > 0 {
		resolved := make([]model.Root, 0, len(*in.Roots))
		for idx, item := range *in.Roots {
			var target string
			if item.RootID != "" {
				target, err = q.resolveBrowseSubdir(ctx, item.RootID, item.Directory, dataDir)
				if err != nil {
					return nil, err
				}
			} else if item.Path != "" {
				canon, cErr := workspace.Canonical(item.Path)
				if cErr != nil || !existingPaths[canon] {
					return nil, os.ErrPermission
				}
				target = canon
			} else {
				return nil, &app.Error{Status: 400, Message: "Invalid directory selection"}
			}
			rid := strings.TrimSpace(item.ID)
			if rid == "" {
				if idx == 0 {
					rid = "root"
				} else {
					rid = p.NewID()
				}
			}
			resolved = append(resolved, model.Root{ID: rid, Path: target})
		}
		primary := resolved[0].ID
		if in.PrimaryRootID != nil {
			for _, rt := range resolved {
				if rt.ID == *in.PrimaryRootID {
					primary = rt.ID
					break
				}
			}
		}
		if in.ProjectID != nil && *in.ProjectID == "" {
			saved.Profile.ProjectID = ""
		}
		saved.Profile.Scope = model.Scope{Roots: resolved, PrimaryRootID: primary}
		saved.Profile.WorktreeSetup = nil
	} else if in.RootID != "" {
		target, err := q.resolveBrowseSubdir(ctx, in.RootID, in.Directory, dataDir)
		if err != nil {
			return nil, err
		}
		saved.Profile.ProjectID = ""
		saved.Profile.Scope = model.Scope{Roots: []model.Root{{ID: "root", Path: target}}, PrimaryRootID: "root"}
		saved.Profile.WorktreeSetup = nil
	} else {
		if in.ProjectID != nil && *in.ProjectID == "" {
			saved.Profile.ProjectID = ""
		}
		if in.PrimaryRootID != nil && *in.PrimaryRootID != "" {
			for _, rt := range saved.Profile.Roots {
				if rt.ID == *in.PrimaryRootID {
					saved.Profile.PrimaryRootID = rt.ID
					break
				}
			}
		}
		if saved.ID == "" {
			return nil, &app.Error{Status: 400, Message: "Select an existing project or an allowed directory"}
		}
	}

	if in.SkillIDs != nil {
		skills, err := a.Skills(ctx)
		if err != nil {
			return nil, err
		}
		available := map[string]string{}
		for _, s := range skills {
			if s.Available {
				available[s.ID] = s.Path
			}
		}
		paths := make([]string, 0, len(*in.SkillIDs))
		for _, id := range *in.SkillIDs {
			path, ok := available[id]
			if !ok {
				return nil, &app.Error{Status: 400, Message: "Select an installed skill"}
			}
			paths = append(paths, path)
		}
		saved.Profile.Skills = paths
	}
	if in.DisabledSkills != nil {
		saved.Profile.DisabledSkills = *in.DisabledSkills
	}
	if in.Avatar != nil {
		if in.Avatar.Kind == "" {
			saved.Avatar = nil
		} else {
			av := *in.Avatar
			saved.Avatar = &av
		}
	}
	if in.LocalOnly != nil {
		saved.LocalOnly = *in.LocalOnly
	}
	if in.Name != nil {
		saved.Name = *in.Name
	}
	if in.Description != nil {
		saved.Profile.Description = *in.Description
	}
	if in.Instructions != nil {
		saved.Profile.Instructions = *in.Instructions
	}
	if in.Provider != nil {
		saved.Profile.Provider = *in.Provider
	}
	if in.Model != nil {
		saved.Profile.Model = *in.Model
	}
	if in.Effort != nil {
		saved.Profile.Effort = *in.Effort
	}
	if in.Fast != nil {
		saved.Profile.Fast = *in.Fast
	}
	if in.Speed != nil {
		saved.Profile.Speed = *in.Speed
		saved.Profile.Fast = *in.Speed == "fast"
	}
	if in.Permission != nil {
		saved.Profile.Permission = *in.Permission
	}
	if in.DelegationPolicy != nil {
		saved.Profile.DelegationPolicy = *in.DelegationPolicy
	}
	if in.Delegations != nil {
		saved.Profile.Delegations = *in.Delegations
	}
	if in.AcceptDelegations != nil {
		val := *in.AcceptDelegations
		saved.Profile.AcceptDelegations = &val
	}
	if in.AllowRemoteDelegation != nil {
		val := *in.AllowRemoteDelegation
		saved.Profile.AllowRemoteDelegation = &val
	}
	if in.MaxDelegationDepth != nil {
		saved.Profile.MaxDelegationDepth = *in.MaxDelegationDepth
	}
	if in.DelegationWaitMode != nil {
		saved.Profile.DelegationWaitMode = *in.DelegationWaitMode
	}
	if in.TaskConcurrency != nil {
		saved.Profile.TaskConcurrency = *in.TaskConcurrency
	}
	if in.TaskStartIntervalMinutes != nil {
		saved.Profile.TaskStartIntervalMinutes = *in.TaskStartIntervalMinutes
	}
	if in.TaskQueuePaused != nil {
		saved.Profile.TaskQueuePaused = *in.TaskQueuePaused
	}
	if in.MemoryEnabled != nil {
		val := *in.MemoryEnabled
		saved.Profile.MemoryEnabled = &val
	}
	if in.MemoryIsolateExternal != nil {
		val := *in.MemoryIsolateExternal
		saved.Profile.MemoryIsolateExternal = &val
	}
	if in.DisableNativeMemory != nil {
		saved.Profile.DisableNativeMemory = *in.DisableNativeMemory
	}
	if in.Archived != nil {
		saved.Archived = *in.Archived
	}
	saved, err = a.SavePeerAgent(ctx, saved, q.actor.scope)
	if err != nil {
		return nil, err
	}
	sanitizePeerAgent(&saved, p.AccessAdmin)
	saved.NodeID = a.Store.DeviceID
	return saved, nil
}
