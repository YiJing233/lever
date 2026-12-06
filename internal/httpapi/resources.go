package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"lever/internal/model"
)

func noteParagraphNodes(body string) []json.RawMessage {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	out := make([]json.RawMessage, 0, len(lines))
	for _, line := range lines {
		node := map[string]any{"type": "paragraph"}
		if line != "" {
			node["content"] = []map[string]any{{"type": "text", "text": line}}
		}
		if raw, err := json.Marshal(node); err == nil {
			out = append(out, raw)
		}
	}
	return out
}

func noteDocFromText(body string) (json.RawMessage, error) {
	return json.Marshal(map[string]any{
		"type":    "doc",
		"content": noteParagraphNodes(body),
	})
}

func appendTextToNoteDoc(existing json.RawMessage, body string) (json.RawMessage, error) {
	var doc struct {
		Type    string            `json:"type"`
		Content []json.RawMessage `json:"content"`
	}
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &doc)
	}
	if doc.Type == "" {
		doc.Type = "doc"
	}
	doc.Content = append(doc.Content, noteParagraphNodes(body)...)
	return json.Marshal(doc)
}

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
