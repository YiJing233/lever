package remoteproto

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
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseLANTargetIPClassification(t *testing.T) {
	allowed := []string{
		net.JoinHostPort(net.IPv4(192, 168, 1, 34).String(), "4779"),
		net.JoinHostPort(net.IPv4(10, 0, 0, 5).String(), "4779"),
		net.JoinHostPort(net.IPv4(172, 16, 4, 2).String(), "4779"),
		"100.64.0.1:4779",
		"100.64.0.10:4779",
		"100.127.255.254:4779",
		net.JoinHostPort(net.IPv4(169, 254, 1, 10).String(), "4779"),
		"[fd00::1]:4779",
		"[fe80::1]:4779",
	}
	for _, addr := range allowed {
		if parseLANTargetIP(addr) == nil {
			t.Fatalf("parseLANTargetIP(%q) = nil, want local IP", addr)
		}
	}

	rejected := []string{
		"127.0.0.1:4779",
		"[::1]:4779",
		"0.0.0.0:4779",
		"8.8.8.8:4779",
		"100.63.255.255:4779",
		"100.128.0.0:4779",
		"macbook.tailnet.ts.net:4779",
		"[fe80::1%en0]:4779",
		"not-an-addr",
	}
	for _, addr := range rejected {
		if ip := parseLANTargetIP(addr); ip != nil {
			t.Fatalf("parseLANTargetIP(%q) = %v, want nil", addr, ip)
		}
	}
}

func TestVerifyLANTLSWithDefaultWinsWithoutSpawningFallback(t *testing.T) {
	var fallbackDialed atomic.Bool
	gotIface, err := verifyLANTLSWith(t.Context(), "100.64.0.10:4779", []int{14, 15}, 150*time.Millisecond, func(_ context.Context, _ string, ifaceIndex int) error {
		if ifaceIndex != 0 {
			fallbackDialed.Store(true)
			return errors.New("unexpected fallback")
		}
		return nil
	})
	if err != nil || gotIface != 0 {
		t.Fatalf("got (%d, %v), want (0, nil)", gotIface, err)
	}
	if fallbackDialed.Load() {
		t.Fatal("fallback interface should not be dialed when default route succeeds immediately")
	}
}

func TestVerifyLANTLSWithImmediateEOFFallsBackToPhysicalInterface(t *testing.T) {
	start := time.Now()
	gotIface, err := verifyLANTLSWith(t.Context(), "100.64.0.10:4779", []int{14}, 500*time.Millisecond, func(_ context.Context, _ string, ifaceIndex int) error {
		if ifaceIndex == 0 {
			return io.EOF
		}
		if ifaceIndex == 14 {
			return nil
		}
		return errors.New("unexpected interface")
	})
	elapsed := time.Since(start)
	if err != nil || gotIface != 14 {
		t.Fatalf("got (%d, %v), want (14, nil)", gotIface, err)
	}
	if elapsed > 200*time.Millisecond {
		t.Fatalf("expected immediate fallback after EOF without waiting for headStart, took %v", elapsed)
	}
}

func TestVerifyLANTLSWithStalledDefaultFallsBackAfterHeadStart(t *testing.T) {
	var defaultCancelled atomic.Bool
	gotIface, err := verifyLANTLSWith(t.Context(), "100.64.0.10:4779", []int{14}, 30*time.Millisecond, func(ctx context.Context, _ string, ifaceIndex int) error {
		if ifaceIndex == 0 {
			<-ctx.Done()
			defaultCancelled.Store(true)
			return ctx.Err()
		}
		return nil
	})
	if err != nil || gotIface != 14 {
		t.Fatalf("got (%d, %v), want (14, nil)", gotIface, err)
	}
	deadline := time.Now().Add(200 * time.Millisecond)
	for !defaultCancelled.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !defaultCancelled.Load() {
		t.Fatal("expected stalled default route to be canceled once physical interface won")
	}
}

func TestVerifyLANTLSWithRemoteVPNStillWinsWhenPhysicalFails(t *testing.T) {
	gotIface, err := verifyLANTLSWith(t.Context(), "100.99.1.5:4779", []int{14}, 20*time.Millisecond, func(ctx context.Context, _ string, ifaceIndex int) error {
		if ifaceIndex == 14 {
			return errors.New("no route to host")
		}
		select {
		case <-time.After(60 * time.Millisecond):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	if err != nil || gotIface != 0 {
		t.Fatalf("got (%d, %v), want (0, nil)", gotIface, err)
	}
}

func TestVerifyLANTLSWithPreservesIdentityMismatch(t *testing.T) {
	_, err := verifyLANTLSWith(t.Context(), "100.64.0.10:4779", []int{14}, 20*time.Millisecond, func(_ context.Context, _ string, ifaceIndex int) error {
		if ifaceIndex == 0 {
			return io.EOF
		}
		return ErrHostIdentityMismatch
	})
	if !errors.Is(err, ErrHostIdentityMismatch) {
		t.Fatalf("got %v, want ErrHostIdentityMismatch", err)
	}
}

func startEOFListener(t *testing.T) (string, func()) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
				var buf [4096]byte
				_, _ = conn.Read(buf[:])
			}(c)
		}
	}()
	return l.Addr().String(), func() { _ = l.Close() }
}

