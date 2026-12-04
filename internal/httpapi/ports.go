package httpapi

import (
	"net/http"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"lever/internal/app"
	"lever/internal/device"
	"lever/internal/model"
	"lever/internal/workspace"
)

func clearSocketDeadlines(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
}

func (s *Server) listPorts(w http.ResponseWriter, r *http.Request) {
	ports, err := s.App.DiscoverPorts(r.Context())
	respond(w, ports, err)
}

func (s *Server) probePort(w http.ResponseWriter, r *http.Request) {
	port, err := strconv.Atoi(r.PathValue("port"))
	if err != nil || port < 1 || port > 65535 {
		respond(w, nil, &app.Error{Status: 400, Message: "Invalid port number"})
		return
	}
	respond(w, device.ProbeHTTPPort(r.Context(), port), nil)
}

func (s *Server) exposedPorts(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.App.ExposedPorts(r.Context())
	respond(w, cfg, err)
}

func (s *Server) saveExposedPorts(w http.ResponseWriter, r *http.Request) {
	var in model.ExposedPortsConfig
	if err := read(w, r, &in); err != nil {
		respond(w, nil, err)
		return
	}
	cfg, err := s.App.SaveExposedPorts(r.Context(), in)
	respond(w, cfg, err)
}

func (s *Server) connectPort(w http.ResponseWriter, r *http.Request) {
	port, err := strconv.Atoi(r.PathValue("port"))
	if err != nil || port < 1 || port > 65535 {
		respond(w, nil, &app.Error{Status: 400, Message: "Invalid port number"})
		return
	}
	clearSocketDeadlines(w)
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
		Subprotocols:       []string{"binary"},
	})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	if err := device.BridgeWebSocketToLoopback(r.Context(), ws, port); err == nil {
		_ = ws.Close(websocket.StatusNormalClosure, "")
	}
}

func (s *Server) screenShareStatus(w http.ResponseWriter, r *http.Request) {
	status, err := s.App.ScreenShareStatus(r.Context())
	respond(w, status, err)
}

func (s *Server) setScreenShare(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := read(w, r, &in); err != nil {
		respond(w, nil, err)
		return
	}
	status, err := s.App.SetScreenShareEnabled(r.Context(), in.Enabled)
	respond(w, status, err)
}

func (s *Server) connectPreview(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	initialURL := q.Get("url")
	width, _ := strconv.Atoi(q.Get("width"))
	height, _ := strconv.Atoi(q.Get("height"))
	clearSocketDeadlines(w)
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	_ = workspace.ServeRemotePreview(r.Context(), ws, initialURL, width, height, s.App.InternalPorts())
}
