package lanclient

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	p "lever/internal/remoteproto"
)

func startFakeLANHost(t *testing.T, hostID string, priv ed25519.PrivateKey, handler http.Handler) (string, func()) {
	t.Helper()
	sn, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	now := time.Now()
	leaf := x509.Certificate{
		SerialNumber: sn,
		NotBefore:    now.Add(-time.Minute),
		NotAfter:     now.Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &leaf, &leaf, priv.Public(), priv)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: handler}
	go srv.Serve(tls.NewListener(l, &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
	}))
	return l.Addr().String(), func() { _ = srv.Close() }
}

// startBlackholeListener accepts TCP connections and stalls TLS indefinitely
// (simulating a blackholed IP from a previous Wi-Fi subnet).
func startBlackholeListener(t *testing.T) (string, func()) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var (
		mu    sync.Mutex
		conns []net.Conn
		done  = make(chan struct{})
	)
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, conn)
			mu.Unlock()
		}
	}()
	return l.Addr().String(), func() {
		close(done)
		_ = l.Close()
		mu.Lock()
		for _, c := range conns {
			_ = c.Close()
		}
		mu.Unlock()
	}
}

func makeDirectState(t *testing.T, hostID string, hostPriv ed25519.PrivateKey, savedAddr string) p.ClientState {
	t.Helper()
	hostPub := hostPriv.Public().(ed25519.PublicKey)
	ctrlPub, ctrlPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ctrlID := p.NewID()
	hostIdent := p.Identity{ID: hostID, PublicKey: hostPub}
	grant := p.IssueGrant(p.Grant{
		HubID:      hostID,
		SpaceID:    hostID,
		UserID:     "local",
		Controller: p.Identity{ID: ctrlID, PublicKey: ctrlPub},
		Host:       hostIdent,
		Policy:     1,
		Expires:    time.Now().Unix() - 1,
	}, hostPriv)
	return p.ClientState{
		Direct:      true,
		LANAddr:     savedAddr,
		DirectGrant: grant,
		Key:         ctrlPriv,
		Membership: p.Membership{
			Hub:      hostIdent,
			SpaceID:  hostID,
			UserID:   "local",
			DeviceID: ctrlID,
			Role:     p.Controller,
		},
	}
}

func TestDirectBlackholedSavedAddrDoesNotStarveDiscovery(t *testing.T) {
	hostID := p.NewID()
	hostPub, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	staleAddr, closeStale := startBlackholeListener(t)
	defer closeStale()

	liveAddr, closeLive := startFakeLANHost(t, hostID, hostPriv, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/host" {
			_ = json.NewEncoder(w).Encode(p.Device{
				Identity: p.Identity{ID: hostID, PublicKey: hostPub},
				Online:   true,
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer closeLive()

	st := makeDirectState(t, hostID, hostPriv, staleAddr)
	var resolvedAddr string
	var resolvedCount atomic.Int32
	client := &Client{
		DiscoverAddrs: func(ctx context.Context, host string) ([]string, error) {
			if host != hostID {
				return nil, errors.New("unexpected host")
			}
			// Simulate realistic 40ms Bonjour resolve + multi-IP list where the first IP is also blackholed.
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(40 * time.Millisecond):
			}
			return []string{staleAddr, liveAddr}, nil
		},
		OnAddressResolved: func(_ p.ClientState, host, addr string) {
			if host == hostID {
				resolvedAddr = addr
				resolvedCount.Add(1)
			}
		},
	}

	// Even with a tight 1000ms probe budget (shorter than lanDialTimeout),
	// concurrent discovery must beat the blackholed saved LANAddr.
	ctx, cancel := context.WithTimeout(t.Context(), 1000*time.Millisecond)
	defer cancel()
	start := time.Now()
	dev, err := client.HostInfo(ctx, st, hostID)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("HostInfo failed despite live Bonjour address: %v (took %v)", err, elapsed)
	}
	if !dev.Online || dev.ID != hostID {
		t.Fatalf("unexpected device: %+v", dev)
	}
	if elapsed > 600*time.Millisecond {
		t.Fatalf("HostInfo took too long (%v); stale address blocked discovery", elapsed)
	}
	if resolvedAddr != liveAddr || resolvedCount.Load() != 1 {
		t.Fatalf("OnAddressResolved = (%q, %d), want (%q, 1)", resolvedAddr, resolvedCount.Load(), liveAddr)
	}

	// Simulate another network switch: NetworkChanged clears cached route and reconnects to a new address.
	newAddr, closeNew := startFakeLANHost(t, hostID, hostPriv, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(p.Device{
			Identity: p.Identity{ID: hostID, PublicKey: hostPub},
			Online:   true,
			Name:     "switched",
		})
	}))
	defer closeNew()
	closeLive()

	client.DiscoverAddrs = func(_ context.Context, _ string) ([]string, error) {
		return []string{newAddr}, nil
	}
	client.NetworkChanged()

	ctx2, cancel2 := context.WithTimeout(t.Context(), 1000*time.Millisecond)
	defer cancel2()
	dev, err = client.HostInfo(ctx2, st, hostID)
	if err != nil || dev.Name != "switched" {
		t.Fatalf("HostInfo after NetworkChanged failed: dev=%+v err=%v", dev, err)
	}
	if resolvedAddr != newAddr {
		t.Fatalf("expected resolvedAddr updated to %q, got %q", newAddr, resolvedAddr)
	}
}

