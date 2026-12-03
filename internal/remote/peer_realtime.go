package remote

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"lever/internal/model"
	"lever/internal/realtime"
	p "lever/internal/remoteproto"
)

func peerRealtimeUserID(hubID, spaceID, controllerID string) string {
	return hubID + "\x00" + spaceID + "\x00" + controllerID
}

func (h *Host) ensureRealtime() *realtime.Broker {
	h.rtOnce.Do(func() {
		nodeID := h.App.Store.DeviceID
		broker, err := realtime.New(realtime.Config{
			CheckOrigin:       func(*http.Request) bool { return true },
			AuthenticateToken: h.authenticateLANRealtimeToken,
			Authorize: func(ctx context.Context, userID, channel string) bool {
				parts := strings.Split(userID, "\x00")
				if len(parts) < 2 {
					return false
				}
				hubID, spaceID := parts[0], parts[1]
				prefix := "node:" + nodeID + ":"
				if !strings.HasPrefix(channel, prefix) {
					return false
				}
				rest := strings.TrimPrefix(channel, prefix)
				if rest == "overview" || rest == "works" {
					return true
				}
				if chatID, ok := strings.CutPrefix(rest, "chat:"); ok {
					return h.peerChatVisible(ctx, hubID, spaceID, chatID)
				}
				if chatID, ok := strings.CutPrefix(rest, "live:"); ok {
					return h.peerChatVisible(ctx, hubID, spaceID, chatID)
				}
				return false
			},
		})
		if err != nil {
			return
		}
		parentCtx := h.ctx
		if parentCtx == nil {
			parentCtx = context.Background()
		}
		rtCtx, rtCancel := context.WithCancel(parentCtx)
		h.rt = broker
		h.rtCancel = rtCancel
		go realtime.BridgeStore(rtCtx, h.App.Store, broker, realtime.BridgeOptions{NodeID: nodeID})
	})
	return h.rt
}

// authenticateLANRealtimeToken validates a per-connect Ed25519-signed LANToken
// carrying the controller's Host-issued SignedGrant and single-use nonce.
func (h *Host) authenticateLANRealtimeToken(ctx context.Context, rawToken string) (string, error) {
	tok, err := realtime.ParseLANToken(rawToken)
	if err != nil {
		return "", err
	}
	grant, err := p.ParseGrant(tok.Grant)
	if err != nil {
		return "", errors.New("invalid grant")
	}
	g := grant.Grant
	now := time.Now()
	var policy int64
	var raw string
	if err := h.App.Store.DB.QueryRowContext(ctx, "SELECT credential,policy FROM remote_memberships WHERE hub=? AND space=? AND lan=1", g.HubID, g.SpaceID).Scan(&raw, &policy); err != nil {
		return "", errors.New("LAN disabled")
	}
	var m p.Membership
	if json.Unmarshal([]byte(raw), &m) != nil || !m.Role.Executes() || policy <= 0 || policy != g.Policy || !grant.Authentic(m.Hub, h.App.Store.DeviceID, m.SpaceID) {
		return "", errors.New("invalid LAN authorization")
	}
	if !tok.Verify(g.Controller.PublicKey, now) {
		return "", errors.New("invalid LAN token signature")
	}
	if !h.consumeLANNonce(tok.Nonce, now.Unix()) {
		return "", errors.New("replayed LAN nonce")
	}
	if g.Expires <= now.Unix() {
		var trusted bool
		if err := h.App.Store.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM remote_trusted_controllers WHERE hub=? AND space=? AND controller=? AND pub=?)", g.HubID, g.SpaceID, g.Controller.ID, g.Controller.PublicKey).Scan(&trusted); err != nil || !trusted || m.UserID != g.UserID {
			return "", errors.New("expired LAN grant")
		}
	} else if g.Expires > now.Add(5*time.Minute+5*time.Second).Unix() {
		return "", errors.New("invalid LAN expiry")
	}
	actor := peerActor{
		scope:    model.SharedScope{HubID: g.HubID, SpaceID: g.SpaceID},
		user:     g.UserID,
		device:   g.Controller.ID,
		draining: g.Draining,
		lan:      &g,
	}
	pp, err := h.peerPolicy(ctx, actor)
	if err != nil || !pp.level.Allows(p.AccessChat) {
		return "", errors.New("peer access denied")
	}
	return peerRealtimeUserID(g.HubID, g.SpaceID, g.Controller.ID), nil
}

func (h *Host) disconnectPeerRealtime(hubID, spaceID, controllerID string) {
	if h == nil || h.rt == nil || hubID == "" || spaceID == "" || controllerID == "" {
		return
	}
	_ = h.rt.DisconnectUser(peerRealtimeUserID(hubID, spaceID, controllerID))
}

func (h *Host) serveLANRealtime(w http.ResponseWriter, r *http.Request) {
	broker := h.ensureRealtime()
	if broker == nil {
		http.Error(w, "realtime unavailable", http.StatusServiceUnavailable)
		return
	}
	ctrl := http.NewResponseController(w)
	_ = ctrl.SetReadDeadline(time.Time{})
	_ = ctrl.SetWriteDeadline(time.Time{})
	broker.ServeClient(w, r, "")
}

func (h *Host) peerChatVisible(ctx context.Context, hubID, spaceID, chatID string) bool {
	if chatID == "" {
		return false
	}
	var exists bool
	err := h.App.Store.ReadDB().QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM peer_chats WHERE hub=? AND space=? AND chat_id=?)", hubID, spaceID, chatID).Scan(&exists)
	return err == nil && exists
}

func (q *peerRequest) serveRealtime(w http.ResponseWriter, r *http.Request) (any, error) {
	broker := q.host.ensureRealtime()
	if broker == nil {
		http.Error(w, "realtime unavailable", http.StatusServiceUnavailable)
		return nil, nil
	}
	ctrl := http.NewResponseController(w)
	_ = ctrl.SetReadDeadline(time.Time{})
	_ = ctrl.SetWriteDeadline(time.Time{})
	uid := peerRealtimeUserID(q.actor.scope.HubID, q.actor.scope.SpaceID, q.actor.device)
	broker.ServeClient(w, r, uid)
	return nil, nil
}
