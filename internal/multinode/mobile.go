package multinode

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"lever/internal/lanclient"
	"lever/internal/model"
	p "lever/internal/remoteproto"
)

// MobileDirectory ties the same route state machine used by desktop to the
// native foreground refresh. The two credential slots stay independent.
type MobileDirectory struct {
	OnRevoked func(p.ClientState)
	mu        sync.RWMutex
	nodes     map[string]*Node
}

func (d *MobileDirectory) Refresh(ctx context.Context, accounts Accounts, lan *lanclient.Client, hub []p.Device) []p.Device {
	targets := map[string]Target{}
	directByID := map[string]p.ClientState{}
	for _, peer := range accounts.direct() {
		pCopy := peer
		id := pCopy.Membership.Hub
		directByID[id.ID] = pCopy
		targets[id.ID] = Target{Info: p.Device{Identity: id, SpaceID: pCopy.Membership.SpaceID, Name: pCopy.HostName, Platform: pCopy.HostPlatform, Role: p.Workstation}, LAN: &pCopy}
	}
	result := make([]p.Device, 0, len(hub)+len(targets))
	seen := map[string]bool{}
	for _, dev := range hub {
		if dev.Role.Executes() && !dev.Revoked && accounts.Origin != "" {
			t := targets[dev.ID]
			if t.Info.ID == "" || bytes.Equal(t.Info.PublicKey, dev.PublicKey) {
				t.Info = dev
				hubCopy := accounts.ClientState
				t.Hub = &hubCopy
				targets[dev.ID] = t
			}
		}
		seen[dev.ID] = true
		result = append(result, dev)
	}
	d.mu.Lock()
	next := make(map[string]*Node, len(targets))
	for id, t := range targets {
		n := d.nodes[id]
		if n == nil {
			n = New(t, lan)
		} else {
			n.Update(t)
		}
		next[id] = n
		if !seen[id] {
			result = append(result, t.Info)
		}
	}
	d.nodes = next
	d.mu.Unlock()
	var (
		wg           sync.WaitGroup
		revokedMu    sync.Mutex
		revokedPeers []p.ClientState
		dropped      map[string]bool
	)
	for i, dev := range result {
		n := next[dev.ID]
		if n == nil {
			continue
		}
		wg.Add(1)
		go func(i int, devID string, n *Node) {
			defer wg.Done()
			n.Probe(ctx)
			st := n.Status()
			if st.Revoked {
				if peer, ok := directByID[devID]; ok {
					revokedMu.Lock()
					revokedPeers = append(revokedPeers, peer)
					if targets[devID].Hub == nil {
						if dropped == nil {
							dropped = map[string]bool{}
						}
						dropped[devID] = true
					}
					revokedMu.Unlock()
				}
			}
			if st.NodeID != "" {
				result[i].Online = st.Online
				result[i].Name = st.Name
				result[i].Platform = st.Platform
				if st.Supports(p.FeaturePeer) {
					result[i].Node = &st.NodeDescriptor
				}
			}
		}(i, dev.ID, n)
	}
	wg.Wait()
	if len(dropped) > 0 {
		d.mu.Lock()
		for id := range dropped {
			delete(d.nodes, id)
		}
		d.mu.Unlock()
		filtered := result[:0]
		for _, dev := range result {
			if !dropped[dev.ID] {
				filtered = append(filtered, dev)
			}
		}
		result = filtered
	}
	if d.OnRevoked != nil {
		for _, peer := range revokedPeers {
			d.OnRevoked(peer)
		}
	}
	return result
}
func (d *MobileDirectory) Clear() { d.mu.Lock(); d.nodes = nil; d.mu.Unlock() }

// HasOfflineDirect reports whether any tracked direct LAN peer currently lacks
// an active route, so foreground resume or manual refresh can force rediscovery.
func (d *MobileDirectory) HasOfflineDirect() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	for _, n := range d.nodes {
		if n.DirectGrant() == "" {
			continue
		}
		st := n.Status()
		if !st.Online || st.Route == "" {
			return true
		}
	}
	return false
}

// HasOfflineNode reports whether any tracked node (LAN or Hub) currently lacks
// an active route, so foreground resume or manual refresh can reset idle
// connections and restart SSE watchers.
func (d *MobileDirectory) HasOfflineNode() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	for _, n := range d.nodes {
		st := n.Status()
		if !st.Online || st.Route == "" {
			return true
		}
	}
	return false
}
func (d *MobileDirectory) node(id string) *Node {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.nodes[id]
}

// Route reports the currently verified active transport route ("lan", "hub", or "")
// for node id.
func (d *MobileDirectory) Route(id string) string {
	n := d.node(id)
	if n == nil {
		return ""
	}
	return n.Status().Route
}

func (d *MobileDirectory) Attachment(ctx context.Context, id, attachment string) ([]byte, string, error) {
	return d.Binary(ctx, id, "/attachments/"+attachment)
}