func TestDirectFallsBackToSavedAddrWhenDiscoveryFails(t *testing.T) {
	hostID := p.NewID()
	hostPub, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	liveAddr, closeLive := startFakeLANHost(t, hostID, hostPriv, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(p.Device{
			Identity: p.Identity{ID: hostID, PublicKey: hostPub},
			Online:   true,
		})
	}))
	defer closeLive()

	st := makeDirectState(t, hostID, hostPriv, liveAddr)
	var discoveryCancelled atomic.Bool
	client := &Client{
		DiscoverAddrs: func(ctx context.Context, _ string) ([]string, error) {
			// Simulate mDNS blocked on corporate Wi-Fi (hangs until canceled).
			<-ctx.Done()
			discoveryCancelled.Store(true)
			return nil, ctx.Err()
		},
	}

	ctx, cancel := context.WithTimeout(t.Context(), 1000*time.Millisecond)
	defer cancel()
	start := time.Now()
	dev, err := client.HostInfo(ctx, st, hostID)
	elapsed := time.Since(start)
	if err != nil || !dev.Online {
		t.Fatalf("HostInfo failed when mDNS blocked: dev=%+v err=%v", dev, err)
	}
	if elapsed > 400*time.Millisecond {
		t.Fatalf("saved LANAddr should win immediately when reachable, took %v", elapsed)
	}
	deadline := time.Now().Add(200 * time.Millisecond)
	for !discoveryCancelled.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !discoveryCancelled.Load() {
		t.Fatal("expected losing Bonjour discovery to be canceled once saved LANAddr won")
	}
}

func TestOpenPeerEvictsDeadCachedRouteAndRetriesGETOnly(t *testing.T) {
	hostID := p.NewID()
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	oldAddr, closeOld := startFakeLANHost(t, hostID, hostPriv, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "old")
	}))
	newAddr, closeNew := startFakeLANHost(t, hostID, hostPriv, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "new")
	}))
	defer closeNew()

	st := makeDirectState(t, hostID, hostPriv, oldAddr)
	var current atomic.Value
	current.Store(oldAddr)
	client := &Client{
		DiscoverAddrs: func(_ context.Context, _ string) ([]string, error) {
			return []string{current.Load().(string)}, nil
		},
	}

	// Prime cache with oldAddr.
	resp, err := client.OpenPeer(t.Context(), st, hostID, http.MethodGet, "/peer/v1/overview", nil, nil)
	if err != nil {
		t.Fatalf("initial OpenPeer failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "old" {
		t.Fatalf("body = %q, want old", body)
	}

	// Kill old listener and advertise newAddr.
	closeOld()
	current.Store(newAddr)

	// GET should evict dead cached route, rediscover newAddr, and succeed.
	resp, err = client.OpenPeer(t.Context(), st, hostID, http.MethodGet, "/peer/v1/overview", nil, nil)
	if err != nil {
		t.Fatalf("OpenPeer GET failed to recover after host moved: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "new" {
		t.Fatalf("body = %q, want new", body)
	}

	// Kill newAddr and verify POST does NOT silently retry even though it evicts the stale route.
	closeNew()
	var postDiscoveries atomic.Int32
	client.DiscoverAddrs = func(_ context.Context, _ string) ([]string, error) {
		postDiscoveries.Add(1)
		return nil, errors.New("offline")
	}
	if _, err := client.OpenPeer(t.Context(), st, hostID, http.MethodPost, "/peer/v1/messages", []byte("{}"), nil); err == nil {
		t.Fatal("expected POST OpenPeer to fail when host died")
	}
	if postDiscoveries.Load() != 0 {
		t.Fatalf("POST OpenPeer must not rediscover and replay after transport failure; got %d discoveries", postDiscoveries.Load())
	}
}
