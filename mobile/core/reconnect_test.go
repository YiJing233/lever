package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"math/big"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"lever/internal/multinode"
	p "lever/internal/remoteproto"
)

func startTestDirectHost(t *testing.T, hostID, name string, priv ed25519.PrivateKey) (string, func()) {
	t.Helper()
	pub := priv.Public().(ed25519.PublicKey)
	sn, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	now := time.Now()
	leaf := x509.Certificate{
		SerialNumber: sn,
		NotBefore:    now.Add(-time.Minute),
		NotAfter:     now.Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &leaf, &leaf, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/host" {
			_ = json.NewEncoder(w).Encode(p.Device{
				Identity: p.Identity{ID: hostID, PublicKey: pub},
				Name:     name,
				Platform: "darwin",
				Role:     p.Workstation,
				Online:   true,
			})
			return
		}
		http.NotFound(w, r)
	})}
	go srv.Serve(tls.NewListener(l, &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
	}))
	return l.Addr().String(), func() { _ = srv.Close() }
}

func TestNativeDirectPeerReconnectEndpoints(t *testing.T) {
	c := newCore()
	hostID := p.NewID()
	hostPub, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	ctrlPub, ctrlPriv, _ := ed25519.GenerateKey(rand.Reader)
	ctrlID := p.NewID()

	oldAddr := "192.0.2.10:4779"
	grant := p.IssueGrant(p.Grant{
		HubID:      hostID,
		SpaceID:    hostID,
		UserID:     "local",
		Controller: p.Identity{ID: ctrlID, PublicKey: ctrlPub},
		Host:       p.Identity{ID: hostID, PublicKey: hostPub},
		Policy:     1,
		Expires:    time.Now().Unix() - 1,
	}, hostPriv)

	acc := multinode.Accounts{
		ClientState: p.ClientState{
			Direct:       true,
			LANAddr:      oldAddr,
			LANAddrs:     []string{oldAddr},
			DirectGrant:  grant,
			HostName:     "Old Mac",
			HostPlatform: "darwin",
			Key:          ctrlPriv,
			Membership: p.Membership{
				Hub:      p.Identity{ID: hostID, PublicKey: hostPub},
				SpaceID:  hostID,
				UserID:   "local",
				DeviceID: ctrlID,
				Role:     p.Controller,
			},
		},
	}
	rawAcc, _ := json.Marshal(acc)
	if err := c.secretSet(accountKey, rawAcc); err != nil {
		t.Fatal(err)
	}

	// GET /native/direct-peers lists remembered addresses.
	listRaw, _, err := c.request(0, "GET", "/native/direct-peers", "")
	if err != nil {
		t.Fatalf("GET /native/direct-peers failed: %v", err)
	}
	var peers []directPeerSummary
	if err := json.Unmarshal(listRaw, &peers); err != nil || len(peers) != 1 || peers[0].LANAddr != oldAddr {
		t.Fatalf("unexpected direct peers list: %s (err=%v)", listRaw, err)
	}

	liveAddr, closeLive := startTestDirectHost(t, hostID, "MacBook Pro", hostPriv)
	defer closeLive()

	// Wrong-device address link must fail with mismatch message.
	wrongLink := p.DirectAddrLink(liveAddr, p.NewID(), "Other Mac")
	if _, _, err := c.request(0, "POST", "/native/direct-peers/"+hostID+"/reconnect", `{"address":`+mustJSON(wrongLink)+`}`); err == nil || !strings.Contains(err.Error(), "不一致") {
		t.Fatalf("expected mismatch error for foreign device QR, got %v", err)
	}

	// Reconnecting by direct IP:Port updates LANAddr while preserving oldAddr in LRU history.
	recRaw, _, err := c.request(0, "POST", "/native/direct-peers/"+hostID+"/reconnect", `{"address":`+mustJSON(liveAddr)+`}`)
	if err != nil {
		t.Fatalf("POST reconnect failed: %v", err)
	}
	var rec struct {
		NodeID   string   `json:"nodeId"`
		LANAddr  string   `json:"lanAddr"`
		LANAddrs []string `json:"lanAddrs"`
		Device   p.Device `json:"device"`
	}
	if err := json.Unmarshal(recRaw, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.NodeID != hostID || rec.LANAddr != liveAddr || rec.Device.Name != "MacBook Pro" {
		t.Fatalf("unexpected reconnect response: %+v", rec)
	}
	if len(rec.LANAddrs) != 2 || rec.LANAddrs[0] != liveAddr || rec.LANAddrs[1] != oldAddr {
		t.Fatalf("expected LRU history [%q, %q], got %v", liveAddr, oldAddr, rec.LANAddrs)
	}

	// Reconnecting via leverdevice://addr link also works cleanly.
	addrLink := p.DirectAddrLink(liveAddr, hostID, "MacBook Pro")
	if _, _, err := c.request(0, "POST", "/native/direct-peers/reconnect-link", `{"link":`+mustJSON(addrLink)+`}`); err != nil {
		t.Fatalf("POST reconnect-link failed: %v", err)
	}
}

func mustJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestReconcileRealtimeRoutesDualPairedFailover(t *testing.T) {
	c := newCore()
	hostID := "node-dual"
	_, hubPriv, _ := ed25519.GenerateKey(rand.Reader)
	_, lanPriv, _ := ed25519.GenerateKey(rand.Reader)

	mr := newMobileRealtime(c, p.ClientState{
		Origin:     "https://hub.invalid",
		Key:        hubPriv,
		Membership: p.Membership{SpaceID: "space-1", DeviceID: "phone-1", Token: strings.Repeat("a", 43)},
	})
	dr := newDirectPeerRealtime(c, p.ClientState{
		Direct:     true,
		Key:        lanPriv,
		Membership: p.Membership{Hub: p.Identity{ID: hostID}, SpaceID: hostID, DeviceID: "phone-1"},
	})
	c.mu.Lock()
	c.hubRealtime = mr
	c.directRTs = map[string]*directPeerRealtime{hostID: dr}
	c.lastHubDevices = []p.Device{{Identity: p.Identity{ID: hostID}, Role: p.Workstation}}
	c.mu.Unlock()

	// 1. Off-LAN (directPeerRealtime disconnected): both overview and active chat route via Hub.
	c.watchChat(hostID, "chat-1", "", false)
	if mr.chatKey != hostID+"\x00chat-1" {
		t.Fatalf("expected active chat on Hub when LAN disconnected, got %q", mr.chatKey)
	}
	if dr.chatID != "" || dr.overviewActive {
		t.Fatalf("expected direct peer inactive off-LAN, got chatID=%q overviewActive=%v", dr.chatID, dr.overviewActive)
	}
	if len(mr.nodeSubs[hostID]) == 0 {
		t.Fatal("expected Hub overview subscription active off-LAN")
	}

	// 2. Back on Wi-Fi (directPeerRealtime connected): active chat and overview move exclusively to LAN.
	dr.connected.Store(true)
	c.reconcileRealtimeRoutes()
	if dr.chatID != "chat-1" || !dr.overviewActive {
		t.Fatalf("expected direct peer active on LAN, got chatID=%q overviewActive=%v", dr.chatID, dr.overviewActive)
	}
	if mr.chatKey != "" || len(mr.nodeSubs[hostID]) != 0 {
		t.Fatalf("expected Hub subscription dropped on LAN to avoid duplicates, got chatKey=%q nodeSubs=%d", mr.chatKey, len(mr.nodeSubs[hostID]))
	}

	// 3. Drop Wi-Fi back to cellular: active chat immediately fails back to Hub.
	dr.connected.Store(false)
	c.reconcileRealtimeRoutes()
	if mr.chatKey != hostID+"\x00chat-1" || len(mr.nodeSubs[hostID]) == 0 {
		t.Fatalf("expected immediate failover back to Hub, got chatKey=%q nodeSubs=%d", mr.chatKey, len(mr.nodeSubs[hostID]))
	}
	if dr.chatID != "" || dr.overviewActive {
		t.Fatalf("expected direct peer deactivated after failover, got chatID=%q overviewActive=%v", dr.chatID, dr.overviewActive)
	}
}
