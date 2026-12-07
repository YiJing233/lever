package httpapi

import (
	"net/http"
	"strconv"

	"github.com/coder/websocket"
	"lever/internal/model"
)

func (s *Server) browserUseRoutes(mux *http.ServeMux) {
	a := s.App
	mux.HandleFunc("GET /api/browser-use", func(w http.ResponseWriter, r *http.Request) {
		v, err := a.BrowserUseStatus(r.Context())
		respond(w, v, err)
	})
	mux.HandleFunc("PUT /api/browser-use", func(w http.ResponseWriter, r *http.Request) {
		var in model.BrowserUseSettings
		if err := read(w, r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		v, err := a.SaveBrowserUseSettings(r.Context(), in)
		respond(w, v, err)
	})
	mux.HandleFunc("POST /api/browser-use/start", func(w http.ResponseWriter, r *http.Request) {
		v, err := a.StartBrowserUse(r.Context())
		respond(w, v, err)
	})
	mux.HandleFunc("POST /api/browser-use/stop", func(w http.ResponseWriter, r *http.Request) {
		v, err := a.StopBrowserUse(r.Context())
		respond(w, v, err)
	})
	mux.HandleFunc("POST /api/browser-use/control", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			TabID string `json:"tabId,omitempty"`
			Owner string `json:"owner"`
		}
		if err := read(w, r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		v, err := a.SetBrowserUseOwner(r.Context(), in.TabID, in.Owner)
		respond(w, v, err)
	})
	mux.HandleFunc("POST /api/browser-use/tabs", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			URL string `json:"url,omitempty"`
		}
		if err := read(w, r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		v, err := a.CreateBrowserUseTab(r.Context(), in.URL)
		respond(w, v, err)
	})
	mux.HandleFunc("DELETE /api/browser-use/tabs/{id}", func(w http.ResponseWriter, r *http.Request) {
		respond(w, map[string]bool{"closed": true}, a.CloseBrowserUseTab(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("GET /api/browser-use/stream", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		tabID := q.Get("tabId")
		width, _ := strconv.Atoi(q.Get("width"))
		height, _ := strconv.Atoi(q.Get("height"))
		clearSocketDeadlines(w)
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer ws.CloseNow()
		_ = a.ServeBrowserUseStream(r.Context(), ws, tabID, width, height)
	})
}
