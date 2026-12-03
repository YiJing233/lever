package hub

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"lever/internal/model"
	"lever/internal/realtime"
	p "lever/internal/remoteproto"
	"lever/internal/tunnelmux"
)

func (h *Hub) initRealtime() error {
	broker, err := realtime.New(realtime.Config{
		Authorize:         h.authorizeRealtime,
		AuthenticateToken: h.authenticateRealtimeToken,
		CheckOrigin: func(r *http.Request) bool {
			return true
		},
	})
	if err != nil {
		return err
	}
	h.realtime = broker
	return nil
}

func (h *Hub) authenticateRealtimeToken(ctx context.Context, rawToken string) (string, error) {
	tok, err := realtime.ParseDeviceToken(rawToken)
	if err != nil {
		return "", err
	}
	digest := p.Digest([]byte(tok.Bearer))
	var space, device, user string
	var role p.Role
	var pub []byte
	err = h.rdb().QueryRowContext(ctx, "SELECT space_id,id,user_id,role,pub FROM devices WHERE token=? AND revoked=0", digest).
		Scan(&space, &device, &user, &role, &pub)
	if err != nil || !role.Controls() {
		return "", errors.New("unauthorized device")
	}
	if tok.SpaceID != "" && tok.SpaceID != space {
		return "", errors.New("space mismatch")
	}
	now := time.Now()
	if !tok.Verify(ed25519.PublicKey(pub), now) {
		return "", errors.New("invalid signature")
	}
	if !h.consumeNonce(digest, tok.Nonce, now.Unix()) {
		return "", errors.New("replayed nonce")
	}
	return space + "\x00" + user, nil
}

func (h *Hub) authorizeRealtime(ctx context.Context, userID, channel string) bool {
	space, user, ok := strings.Cut(userID, "\x00")
	if !ok || user == "" {
		return false
	}
	if strings.HasPrefix(channel, "space:") {
		targetSpace := strings.TrimPrefix(channel, "space:")
		if space != "" && targetSpace != space {
			return false
		}
		var member bool
		err := h.rdb().QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM memberships WHERE space_id=? AND user_id=?)", targetSpace, user).Scan(&member)
		return err == nil && member
	}
	if strings.HasPrefix(channel, "node:") {
		rest := strings.TrimPrefix(channel, "node:")
		nodeID, _, hasSuffix := strings.Cut(rest, ":")
		if !hasSuffix || nodeID == "" {
			return false
		}
		var allowed bool
		err := h.rdb().QueryRowContext(ctx, `SELECT EXISTS(
			SELECT 1 FROM devices d
			JOIN spaces s ON s.id=d.space_id
			JOIN memberships m ON m.space_id=s.id AND m.user_id=?
			WHERE d.id=? AND d.revoked=0 AND d.role IN ('workstation','executor')
			AND (?='' OR d.space_id=?)
			AND (s.kind<>'personal' OR d.user_id=?)
		)`, user, nodeID, space, space, user).Scan(&allowed)
		return err == nil && allowed
	}
	return false
}

func (h *Hub) serveRealtime(w http.ResponseWriter, r *http.Request, _ principal) error {
	if h.realtime == nil {
		return problem{http.StatusServiceUnavailable, "realtime broker unavailable"}
	}
	// If HTTP credentials (browser cookie or Ed25519 Authorization header) are
	// present, validate them on the upgrade; otherwise delegate to Centrifuge's
	// per-reconnect signed ConnectEvent.Token authenticator.
	if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
		a, err := h.authenticate(r)
		if err != nil {
			return err
		}
		if !a.role.Controls() {
			return denied
		}
		space := r.PathValue("space")
		if space != "" {
			if a.device != "" && space != a.space {
				return denied
			}
			var member bool
			if err := h.rdb().QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM memberships WHERE space_id=? AND user_id=?)", space, a.user).Scan(&member); err != nil || !member {
				return denied
			}
		} else {
			space = a.space
		}
		h.realtime.ServeClient(w, r, space+"\x00"+a.user)
		return nil
	}
	h.realtime.ServeClient(w, r, "")
	return nil
}

func (h *Hub) publishSpaceEvent(ev realtime.SpaceEvent) {
	if h.realtime == nil || ev.SpaceID == "" {
		return
	}
	_, _ = h.realtime.Publish(realtime.SpaceChannel(ev.SpaceID), ev)
}

