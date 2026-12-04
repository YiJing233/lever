package multinode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"

	"github.com/coder/websocket"
	p "lever/internal/remoteproto"
)

type PortForwardInfo struct {
	ID         string `json:"id"`
	NodeID     string `json:"nodeId"`
	RemotePort int    `json:"remotePort"`
	LocalPort  int    `json:"localPort"`
	URL        string `json:"url"`
}

type activePortForward struct {
	info     PortForwardInfo
	listener net.Listener
	cancel   context.CancelFunc
}

// MobilePortForwarder exposes remote node localhost ports on mobile loopback
// (127.0.0.1:<ephemeral>) by tunneling each accepted TCP stream over the
// authenticated peer/Hub WebSocket endpoint /ports/{port}/connect.
type MobilePortForwarder struct {
	mu      sync.Mutex
	entries map[string]*activePortForward
}

func (m *MobilePortForwarder) Start(dir *MobileDirectory, nodeID string, remotePort int) (PortForwardInfo, error) {
	if remotePort < 1 || remotePort > 65535 {
		return PortForwardInfo{}, errors.New("无效的端口号")
	}
	n := dir.node(nodeID)
	if n == nil {
		return PortForwardInfo{}, errors.New("设备未配对")
	}
	st := n.Status()
	if !st.Online {
		return PortForwardInfo{}, errors.New("设备离线")
	}
	if !st.AccessLevel.Allows(p.AccessWorkspace) {
		return PortForwardInfo{}, errors.New("端口转发需要工作区访问权限")
	}

	m.mu.Lock()
	if m.entries == nil {
		m.entries = map[string]*activePortForward{}
	}
	// Reuse existing forward for the same (nodeID, remotePort) pair.
	for _, e := range m.entries {
		if e.info.NodeID == nodeID && e.info.RemotePort == remotePort {
			info := e.info
			m.mu.Unlock()
			return info, nil
		}
	}
	m.mu.Unlock()

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return PortForwardInfo{}, err
	}
	localPort := ln.Addr().(*net.TCPAddr).Port
	id := p.NewID()
	info := PortForwardInfo{
		ID:         id,
		NodeID:     nodeID,
		RemotePort: remotePort,
		LocalPort:  localPort,
		URL:        fmt.Sprintf("http://127.0.0.1:%d", localPort),
	}
	ctx, cancel := context.WithCancel(context.Background())
	entry := &activePortForward{info: info, listener: ln, cancel: cancel}

	m.mu.Lock()
	for _, e := range m.entries {
		if e.info.NodeID == nodeID && e.info.RemotePort == remotePort {
			info := e.info
			m.mu.Unlock()
			_ = ln.Close()
			return info, nil
		}
	}
	m.entries[id] = entry
	m.mu.Unlock()

	go m.acceptLoop(ctx, dir, nodeID, remotePort, ln)
	return info, nil
}

func (m *MobilePortForwarder) Stop(id string) {
	m.mu.Lock()
	entry := m.entries[id]
	delete(m.entries, id)
	m.mu.Unlock()
	if entry != nil {
		entry.cancel()
		_ = entry.listener.Close()
	}
}

func (m *MobilePortForwarder) List() []PortForwardInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]PortForwardInfo, 0, len(m.entries))
	for _, e := range m.entries {
		out = append(out, e.info)
	}
	return out
}

func (m *MobilePortForwarder) CloseAll() {
	m.mu.Lock()
	all := m.entries
	m.entries = nil
	m.mu.Unlock()
	for _, e := range all {
		e.cancel()
		_ = e.listener.Close()
	}
}

func (m *MobilePortForwarder) acceptLoop(ctx context.Context, dir *MobileDirectory, nodeID string, remotePort int, ln net.Listener) {
	defer ln.Close()
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go func(c net.Conn) {
			defer c.Close()
			n := dir.node(nodeID)
			if n == nil {
				return
			}
			routePath := "/ports/" + strconv.Itoa(remotePort) + "/connect"
			ws, _, err := websocket.Dial(ctx, "ws://peer"+routePath, &websocket.DialOptions{
				HTTPClient: &http.Client{
					Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
						return n.Open(r.Context(), r.Method, routePath, nil, r.Header)
					}),
				},
			})
			if err != nil {
				return
			}
			defer ws.CloseNow()
			bridgeTCPToWebSocket(ctx, c, ws)
		}(conn)
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func bridgeTCPToWebSocket(ctx context.Context, conn net.Conn, ws *websocket.Conn) {
	ws.SetReadLimit(16 << 20)
	cCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{}, 2)

	// TCP -> WS
	go func() {
		defer func() { done <- struct{}{} }()
		buf := make([]byte, 32*1024)
		for {
			n, err := conn.Read(buf)
			if n > 0 {
				if wErr := ws.Write(cCtx, websocket.MessageBinary, buf[:n]); wErr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	// WS -> TCP
	go func() {
		defer func() { done <- struct{}{} }()
		for {
			_, data, err := ws.Read(cCtx)
			if err != nil {
				return
			}
			if len(data) > 0 {
				if _, wErr := conn.Write(data); wErr != nil {
					return
				}
			}
		}
	}()

	select {
	case <-cCtx.Done():
	case <-done:
	}
	_ = ws.Close(websocket.StatusNormalClosure, "")
	if err := conn.Close(); err != nil && !errors.Is(err, io.EOF) {
		_ = err
	}
}