func (d *MobileDirectory) Binary(ctx context.Context, id, route string) ([]byte, string, error) {
	n := d.node(id)
	if n == nil {
		return nil, "", &p.HTTPError{Status: 404, Message: "unknown device"}
	}
	resp, err := n.Open(ctx, "GET", route, nil, nil)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		revoked := resp.Header.Get(p.HeaderRevoked) == "1"
		if revoked && d.OnRevoked != nil {
			if peer, ok := n.DirectState(); ok {
				d.OnRevoked(peer)
			}
		}
		return nil, "", &p.HTTPError{Status: resp.StatusCode, Message: http.StatusText(resp.StatusCode), Revoked: revoked}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, model.MaxAttachmentBytes+1))
	if len(data) > model.MaxAttachmentBytes {
		return nil, "", errors.New("文件超过大小限制")
	}
	return data, resp.Header.Get("Content-Type"), err
}

func peerRequestTimeout(method, route string) time.Duration {
	if method == http.MethodPost || method == http.MethodPut {
		clean := route
		if idx := strings.IndexByte(clean, '?'); idx >= 0 {
			clean = clean[:idx]
		}
		if strings.HasSuffix(clean, "/attachments") ||
			strings.HasSuffix(clean, "/file") ||
			strings.HasSuffix(clean, "/avatars") ||
			strings.HasSuffix(clean, "/tasks/note-assets") {
			return 60 * time.Second
		}
	}
	return 25 * time.Second
}

func isPeerAttachmentUploadRoute(method, route string) bool {
	if method != http.MethodPost {
		return false
	}
	clean := route
	if idx := strings.IndexByte(clean, '?'); idx >= 0 {
		clean = clean[:idx]
	}
	parts := strings.Split(strings.TrimPrefix(clean, "/"), "/")
	return len(parts) == 3 && (parts[0] == "chats" || parts[0] == "agents") && parts[1] != "" && parts[2] == "attachments"
}

func encodePeerAttachmentUpload(rawBody string) ([]byte, http.Header, error) {
	var in struct {
		Name string `json:"name"`
		Data string `json:"data"`
	}
	if err := json.Unmarshal([]byte(rawBody), &in); err != nil {
		return nil, nil, &p.HTTPError{Status: http.StatusBadRequest, Message: "invalid attachment payload"}
	}
	raw, err := base64.StdEncoding.DecodeString(in.Data)
	if err != nil {
		return nil, nil, &p.HTTPError{Status: http.StatusBadRequest, Message: "invalid attachment data"}
	}
	if len(raw) > model.MaxAttachmentBytes {
		return nil, nil, &p.HTTPError{Status: http.StatusRequestEntityTooLarge, Message: "文件超过大小限制"}
	}
	name := strings.ReplaceAll(strings.TrimSpace(in.Name), "\\", "/")
	name = strings.NewReplacer("\r", "", "\n", "").Replace(filepath.Base(name))
	if name == "" || name == "." || name == "/" {
		name = "attachment"
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", name)
	if err != nil {
		return nil, nil, err
	}
	if _, err := part.Write(raw); err != nil {
		return nil, nil, err
	}
	if err := mw.Close(); err != nil {
		return nil, nil, err
	}
	headers := make(http.Header, 1)
	headers.Set("Content-Type", mw.FormDataContentType())
	return buf.Bytes(), headers, nil
}

func (d *MobileDirectory) OpenStream(ctx context.Context, id, route string, headers http.Header) (*http.Response, error) {
	n := d.node(id)
	if n == nil {
		return nil, &p.HTTPError{Status: 404, Message: "unknown device"}
	}
	return n.Open(ctx, http.MethodGet, route, nil, headers)
}

func (d *MobileDirectory) Request(ctx context.Context, space, method, path, body string) (json.RawMessage, string, bool, error) {
	suffix, ok := strings.CutPrefix(path, space+"/nodes/")
	if !ok {
		suffix, ok = strings.CutPrefix(path, "/api/nodes/")
	}
	if !ok {
		return nil, "", false, nil
	}
	id, route, ok := strings.Cut(suffix, "/")
	if !ok || route == "" {
		return nil, "", true, errors.New("invalid node resource")
	}
	n := d.node(id)
	if n == nil {
		return nil, "", true, &p.HTTPError{Status: 404, Message: "unknown device"}
	}
	payload := []byte(body)
	var headers http.Header
	if isPeerAttachmentUploadRoute(method, route) {
		var err error
		payload, headers, err = encodePeerAttachmentUpload(body)
		if err != nil {
			return nil, "", true, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, peerRequestTimeout(method, route))
	defer cancel()
	resp, err := n.Open(ctx, method, "/"+route, payload, headers)
	if err != nil {
		return nil, "", true, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		revoked := resp.Header.Get(p.HeaderRevoked) == "1"
		if revoked && d.OnRevoked != nil {
			if peer, ok := n.DirectState(); ok {
				d.OnRevoked(peer)
			}
		}
		return nil, "", true, &p.HTTPError{Status: resp.StatusCode, Message: strings.TrimSpace(string(b)), Revoked: revoked}
	}
	source := resp.Header.Get("X-Lever-Source")
	var raw json.RawMessage
	err = json.NewDecoder(resp.Body).Decode(&raw)
	return raw, source, true, err
}