func (h *Hub) loadNodeCursor(k deviceKey) model.SyncCursor {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.nodeCursors[k]
}

func (h *Hub) saveNodeCursor(k deviceKey, cur model.SyncCursor) {
	h.mu.Lock()
	if h.nodeCursors == nil {
		h.nodeCursors = make(map[deviceKey]model.SyncCursor)
	}
	h.nodeCursors[k] = cur
	h.mu.Unlock()
}

// bridgeNodeRealtime maintains a SINGLE upstream event stream over the Host's
// unified tunnel and fans out every event to Hub's embedded Centrifuge channels
// (node:<id>:overview, node:<id>:chat:<chatId>, node:<id>:live:<chatId>, node:<id>:works).
// It persists the last (epoch, sequence) per node in memory so brief tunnel
// reconnects resume cleanly without losing intermediate events, while epoch
// mismatches or event-window overflows deterministically propagate `reset`.
func (h *Hub) bridgeNodeRealtime(ctx context.Context, k deviceKey, user string, session tunnelmux.Session) {
	if h.realtime == nil || session == nil {
		return
	}
	online := true
	h.publishSpaceEvent(realtime.SpaceEvent{Type: "node-status", SpaceID: k.space, DeviceID: k.device, Online: &online})
	defer func() {
		offline := false
		h.publishSpaceEvent(realtime.SpaceEvent{Type: "node-status", SpaceID: k.space, DeviceID: k.device, Online: &offline})
	}()

	transport := ownerTransport(session)
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}

	saved := h.loadNodeCursor(k)
	after := "latest"
	epoch := saved.Epoch
	if saved.Sequence > 0 {
		after = strconv.FormatInt(saved.Sequence, 10)
	}
	for ctx.Err() == nil {
		q := "after=" + url.QueryEscape(after) + "&live=1&toolOutput=lazy"
		if epoch != "" {
			q += "&epoch=" + url.QueryEscape(epoch)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet,
			"http://peer.invalid/peer/v1/events?"+q, nil)
		if err != nil {
			return
		}
		req.Header.Set("X-Lever-Actor-User", user)
		req.Header.Set("X-Lever-Actor-Node", h.identity.ID)
		resp, err := client.Do(req)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-session.CloseChan():
				return
			case <-time.After(time.Second):
				continue
			}
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			select {
			case <-ctx.Done():
				return
			case <-session.CloseChan():
				return
			case <-time.After(2 * time.Second):
				continue
			}
		}

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64<<10), 4<<20)
		var eventType string
		var lastID string
		for scanner.Scan() {
			line := scanner.Text()
			if line == "" {
				eventType = ""
				continue
			}
			if strings.HasPrefix(line, ":") {
				continue
			}
			if v, ok := strings.CutPrefix(line, "event:"); ok {
				eventType = strings.TrimSpace(v)
				continue
			}
			if v, ok := strings.CutPrefix(line, "id:"); ok {
				lastID = strings.TrimSpace(v)
				if lastID != "" {
					after = lastID
					if seq, err := strconv.ParseInt(lastID, 10, 64); err == nil && seq > 0 {
						h.saveNodeCursor(k, model.SyncCursor{Epoch: epoch, Sequence: seq})
					}
				}
				continue
			}
			if data, ok := strings.CutPrefix(line, "data:"); ok {
				payload := strings.TrimSpace(data)
				if eventType == "reset" {
					epoch = ""
					if seq, err := strconv.ParseInt(lastID, 10, 64); err == nil && seq >= 0 {
						h.saveNodeCursor(k, model.SyncCursor{Epoch: "", Sequence: seq})
					}
					realtime.RouteRemoteEvent(h.realtime, k.device, model.Event{Type: "reset", NodeID: k.device})
					continue
				}
				var ev model.Event
				if json.Unmarshal([]byte(payload), &ev) == nil {
					if eventType == "run-progress" && ev.Type == "" {
						ev.Type = "run-progress"
					}
					if ev.Epoch != "" {
						epoch = ev.Epoch
					}
					if ev.Sequence > 0 {
						after = strconv.FormatInt(ev.Sequence, 10)
						h.saveNodeCursor(k, model.SyncCursor{Epoch: epoch, Sequence: ev.Sequence})
					}
					realtime.RouteRemoteEvent(h.realtime, k.device, ev)
				}
			}
		}
		resp.Body.Close()

		select {
		case <-ctx.Done():
			return
		case <-session.CloseChan():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}
