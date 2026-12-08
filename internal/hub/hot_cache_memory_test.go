package hub

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"lever/internal/model"
	p "lever/internal/remoteproto"
)

func TestIsAgentMemoryCachePath(t *testing.T) {
	valid := []string{
		"agents/agent-1/memory",
		"agents/abc_123/memory",
		"agents/a%20b/memory",
	}
	for _, path := range valid {
		if !isAgentMemoryCachePath(path) {
			t.Fatalf("expected %q to match agent memory cache path", path)
		}
	}
	invalid := []string{
		"agents//memory",
		"agents/a/b/memory",
		"agents/agent-1/files",
		"agents/agent-1/memory/extra",
		"overview",
		"tasks/notes/n1",
	}
	for _, path := range invalid {
		if isAgentMemoryCachePath(path) {
			t.Fatalf("expected %q NOT to match agent memory cache path", path)
		}
	}
}

func TestHotCacheAvatarOfflineServeAndPrune(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.SetRGBA(0, 0, color.RGBA{R: 80, G: 140, B: 240, A: 255})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := pngBuf.Bytes()
	avatarID := fmt.Sprintf("%x", sha256.Sum256(pngBytes))

	if !isAvatarCachePath("avatars/" + avatarID) {
		t.Fatalf("expected valid avatar cache path")
	}
	if isAvatarCachePath("avatars/not-hex") || isAvatarCachePath("avatars/"+avatarID+"/extra") {
		t.Fatalf("expected invalid avatar cache paths to be rejected")
	}

	h, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err := h.Setup("owner", "a fixture password"); err != nil {
		t.Fatal(err)
	}
	var space, user string
	if err := h.db.QueryRow("SELECT space_id,user_id FROM memberships").Scan(&space, &user); err != nil {
		t.Fatal(err)
	}

	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	hostID := p.NewID()
	node := p.NodeDescriptor{
		NodeID:                hostID,
		PublicKey:             pub,
		ProtocolVersion:       1,
		MinCompatibleProtocol: 1,
		Features:              []string{p.FeaturePeer, p.FeatureHotCache},
		AccessLevel:           p.AccessAdmin,
		CacheEpoch:            "epoch-1",
		CacheRevision:         1,
	}
	nodeJSON, _ := json.Marshal(node)
	if _, err := h.db.Exec(
		"INSERT INTO devices(space_id,id,user_id,name,platform,role,pub,token,generation,node) VALUES(?,?,?,'host','darwin',?,?,?,?,?)",
		space, hostID, user, p.Executor, []byte(pub), p.Digest([]byte(p.Token())), 1, string(nodeJSON),
	); err != nil {
		t.Fatal(err)
	}

	var currentAvatar *model.Avatar = &model.Avatar{Kind: "image", Value: avatarID}
	avatarFetches := 0
	mockOwner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/peer/v1/cache/index":
			idx := p.CacheIndex{
				NodeOverview: p.NodeOverview{
					Node: node,
					Agents: []model.Agent{{
						ID:     "ag-1",
						Name:   "Alpha",
						Avatar: currentAvatar,
					}},
				},
			}
			_ = json.NewEncoder(w).Encode(idx)
		case "/peer/v1/agents/ag-1/memory":
			_ = json.NewEncoder(w).Encode(model.AgentMemory{})
		case "/peer/v1/avatars/" + avatarID:
			avatarFetches++
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockOwner.Close()

	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		cloned := req.Clone(req.Context())
		cloned.URL.Scheme = "http"
		cloned.URL.Host = strings.TrimPrefix(mockOwner.URL, "http://")
		return http.DefaultTransport.RoundTrip(cloned)
	})}

	k := deviceKey{space: space, device: hostID}
	if err := h.refreshHot(context.Background(), k, user, 1, client); err != nil {
		t.Fatalf("refreshHot #1: %v", err)
	}
	if avatarFetches != 1 {
		t.Fatalf("avatarFetches after first sync = %d, want 1", avatarFetches)
	}
	// Second sync with same avatar must NOT refetch immutable content.
	if err := h.refreshHot(context.Background(), k, user, 1, client); err != nil {
		t.Fatalf("refreshHot #2: %v", err)
	}
	if avatarFetches != 1 {
		t.Fatalf("avatarFetches after second sync = %d, want 1", avatarFetches)
	}

	// Serve offline via cachedNode -> returns raw PNG with immutable headers.
	req := httptest.NewRequest("GET", "/api/nodes/"+hostID+"/avatars/"+avatarID, nil)
	req.SetPathValue("route", "avatars/"+avatarID)
	rec := httptest.NewRecorder()
	if err := h.cachedNode(rec, req, k, node, user); err != nil {
		t.Fatalf("cachedNode offline avatar: %v", err)
	}
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), pngBytes) ||
		rec.Header().Get("Content-Type") != "image/png" ||
		!strings.Contains(rec.Header().Get("Cache-Control"), "immutable") ||
		rec.Header().Get("X-Lever-Source") != "cache" {
		t.Fatalf("unexpected cached avatar response: code=%d headers=%v len=%d", rec.Code, rec.Header(), rec.Body.Len())
	}

	// Removing avatar from agent prunes cached avatar row on next refresh.
	currentAvatar = nil
	if err := h.refreshHot(context.Background(), k, user, 1, client); err != nil {
		t.Fatalf("refreshHot #3: %v", err)
	}
	rec2 := httptest.NewRecorder()
	if err := h.cachedNode(rec2, req, k, node, user); err == nil {
		t.Fatalf("expected pruned avatar to fail offline lookup")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
