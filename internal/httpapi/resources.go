package httpapi

import (
	"net/http"
	"strconv"

	"lever/internal/model"
)

func (s *Server) resourceRoutes(mux *http.ServeMux) {
	a := s.App
	mux.HandleFunc("GET /api/references/resources", func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		groups, err := a.ResourceReferences(r.Context(), r.URL.Query().Get("q"), limit)
		respond(w, groups, err)
	})
	mux.HandleFunc("GET /api/references/resources/read", func(w http.ResponseWriter, r *http.Request) {
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		doc, err := a.ReadResourceDocument(r.Context(), model.ResourceReadInput{
			ID:     r.URL.Query().Get("id"),
			Offset: offset,
			Limit:  limit,
		})
		respond(w, doc, err)
	})
	mux.HandleFunc("GET /api/resources", func(w http.ResponseWriter, r *http.Request) {
		sources, err := a.ResourceSources(r.Context())
		respond(w, sources, err)
	})
	mux.HandleFunc("POST /api/resources/query", func(w http.ResponseWriter, r *http.Request) {
		var in model.ResourceQueryInput
		if err := readLimit(w, r, &in, 32<<10); err != nil {
			respond(w, nil, err)
			return
		}
		res, err := a.QueryResourceSource(r.Context(), in)
		respond(w, res, err)
	})
	mux.HandleFunc("POST /api/resources/read", func(w http.ResponseWriter, r *http.Request) {
		var in model.ResourceReadInput
		if err := readLimit(w, r, &in, 16<<10); err != nil {
			respond(w, nil, err)
			return
		}
		doc, err := a.ReadResourceDocument(r.Context(), in)
		respond(w, doc, err)
	})
}
