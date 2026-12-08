package httpapi

import (
	"net/http"

	"lever/internal/app"
	"lever/internal/model"
)

func (s *Server) textGenerationRoutes(mux *http.ServeMux) {
	a := s.App
	mux.HandleFunc("GET /api/text-generators", func(w http.ResponseWriter, r *http.Request) {
		v, err := a.TextGenerators(r.Context())
		respond(w, v, err)
	})
	mux.HandleFunc("POST /api/text-generators", func(w http.ResponseWriter, r *http.Request) {
		var in model.TextGeneratorInput
		if err := read(w, r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		v, err := a.CreateTextGenerator(r.Context(), in)
		respond(w, v, err)
	})
	mux.HandleFunc("PUT /api/text-generators/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in model.TextGeneratorInput
		if err := read(w, r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		v, err := a.UpdateTextGenerator(r.Context(), r.PathValue("id"), in)
		respond(w, v, err)
	})
	mux.HandleFunc("PATCH /api/text-generators/{id}/enabled", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Enabled *bool `json:"enabled"`
		}
		if err := read(w, r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		if in.Enabled == nil {
			respond(w, nil, &app.Error{Status: http.StatusBadRequest, Message: "enabled is required"})
			return
		}
		v, err := a.SetTextGeneratorEnabled(r.Context(), r.PathValue("id"), *in.Enabled)
		respond(w, v, err)
	})
	mux.HandleFunc("DELETE /api/text-generators/{id}", func(w http.ResponseWriter, r *http.Request) {
		respond(w, map[string]bool{"deleted": true}, a.DeleteTextGenerator(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("GET /api/text-generators/{id}/models", func(w http.ResponseWriter, r *http.Request) {
		refresh := r.URL.Query().Get("refresh") == "true" || r.URL.Query().Get("refresh") == "1"
		v, err := a.TextGeneratorModels(r.Context(), r.PathValue("id"), refresh)
		respond(w, v, err)
	})
	mux.HandleFunc("POST /api/text-generators/models", func(w http.ResponseWriter, r *http.Request) {
		var in model.TextGeneratorModelsInput
		if err := read(w, r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		v, err := a.ListTextGeneratorModels(r.Context(), in)
		respond(w, v, err)
	})
	mux.HandleFunc("POST /api/text-generators/test", func(w http.ResponseWriter, r *http.Request) {
		var in model.TextGeneratorTestInput
		if err := read(w, r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		v, err := a.TestTextGenerator(r.Context(), in)
		respond(w, v, err)
	})
	mux.HandleFunc("GET /api/settings/text-generation", func(w http.ResponseWriter, r *http.Request) {
		v, err := a.TextGenerationSettings(r.Context())
		respond(w, v, err)
	})
	mux.HandleFunc("PUT /api/settings/text-generation", func(w http.ResponseWriter, r *http.Request) {
		var in model.TextGenerationSettings
		if err := read(w, r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		v, err := a.SaveTextGenerationSettings(r.Context(), in)
		respond(w, v, err)
	})
}
