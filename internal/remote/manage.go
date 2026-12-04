package remote

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"lever/internal/store"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"lever/internal/app"
	"lever/internal/bonjour"
	"lever/internal/device"
	"lever/internal/model"
	p "lever/internal/remoteproto"
)

type Management struct {
	AccessLevel     p.AccessLevel     `json:"accessLevel,omitempty"`
	ReadOnlyFS      *bool             `json:"readOnlyFs,omitempty"`
	RequireApproval *bool             `json:"requireApproval,omitempty"`
	Operation       string            `json:"operation,omitempty"`
	ControllerID    string            `json:"controllerId,omitempty"`
	Name            string            `json:"name,omitempty"`
	NoteVersion     string            `json:"noteVersion,omitempty"`
	Enabled         bool              `json:"enabled,omitempty"`
	AllAgents       bool              `json:"allAgents,omitempty"`
	AgentIDs        []string          `json:"agentIds,omitempty"`
	Operations      []string          `json:"operations,omitempty"`
	Action          string            `json:"action"`
	Scope           model.SharedScope `json:"scope"`
	Pair            PairConfig        `json:"pair,omitempty"`
	AgentID         string            `json:"agentId,omitempty"`
	ID              string            `json:"id,omitempty"`
	Method          string            `json:"method,omitempty"`
	Path            string            `json:"path,omitempty"`
	Body            json.RawMessage   `json:"body,omitempty"`
}

