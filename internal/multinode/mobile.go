package multinode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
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
func (d *MobileDirectory) node(id string) *Node {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.nodes[id]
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

func (d *MobileDirectory) Request(ctx context.Context, space, method, path, body string) (json.RawMessage, bool, error) {
	suffix, ok := strings.CutPrefix(path, space+"/nodes/")
	if !ok {
		suffix, ok = strings.CutPrefix(path, "/api/nodes/")
	}
	if !ok {
		return nil, false, nil
	}
	id, route, ok := strings.Cut(suffix, "/")
	if !ok || route == "" {
		return nil, true, errors.New("invalid node resource")
	}
	n := d.node(id)
	if n == nil {
		return nil, true, &p.HTTPError{Status: 404, Message: "unknown device"}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	resp, err := n.Open(ctx, method, "/"+route, []byte(body), nil)
	if err != nil {
		return nil, true, err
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
		return nil, true, &p.HTTPError{Status: resp.StatusCode, Message: strings.TrimSpace(string(b)), Revoked: revoked}
	}
	var raw json.RawMessage
	err = json.NewDecoder(resp.Body).Decode(&raw)
	return raw, true, err
}
