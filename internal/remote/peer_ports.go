package remote

import (
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"lever/internal/app"
	"lever/internal/device"
	"lever/internal/workspace"
)

func clearPeerSocketDeadlines(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
}

func (q *peerRequest) listPorts(_ http.ResponseWriter, r *http.Request) (any, error) {
	return q.host.App.DiscoverPorts(r.Context())
}

func (q *peerRequest) probePort(_ http.ResponseWriter, r *http.Request) (any, error) {
	port, err := strconv.Atoi(r.PathValue("port"))
	if err != nil || port < 1 || port > 65535 {
		return nil, &app.Error{Status: 400, Message: "Invalid port number"}
	}
	for _, ex := range q.host.App.InternalPorts() {
		if ex == port {
			return nil, &app.Error{Status: 403, Message: "Cannot probe Lever internal port"}
		}
	}
	return device.ProbeHTTPPort(r.Context(), port), nil
}

func (q *peerRequest) connectPort(w http.ResponseWriter, r *http.Request) (any, error) {
	if r.Header.Get("Origin") != "" {
		return nil, os.ErrPermission
	}
	port, err := strconv.Atoi(r.PathValue("port"))
	if err != nil || port < 1 || port > 65535 {
		return nil, &app.Error{Status: 400, Message: "Invalid port number"}
	}
	// Security boundary: allow tunneling only to explicitly exposed ports or
	// responsive non-sensitive local HTTP dev servers.
	if !q.host.App.CanPeerConnectPort(r.Context(), port) {
		return nil, &app.Error{Status: 403, Message: "Port is not an active HTTP dev server and is not in exposed ports"}
	}
	clearPeerSocketDeadlines(w)
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
		Subprotocols:       []string{"binary"},
	})
	if err != nil {
		return nil, nil
	}
	defer ws.CloseNow()
	if err := device.BridgeWebSocketToLoopback(r.Context(), ws, port); err == nil {
		_ = ws.Close(websocket.StatusNormalClosure, "")
	}
	return nil, nil
}

func (q *peerRequest) screenShareStatus(_ http.ResponseWriter, r *http.Request) (any, error) {
	return q.host.App.ScreenShareStatus(r.Context())
}

func (q *peerRequest) connectPreview(w http.ResponseWriter, r *http.Request) (any, error) {
	if r.Header.Get("Origin") != "" {
		return nil, os.ErrPermission
	}
	qParams := r.URL.Query()
	initialURL := qParams.Get("url")
	width, _ := strconv.Atoi(qParams.Get("width"))
	height, _ := strconv.Atoi(qParams.Get("height"))
	clearPeerSocketDeadlines(w)
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return nil, nil
	}
	defer ws.CloseNow()
	_ = workspace.ServeRemotePreview(r.Context(), ws, initialURL, width, height, q.host.App.InternalPorts())
	return nil, nil
}

func (q *peerRequest) browserUseStatus(_ http.ResponseWriter, r *http.Request) (any, error) {
	return q.host.App.BrowserUseStatus(r.Context())
}

func (q *peerRequest) startBrowserUse(_ http.ResponseWriter, r *http.Request) (any, error) {
	return q.host.App.StartBrowserUse(r.Context())
}

func (q *peerRequest) stopBrowserUse(_ http.ResponseWriter, r *http.Request) (any, error) {
	return q.host.App.StopBrowserUse(r.Context())
}

func (q *peerRequest) setBrowserUseOwner(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		TabID string `json:"tabId,omitempty"`
		Owner string `json:"owner"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return nil, &app.Error{Status: 400, Message: err.Error()}
	}
	return q.host.App.SetBrowserUseOwner(r.Context(), in.TabID, in.Owner)
}

func (q *peerRequest) createBrowserUseTab(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		URL string `json:"url,omitempty"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return nil, &app.Error{Status: 400, Message: err.Error()}
	}
	return q.host.App.CreateBrowserUseTab(r.Context(), in.URL)
}

func (q *peerRequest) closeBrowserUseTab(_ http.ResponseWriter, r *http.Request) (any, error) {
	if err := q.host.App.CloseBrowserUseTab(r.Context(), r.PathValue("id")); err != nil {
		return nil, err
	}
	return map[string]bool{"closed": true}, nil
}

func (q *peerRequest) connectBrowserUse(w http.ResponseWriter, r *http.Request) (any, error) {
	if r.Header.Get("Origin") != "" {
		return nil, os.ErrPermission
	}
	qp := r.URL.Query()
	tabID := qp.Get("tabId")
	width, _ := strconv.Atoi(qp.Get("width"))
	height, _ := strconv.Atoi(qp.Get("height"))
	clearPeerSocketDeadlines(w)
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return nil, nil
	}
	defer ws.CloseNow()
	_ = q.host.App.ServeBrowserUseStream(r.Context(), ws, tabID, width, height)
	return nil, nil
}