func startMockDirectPairHost(t *testing.T, hostID string, hostPriv ed25519.PrivateKey, code string) (string, *atomic.Int32, func()) {
	t.Helper()
	hostPub := hostPriv.Public().(ed25519.PublicKey)
	sn, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	now := time.Now()
	leaf := x509.Certificate{
		SerialNumber: sn,
		NotBefore:    now.Add(-time.Minute),
		NotAfter:     now.Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &leaf, &leaf, hostPub, hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: hostPriv}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/pair" {
			http.NotFound(w, r)
			return
		}
		var in PairInput
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || !in.Valid() || in.Code != code {
			http.Error(w, "bad pair", http.StatusForbidden)
			return
		}
		hostIdent := Identity{ID: hostID, PublicKey: hostPub}
		grant := IssueGrant(Grant{
			HubID:      hostID,
			SpaceID:    hostID,
			UserID:     "local",
			Controller: in.Identity,
			Host:       hostIdent,
			Policy:     1,
			Expires:    time.Now().Unix() - 1,
		}, hostPriv)
		_ = json.NewEncoder(w).Encode(DirectPairReceipt{
			Membership: Membership{
				Hub:      hostIdent,
				SpaceID:  hostID,
				UserID:   "local",
				DeviceID: in.ID,
				Role:     Controller,
			},
			Grant:   grant,
			LANAddr: "100.64.0.10:4779",
			Host: Device{
				Identity: hostIdent,
				SpaceID:  hostID,
				Name:     "TestMac",
				Role:     Workstation,
				Platform: "darwin",
				Online:   true,
			},
		})
	})}
	go srv.Serve(tls.NewListener(l, &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
	}))
	return l.Addr().String(), &hits, func() { _ = srv.Close() }
}

func TestPairDirectFallsBackToDiscoveredAddrOnEOFAndPinsHostKey(t *testing.T) {
	hostID := NewID()
	hostPub, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	code := FormatLANTicketCode(hostPub, "654321")

	eofAddr, closeEOF := startEOFListener(t)
	defer closeEOF()
	liveAddr, liveHits, closeLive := startMockDirectPairHost(t, hostID, hostPriv, code)
	defer closeLive()

	ctrlPub, ctrlPriv, _ := ed25519.GenerateKey(rand.Reader)
	ctrlInput := PairInput{
		Identity: Identity{ID: NewID(), PublicKey: ctrlPub},
		Name:     "iPhone",
		Platform: "ios",
		Role:     Controller,
	}

	// Primary QR address returns immediate EOF (like a proxy TUN rejecting CGNAT);
	// DiscoverAddrs supplies a reachable address (like USB Bonjour) and pairing succeeds.
	params := DirectPairParams{
		LANAddr: eofAddr,
		HostID:  hostID,
		HostPub: hostPub,
		Code:    code,
		DiscoverAddrs: func(_ context.Context, id string) ([]string, error) {
			if id != hostID {
				return nil, errors.New("unexpected host id")
			}
			return []string{liveAddr}, nil
		},
	}
	st, _, err := PairDirect(t.Context(), params, ctrlInput, ctrlPriv)
	if err != nil {
		t.Fatalf("PairDirect with Bonjour fallback failed: %v", err)
	}
	if st.LANAddr != liveAddr {
		t.Fatalf("st.LANAddr = %q, want %q", st.LANAddr, liveAddr)
	}
	if liveHits.Load() != 1 {
		t.Fatalf("expected exactly 1 /pair HTTP request on verified host, got %d", liveHits.Load())
	}
	if len(st.LANAddrs) < 2 || st.LANAddrs[0] != liveAddr || st.LANAddrs[1] != "100.64.0.10:4779" {
		t.Fatalf("expected working addr first + receipt addr preserved, got %v", st.LANAddrs)
	}

	// Without a reachable fallback, EOF surfaces actionable VPN guidance.
	params.DiscoverAddrs = nil
	_, _, err = PairDirect(t.Context(), params, ctrlInput, ctrlPriv)
	if !errors.Is(err, io.EOF) || !strings.Contains(err.Error(), "100.64.0.0/10") {
		t.Fatalf("expected EOF error with VPN/CGNAT hint, got %v", err)
	}

	// Mismatched peer key is rejected at TLS handshake before any /pair HTTP request is sent.
	_, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	wrongAddr, wrongHits, closeWrong := startMockDirectPairHost(t, hostID, otherPriv, code)
	defer closeWrong()
	params.LANAddr = wrongAddr
	_, _, err = PairDirect(t.Context(), params, ctrlInput, ctrlPriv)
	if !errors.Is(err, ErrHostIdentityMismatch) {
		t.Fatalf("expected ErrHostIdentityMismatch, got %v", err)
	}
	if wrongHits.Load() != 0 {
		t.Fatalf("one-time pairing secret must never be sent to mismatched TLS peer; got %d HTTP hits", wrongHits.Load())
	}
}