func (h *Host) Paired() bool {
	var paired bool
	_ = h.App.Store.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM remote_memberships WHERE origin<>'' OR lan=1)
		OR EXISTS(SELECT 1 FROM remote_trusted_controllers)
		OR EXISTS(SELECT 1 FROM remote_peers)`).Scan(&paired)
	return paired
}
func (h *Host) Manage(ctx context.Context, in Management) (any, error) {
	switch in.Action {
	case "discover_peers":
		peers, err := bonjour.BrowsePeers(ctx)
		return slices.DeleteFunc(peers, func(peer bonjour.PeerHint) bool { return peer.ID == h.App.Store.DeviceID }), err
	case "probe_peer":
		if in.ID != "" {
			var err error
			in.Path, err = bonjour.Discover(ctx, in.ID)
			if err != nil {
				return nil, err
			}
		}
		id, err := p.ProbeLANIdentity(ctx, strings.TrimSpace(in.Path))
		if err != nil {
			return nil, err
		}
		if in.ID != "" && in.ID != id.ID {
			return nil, errors.New("discovered device identity changed")
		}
		return map[string]any{
			"address":     in.Path,
			"id":          id.ID,
			"name":        id.Name,
			"platform":    id.Platform,
			"keyTag":      p.LANKeyTag(id.PublicKey),
			"fingerprint": p.Fingerprint(id.PublicKey),
			"link":        p.DirectPairLink(in.Path, id.ID, id.PublicKey, "confirm", id.Name),
		}, nil
	case "browse_roots":
		return h.browseRoots(ctx)
	case "add_browse_root", "remove_browse_root":
		h.configMu.Lock()
		defer h.configMu.Unlock()
		if in.Action == "add_browse_root" {
			return h.addBrowseRoot(ctx, in.Path)
		}
		_, err := h.App.Store.DB.ExecContext(ctx, "DELETE FROM remote_browse_roots WHERE id=?", in.ID)
		return true, err
	case "local_only":
		table := ""
		switch in.Operation {
		case "agent":
			table = "agents"
		case "chat":
			table = "chats"
		default:
			return nil, errors.New("select an Agent or Chat")
		}
		err := h.App.Store.Write(ctx, func(tx *sql.Tx) error {
			result, err := tx.Exec("UPDATE "+table+" SET data=json_set(data,'$.localOnly',json(?)) WHERE id=?", store.JSON(in.Enabled), in.ID)
			if err != nil {
				return err
			}
			if n, _ := result.RowsAffected(); n != 1 {
				return sql.ErrNoRows
			}
			// Invalidate existing mirrored children, including legacy clients' paged cursors.
			_, err = tx.Exec("UPDATE remote_memberships SET epoch=?,version=version+1,acked=0", p.NewID())
			return err
		})
		if err == nil {
			h.invalidateAllPeerRealtime(false)
			h.notifyHubPolicyAll("")
		}
		return true, err
	case "diagnostics":
		bindings, err := h.Bindings(ctx)
		return map[string]any{"nodeId": h.App.Store.DeviceID, "bindings": bindings, "nodes": h.NodeStatus()}, err
	case "peers":
		return store.List[map[string]any](ctx, h.App.Store.DB, "SELECT json_object('nodeId',node_id,'name',name,'platform',platform,'address',address) FROM remote_peers ORDER BY name,node_id")
	case "forget_peer":
		if in.ID == "" {
			return nil, errors.New("select a paired peer")
		}
		key, peers, err := h.directPeerLookup(ctx)
		if err != nil {
			return nil, err
		}
		var matched bool
		for _, peer := range peers {
			if peer.Membership.Hub.ID == in.ID {
				matched = true
				peer.Key = key
				short, cancel := context.WithTimeout(ctx, 5*time.Second)
				_ = h.lanClient.UnpairDirect(short, peer, in.ID)
				cancel()
				h.lanClient.Forget(peer)
				break
			}
		}
		if !matched {
			return nil, sql.ErrNoRows
		}
		err = h.App.Store.Write(ctx, func(tx *sql.Tx) error {
			if _, err := tx.Exec("DELETE FROM remote_trusted_controllers WHERE hub=? AND space=? AND controller=?", h.App.Store.DeviceID, h.App.Store.DeviceID, in.ID); err != nil {
				return err
			}
			if _, err := tx.Exec("DELETE FROM remote_pending_controllers WHERE hub=? AND space=? AND controller=?", h.App.Store.DeviceID, h.App.Store.DeviceID, in.ID); err != nil {
				return err
			}
			if _, err := tx.Exec("DELETE FROM remote_private_chats WHERE hub=? AND space=? AND controller=?", h.App.Store.DeviceID, h.App.Store.DeviceID, in.ID); err != nil {
				return err
			}
			_, err := tx.Exec("DELETE FROM remote_peers WHERE node_id=?", in.ID)
			return err
		})
		if err != nil {
			return nil, err
		}
		h.nodesMu.Lock()
		if n := h.nodes[in.ID]; n != nil {
			n.cancel()
			delete(h.nodes, in.ID)
		}
		h.nodesMu.Unlock()
		h.disconnectPeerRealtime(h.App.Store.DeviceID, h.App.Store.DeviceID, in.ID)
		h.reload()
		return true, nil
	case "status":
		return h.Bindings(ctx)
	case "local_info":
		hostName, _ := os.Hostname()
		if hostName == "" {
			hostName = "Lever"
		}
		h.mu.Lock()
		lanAddr, lanAddrs, lanError := h.lanAddr, slices.Clone(h.lanAddrs), h.lanError
		h.mu.Unlock()
		return map[string]any{
			"deviceId":       h.App.Store.DeviceID,
			"hostName":       hostName,
			"platform":       runtime.GOOS,
			"login":          device.LoginEnabled(h.App.Store.Dir),
			"loginSupported": runtime.GOOS == "darwin" || runtime.GOOS == "windows",
			"lanAddr":        lanAddr,
			"lanAddrs":       lanAddrs,
			"lanAddrLink":    p.DirectAddrLink(lanAddr, h.App.Store.DeviceID, hostName),
			"lanError":       lanError,
			"policy":         readLocalPolicy(ctx, h.App.Store.DB),
		}, nil
	case "login":
		return true, device.SetLogin(h.App.Store.Dir, in.Enabled)
	case "lan_ticket":
		h.configMu.Lock()
		defer h.configMu.Unlock()
		return h.IssueLANTicket(ctx)
	case "pair":
		params, direct, err := p.ParseDirectPairLink(in.Pair.Link)
		if err != nil {
			return nil, err
		}
		var wasLAN bool
		_ = h.App.Store.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM remote_memberships WHERE lan=1)").Scan(&wasLAN)
		if direct && params.Reciprocal && in.Pair.Role == p.Workstation && !in.Pair.NoControl {
			if err = p.ResolveDirectPair(ctx, &params); err != nil {
				return nil, err
			}
			if params.HostID == h.App.Store.DeviceID {
				return nil, errors.New("cannot pair this device with itself")
			}
			in.Pair.Link = p.DirectPairLink(params.LANAddr, params.HostID, params.HostPub, params.Code, params.HostName)
			in.Pair.reciprocal, err = h.returnGrant(ctx, p.Identity{ID: params.HostID, PublicKey: params.HostPub})
			if err != nil {
				return nil, err
			}
		}
		v, err := PairStore(ctx, h.App.Store, in.Pair)
		if err != nil && !wasLAN && in.Pair.reciprocal != nil {
			_, _ = h.App.Store.DB.ExecContext(ctx, "UPDATE remote_memberships SET lan=0 WHERE hub=? AND space=?", h.App.Store.DeviceID, h.App.Store.DeviceID)
			_, _ = h.syncLAN(false)
		}
		h.reload()
		return v, err
	}
	if in.Scope.HubID == "" || in.Scope.SpaceID == "" {
		bindings, err := h.Bindings(ctx)
		if err != nil {
			return nil, err
		}
		switch in.Action {
		case "access", "lan", "expose_all", "expose", "hide", "allow_delegation":
			var chosen *Binding
			for i := range bindings {
				if bindings[i].Role.Executes() && (chosen == nil || bindings[i].Direct) {
					chosen = &bindings[i]
				}
			}
			if chosen != nil {
				in.Scope = chosen.SharedScope
			} else if len(bindings) == 0 {
				scope, _, err := h.ensureDirectScope(ctx, in.Action == "lan" && in.Enabled)
				if err != nil {
					return nil, err
				}
				in.Scope = scope
			} else {
				in.Scope = bindings[0].SharedScope
			}
		case "unpair", "devices", "control", "share_note", "preview_note":
			var hubs []Binding
			for _, b := range bindings {
				if !b.Direct {
					hubs = append(hubs, b)
				}
			}
			if len(hubs) == 1 {
				in.Scope = hubs[0].SharedScope
			} else if len(bindings) == 1 {
				in.Scope = bindings[0].SharedScope
			} else {
				return nil, errors.New("select a paired Hub and space")
			}
		default:
			if len(bindings) == 1 {
				in.Scope = bindings[0].SharedScope
			} else if in.ControllerID != "" {
				for _, b := range bindings {
					var match bool
					_ = h.App.Store.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM remote_trusted_controllers WHERE hub=?1 AND space=?2 AND controller=?3)
						OR EXISTS(SELECT 1 FROM remote_pending_controllers WHERE hub=?1 AND space=?2 AND controller=?3)`,
						b.HubID, b.SpaceID, in.ControllerID).Scan(&match)
					if match {
						in.Scope = b.SharedScope
						break
					}
				}
				if in.Scope.HubID == "" && in.Action == "trust" {
					var hubs []Binding
					for _, b := range bindings {
						if !b.Direct {
							hubs = append(hubs, b)
						}
					}
					if len(hubs) == 1 {
						in.Scope = hubs[0].SharedScope
					}
				}
			}
			if in.Scope.HubID == "" || in.Scope.SpaceID == "" {
				return nil, errors.New("select a paired Hub and space")
			}
		}
	}
	st, err := stateFor(ctx, h.App.Store, in.Scope)
	if err != nil {
		return nil, err
	}
	isPersonal := st.Origin == "" || st.Membership.SpaceKind == "personal"
	const personalExecCond = `(origin='' OR coalesce(json_extract(credential,'$.spaceKind'),'personal')='personal') AND json_extract(credential,'$.role') IN ('workstation','executor')`
	switch in.Action {
	case "access":
		if !st.Membership.Role.Executes() {
			return nil, errors.New("executor role required")
		}
		if in.AccessLevel != "" && !in.AccessLevel.Allows(p.AccessChat) {
			return nil, errors.New("invalid access level")
		}
		h.configMu.Lock()
		defer h.configMu.Unlock()
		if in.RequireApproval != nil && !*in.RequireApproval && st.Origin != "" && st.Membership.SpaceKind != "personal" {
			return nil, errors.New("automatic trust requires a personal space")
		}
		if !isPersonal {
			_, err := h.App.Store.DB.ExecContext(ctx, `INSERT INTO remote_access(hub,space,level,read_only,confirm)
				VALUES(?,?,coalesce(nullif(?,''),'workspace'),coalesce(?,0),coalesce(?,1))
				ON CONFLICT(hub,space) DO UPDATE SET level=coalesce(nullif(?,''),level),read_only=coalesce(?,read_only),confirm=coalesce(?,confirm)`,
				in.Scope.HubID, in.Scope.SpaceID, in.AccessLevel, in.ReadOnlyFS, in.RequireApproval, in.AccessLevel, in.ReadOnlyFS, in.RequireApproval)
			if err == nil {
				h.invalidatePeerRealtimeScope(in.Scope, false)
				h.notifyHubPolicy(in.Scope, "")
			}
			return true, err
		}
		err = h.App.Store.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`INSERT INTO remote_access(hub,space,level,read_only,confirm)
				SELECT m.hub,m.space,coalesce(nullif(?1,''),'workspace'),coalesce(?2,0),CASE WHEN m.origin='' THEN 0 ELSE coalesce(?3,0) END
				FROM remote_memberships m WHERE `+personalExecCond+`
				ON CONFLICT(hub,space) DO UPDATE SET
					level=coalesce(nullif(?1,''),remote_access.level),
					read_only=coalesce(?2,remote_access.read_only),
					confirm=CASE WHEN (SELECT origin FROM remote_memberships WHERE hub=remote_access.hub AND space=remote_access.space)='' THEN 0 ELSE coalesce(?3,remote_access.confirm) END`,
				in.AccessLevel, in.ReadOnlyFS, in.RequireApproval)
			return err
		})
		if err == nil {
			h.invalidateAllPeerRealtime(false)
			h.notifyHubPolicyAll("")
		}
		return true, err
	case "pending_controllers", "discard_controller", "trust", "untrust", "rename_trusted", "permission", "set_permissions", "trusted":
		return h.manageController(ctx, st, in)
	case "share_note", "preview_note":
		return h.note(ctx, st, in)
	case "allow_delegation":
		if !st.Membership.Role.Executes() {
			return nil, errors.New("device has no executor role")
		}
		h.configMu.Lock()
		defer h.configMu.Unlock()
		if isPersonal {
			_, err = h.App.Store.DB.ExecContext(ctx, "UPDATE remote_memberships SET allow_delegation=? WHERE "+personalExecCond, in.Enabled)
		} else {
			_, err = h.App.Store.DB.ExecContext(ctx, "UPDATE remote_memberships SET allow_delegation=? WHERE hub=? AND space=?", in.Enabled, in.Scope.HubID, in.Scope.SpaceID)
		}
		return true, err
	case "expose_all":
		if !st.Membership.Role.Executes() {
			return nil, errors.New("device has no executor role")
		}
		h.configMu.Lock()
		defer h.configMu.Unlock()
		err = h.App.Store.Write(ctx, func(tx *sql.Tx) error {
			if in.Enabled {
				if _, err := tx.Exec("UPDATE agents SET data=json_remove(data,'$.localOnly') WHERE coalesce(json_extract(data,'$.archived'),0)=0 AND coalesce(json_extract(data,'$.localOnly'),0)!=0"); err != nil {
					return err
				}
			}
			if isPersonal {
				if _, err := tx.Exec("UPDATE remote_memberships SET expose_all=?,version=version+1 WHERE "+personalExecCond, in.Enabled); err != nil {
					return err
				}
				_, err := tx.Exec(`INSERT INTO shared_sync_log(hub,space,kind,object_id,version,chat_id)
SELECT m.hub,m.space,'agent',a.id,m.version,'' FROM remote_memberships m CROSS JOIN agents a
WHERE `+personalExecCond+`
ON CONFLICT(hub,space,kind,object_id) DO UPDATE SET version=excluded.version,chat_id=''`)
				return err
			}
			if _, err := tx.Exec("UPDATE remote_memberships SET expose_all=?,version=version+1 WHERE hub=? AND space=?", in.Enabled, in.Scope.HubID, in.Scope.SpaceID); err != nil {
				return err
			}
			_, err := tx.Exec(`INSERT INTO shared_sync_log(hub,space,kind,object_id,version,chat_id)
SELECT m.hub,m.space,'agent',a.id,m.version,'' FROM remote_memberships m CROSS JOIN agents a
WHERE m.hub=? AND m.space=?
ON CONFLICT(hub,space,kind,object_id) DO UPDATE SET version=excluded.version,chat_id=''`, in.Scope.HubID, in.Scope.SpaceID)
			return err
		})
		if err == nil {
			if isPersonal {
				h.invalidateAllPeerRealtime(false)
				h.notifyHubPolicyAll("")
			} else {
				h.invalidatePeerRealtimeScope(in.Scope, false)
				h.notifyHubPolicy(in.Scope, "")
			}
		}
		return true, err
	case "expose", "hide":
		if !st.Membership.Role.Executes() {
			return nil, errors.New("device has no executor role")
		}
		h.configMu.Lock()
		defer h.configMu.Unlock()
		err = h.App.Store.Write(ctx, func(tx *sql.Tx) error {
			if in.Action == "hide" {
				if isPersonal {
					_, err := tx.Exec("DELETE FROM hub_exposed_agents WHERE agent_id=? AND EXISTS(SELECT 1 FROM remote_memberships m WHERE m.hub=hub_exposed_agents.hub AND m.space=hub_exposed_agents.space AND "+personalExecCond+")", in.AgentID)
					return err
				}
				_, err := tx.Exec("DELETE FROM hub_exposed_agents WHERE hub=? AND space=? AND agent_id=?", in.Scope.HubID, in.Scope.SpaceID, in.AgentID)
				return err
			}
			var id string
			if err := tx.QueryRow("SELECT id FROM agents WHERE id=? AND coalesce(json_extract(data,'$.archived'),0)=0", in.AgentID).Scan(&id); err != nil {
				return err
			}
			if _, err := tx.Exec("UPDATE agents SET data=json_remove(data,'$.localOnly') WHERE id=? AND coalesce(json_extract(data,'$.localOnly'),0)!=0", id); err != nil {
				return err
			}
			if isPersonal {
				_, err := tx.Exec("INSERT OR IGNORE INTO hub_exposed_agents SELECT hub,space,? FROM remote_memberships WHERE "+personalExecCond, id)
				return err
			}
			_, err := tx.Exec("INSERT OR IGNORE INTO hub_exposed_agents VALUES(?,?,?)", in.Scope.HubID, in.Scope.SpaceID, id)
			return err
		})
		if err == nil {
			if isPersonal {
				h.invalidateAllPeerRealtime(false)
				h.notifyHubPolicyAll("")
			} else {
				h.invalidatePeerRealtimeScope(in.Scope, false)
				h.notifyHubPolicy(in.Scope, "")
			}
		}
		return true, err
	case "private_grants":
		return store.List[privateGrant](ctx, h.App.Store.DB, "SELECT json_object('controllerId',g.controller,'chatId',g.chat,'title',json_extract(c.data,'$.title')) FROM remote_private_chats g JOIN chats c ON c.id=g.chat WHERE g.hub=? AND g.space=? ORDER BY g.chat", in.Scope.HubID, in.Scope.SpaceID)
	case "grant_private", "revoke_private":
		if !st.Membership.Role.Executes() {
			return nil, errors.New("executor role required")
		}
		if _, err := uuid.Parse(in.ControllerID); err != nil {
			return nil, errors.New("select a paired controller")
		}
		h.configMu.Lock()
		defer h.configMu.Unlock()
		if in.Action == "revoke_private" {
			_, err := h.App.Store.DB.ExecContext(ctx, "DELETE FROM remote_private_chats WHERE hub=? AND space=? AND chat=? AND controller=?", in.Scope.HubID, in.Scope.SpaceID, in.ID, in.ControllerID)
			return true, err
		}
		err = h.App.Store.Write(ctx, func(tx *sql.Tx) error {
			var id string
			if err := tx.QueryRow("SELECT id FROM chats WHERE id=? AND json_type(data,'$.sharedScope') IS NULL", in.ID).Scan(&id); err != nil {
				return err
			}
			_, err := tx.Exec("INSERT OR IGNORE INTO remote_private_chats VALUES(?,?,?,?)", in.Scope.HubID, in.Scope.SpaceID, in.ControllerID, id)
			return err
		})
		return true, err
	case "lan":
		if !st.Membership.Role.Executes() {
			return nil, errors.New("executor role required")
		}
		if isPersonal {
			if in.Enabled {
				_, _, _ = h.ensureDirectScope(ctx, true)
			}
			_, err = h.App.Store.DB.ExecContext(ctx, "UPDATE remote_memberships SET lan=? WHERE "+personalExecCond, in.Enabled)
		} else {
			_, err = h.App.Store.DB.ExecContext(ctx, "UPDATE remote_memberships SET lan=? WHERE hub=? AND space=?", in.Enabled, in.Scope.HubID, in.Scope.SpaceID)
		}
		if err == nil {
			if in.Enabled {
				_, _ = h.syncLAN(true)
			} else if isPersonal {
				h.invalidateAllPeerRealtime(true)
			} else {
				h.invalidatePeerRealtimeScope(in.Scope, true)
			}
		}
		h.reload()
		return true, err
	case "unpair":
		h.configMu.Lock()
		defer h.configMu.Unlock()
		return true, h.Unpair(ctx, in.Scope)
	case "inbox":
		if !st.Membership.Role.Executes() {
			return nil, errors.New("executor role required")
		}
		local, err := h.lanInbox(ctx, in.Scope)
		if err != nil || st.Origin == "" {
			return local, err
		}
		var others []p.InboxItem
		if err = st.Do(ctx, "GET", st.SpacePath()+"/inbox", nil, &others); err != nil {
			if len(local) > 0 {
				return local, nil
			}
			return nil, err
		}
		seen := map[string]bool{}
		for _, v := range local {
			seen[v.Intent.ID] = true
		}
		for _, v := range others {
			if !seen[v.Intent.ID] {
				local = append(local, v)
			}
		}
		return local, nil
	case "devices":
		var result json.RawMessage
		err := st.Do(ctx, "GET", st.SpacePath()+"/"+in.Action, nil, &result)
		if err == nil {
			var devs []p.Device
			if json.Unmarshal(result, &devs) == nil {
				h.pruneRevokedHubControllers(ctx, in.Scope, devs)
			}
		}
		return result, err
	case "accept", "decline":
		h.configMu.Lock()
		defer h.configMu.Unlock()
		if result, ok, err := h.reviewPeerDelegation(ctx, st, in); ok {
			return result, err
		}
		if result, ok, err := h.reviewLAN(ctx, in); ok {
			return result, err
		}
		return h.review(ctx, st, in)
	case "control":
		if out, ok, err := h.lanClient.Local(ctx, st, in.Method, in.Path, in.Body); ok {
			return out, err
		}
		out, err := Control(ctx, st, in.Method, in.Path, in.Body)
		if err == nil && in.Method == http.MethodDelete {
			if id, ok := strings.CutPrefix(in.Path, st.SpacePath()+"/devices/"); ok && id != "" && !strings.Contains(id, "/") {
				h.pruneRevokedHubControllers(ctx, in.Scope, []p.Device{{Identity: p.Identity{ID: id}, Revoked: true}})
				h.reload()
			}
		}
		return out, err
	default:
		return nil, errors.New("unknown device management action")
	}
}
func Control(ctx context.Context, st p.ClientState, method, path string, body json.RawMessage) (json.RawMessage, error) {
	if !st.Membership.Role.Controls() {
		return nil, errors.New("controller role required")
	}
	if path != "/api/me" {
		root := st.SpacePath() + "/"
		suffix, ok := strings.CutPrefix(path, root)
		if !ok {
			return nil, errors.New("outside paired space")
		}
		switch strings.SplitN(suffix, "/", 2)[0] {
		case "devices", "tasks", "tickets", "nodes":
		default:
			return nil, errors.New("unknown control resource")
		}
	}
	switch method {
	case "GET", "POST", "PATCH", "DELETE":
	default:
		return nil, errors.New("unsupported method")
	}
	var out json.RawMessage
	req, err := st.Request(ctx, method, path, body)
	if err == nil {
		err = p.Exchange(st.HTTPClient(), req, &out)
	}
	return out, err
}
func (h *Host) review(ctx context.Context, st p.ClientState, in Management) (p.Receipt, error) {
	var out p.Receipt
	target := st.SpacePath() + "/inbox/" + url.PathEscape(in.ID)
	var item p.InboxItem
	if err := st.Do(ctx, "GET", target, nil, &item); err != nil {
		return out, err
	}
	if item.Intent.ID != in.ID || item.Intent.DeviceID != st.Membership.DeviceID || item.Intent.ActorUserID == "" {
		return out, errors.New("invalid command authority")
	}
	switch item.Receipt.Status {
	case "accepted", "failed", "declined", "cancelled":
		return item.Receipt, nil
	}
	if in.Action == "authorized" {
		ok, err := h.permitted(ctx, in.Scope, item.Intent)
		if err != nil || !ok {
			return item.Receipt, err
		}
	}
	if rec, err := h.App.RemoteReceipt(ctx, in.Scope, item.Intent); err == nil {
		if item.Receipt.Status == "pending" && rec.Status == "accepted" {
			// LAN already committed this operation before its reply was lost.
			// Claim the relay copy before publishing that same durable receipt.
			if err := st.Do(ctx, "POST", target, p.Receipt{ID: rec.ID, Status: "reviewing"}, nil); err != nil {
				return rec, err
			}
		}
		return rec, st.Do(ctx, "POST", target, rec, nil)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if in.Action == "decline" {
		out, err := h.App.RememberRemoteDecision(ctx, in.Scope, item.Intent, p.Receipt{ID: in.ID, Status: "declined"})
		if err != nil {
			return out, err
		}
		return out, st.Do(ctx, "POST", target, out, nil)
	}
	out = p.Receipt{ID: in.ID, Status: "reviewing"}
	if err := st.Do(ctx, "POST", target, out, nil); err != nil {
		return out, err
	}
	rec, err := h.App.ReviewRemote(ctx, in.Scope, item.Intent)
	if err != nil {
		var rejection *app.Error
		if errors.As(err, &rejection) || errors.Is(err, sql.ErrNoRows) {
			failed := p.Receipt{ID: in.ID, Status: "failed", Detail: "Host rejected this command"}
			failed, saveErr := h.App.RememberRemoteDecision(ctx, in.Scope, item.Intent, failed)
			if saveErr != nil {
				return out, errors.Join(err, saveErr)
			}
			if reportErr := st.Do(ctx, "POST", target, failed, nil); reportErr != nil {
				return out, errors.Join(err, reportErr)
			}
		}
		return out, err
	}
	return rec, st.Do(ctx, "POST", target, rec, nil)
}
func (h *Host) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var in Management
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		d.DisallowUnknownFields()
		if err := d.Decode(&in); err != nil {
			http.Error(w, "invalid management request", 400)
			return
		}
		result, err := h.Manage(r.Context(), in)
		if err != nil {
			code := 400
			var e *p.HTTPError
			var ae *app.Error
			if errors.As(err, &ae) {
				code = ae.Status
			}
			if errors.As(err, &e) {
				code = e.Status
			}
			w.WriteHeader(code)
			json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(result)
	})
}

type privateGrant struct {
	ControllerID string `json:"controllerId"`
	ChatID       string `json:"chatId"`
	Title        string `json:"title"`
}
