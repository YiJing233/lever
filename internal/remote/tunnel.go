package remote

import (
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
	"lever/internal/model"
	p "lever/internal/remoteproto"
	"lever/internal/tunnelmux"
)

type quicAuthHandshake struct {
	Path    string      `json:"path"`
	Headers http.Header `json:"headers"`
}

type quicAuthReply struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// dialHubTunnel establishes a single unified multiplexed tunnel to Hub.
// When Hub serves HTTPS and advertises a QUIC port, it attempts QUIC first
// (UDP with native connection migration) and falls back seamlessly to
// SMUX-over-WebSocket (/ws/tunnel) over HTTPS/443.
func (h *Host) dialHubTunnel(ctx context.Context, st p.ClientState, quicPort int) (tunnelmux.Session, *tunnelmux.ControlConn, error) {
	if quicPort > 0 && strings.HasPrefix(st.Origin, "https://") {
		if session, ctrl, err := h.dialQUICTunnel(ctx, st, quicPort); err == nil {
			return session, ctrl, nil
		}
	}
	return h.dialWSTunnel(ctx, st)
}

func (h *Host) dialQUICTunnel(ctx context.Context, st p.ClientState, quicPort int) (tunnelmux.Session, *tunnelmux.ControlConn, error) {
	u, err := url.Parse(st.Origin)
	if err != nil {
		return nil, nil, err
	}
	host := u.Hostname()
	if host == "" {
		return nil, nil, errors.New("missing hub host")
	}
	addr := net.JoinHostPort(host, fmt.Sprintf("%d", quicPort))
	tlsCfg := st.TLSConfig()
	if tlsCfg == nil {
		tlsCfg = &tls.Config{MinVersion: tls.VersionTLS13}
	} else {
		tlsCfg = tlsCfg.Clone()
		tlsCfg.MinVersion = tls.VersionTLS13
	}
	if tlsCfg.ServerName == "" {
		tlsCfg.ServerName = host
	}
	dialCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	conn, err := tunnelmux.DialQUIC(dialCtx, addr, tlsCfg)
	cancel()
	if err != nil {
		return nil, nil, err
	}
	session := tunnelmux.NewQUICSession(conn)
	authCtx, authCancel := context.WithTimeout(ctx, 5*time.Second)
	authStream, err := session.OpenStream(authCtx)
	authCancel()
	if err != nil {
		_ = session.Close()
		return nil, nil, err
	}
	req, err := st.Request(ctx, http.MethodGet, "/ws/tunnel", nil)
	if err != nil {
		_ = session.Close()
		return nil, nil, err
	}
	ctrl := tunnelmux.NewControlConn(authStream)
	if err := ctrl.WriteFrame(quicAuthHandshake{Path: "/ws/tunnel", Headers: req.Header}); err != nil {
		_ = session.Close()
		return nil, nil, err
	}
	_ = ctrl.SetReadDeadline(time.Now().Add(5 * time.Second))
	var reply quicAuthReply
	err = ctrl.ReadFrame(&reply)
	_ = ctrl.SetReadDeadline(time.Time{})
	if err != nil || !reply.OK {
		_ = session.Close()
		if reply.Error != "" {
			return nil, nil, errors.New(reply.Error)
		}
		if err != nil {
			return nil, nil, err
		}
		return nil, nil, errors.New("quic tunnel auth rejected")
	}
	return session, ctrl, nil
}

func (h *Host) dialWSTunnel(ctx context.Context, st p.ClientState) (tunnelmux.Session, *tunnelmux.ControlConn, error) {
	m := st.Membership
	req, err := st.Request(ctx, http.MethodGet, "/ws/tunnel", nil)
	if err != nil {
		return nil, nil, err
	}
	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	ws, resp, err := websocket.Dial(dialCtx, req.URL.String(), &websocket.DialOptions{
		HTTPHeader: req.Header,
		HTTPClient: st.StreamingClient(),
	})
	cancel()
	if resp != nil {
		var body string
		if resp.StatusCode == http.StatusUnauthorized && resp.Body != nil {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			body = string(b)
		}
		if resp.StatusCode == http.StatusUnauthorized && (resp.Header.Get(p.HeaderRevoked) == "1" || !strings.Contains(body, "clock skew")) {
			_ = h.App.Store.Write(ctx, func(tx *sql.Tx) error {
				_, err := tx.Exec("DELETE FROM remote_memberships WHERE hub=? AND space=? AND json_extract(credential,'$.token')=?", m.Hub.ID, m.SpaceID, m.Token)
				return err
			})
			h.reload()
		} else if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			_, _ = h.App.Store.DB.ExecContext(ctx, "UPDATE remote_memberships SET policy=-1 WHERE hub=? AND space=? AND json_extract(credential,'$.token')=?", m.Hub.ID, m.SpaceID, m.Token)
		}
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
	}
	if err != nil {
		return nil, nil, err
	}
	conn := websocket.NetConn(ctx, ws, websocket.MessageBinary)
	session, err := tunnelmux.NewSMUXServer(conn)
	if err != nil {
		_ = ws.CloseNow()
		return nil, nil, err
	}
	// Accept Stream #1 as the dedicated bidirectional control stream before handing
	// session to http.Server.Serve for /peer/v1/* traffic.
	acceptDone := make(chan struct{})
	var ctrlStream net.Conn
	var acceptErr error
	go func() {
		defer close(acceptDone)
		ctrlStream, acceptErr = session.Accept()
	}()
	select {
	case <-acceptDone:
	case <-time.After(10 * time.Second):
		_ = session.Close()
		<-acceptDone
		return nil, nil, errors.New("tunnel control stream timed out")
	case <-ctx.Done():
		_ = session.Close()
		<-acceptDone
		return nil, nil, ctx.Err()
	}
	if acceptErr != nil {
		_ = session.Close()
		return nil, nil, acceptErr
	}
	return session, tunnelmux.NewControlConn(ctrlStream), nil
}

func (h *Host) serveTunnelPeer(ctx context.Context, st p.ClientState, session tunnelmux.Session) {
	scope := model.SharedScope{HubID: st.Membership.Hub.ID, SpaceID: st.Membership.SpaceID}
	server := http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Lever-Actor-User") != st.Membership.UserID {
				http.Error(w, "owner required", http.StatusForbidden)
				return
			}
			h.servePeer(w, r, peerActor{
				scope:    scope,
				user:     st.Membership.UserID,
				device:   r.Header.Get("X-Lever-Actor-Node"),
				draining: r.Header.Get("X-Lever-Draining") == "1",
			})
		}),
	}
	go func() {
		<-ctx.Done()
		_ = server.Close()
	}()
	_ = server.Serve(session)
}
