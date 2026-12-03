package multinode

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"testing"
	"time"

	"lever/internal/lanclient"
	p "lever/internal/remoteproto"
)

func TestAccountsUpdateDirectAddr(t *testing.T) {
	a := Accounts{
		ClientState: p.ClientState{
			Direct:  true,
			LANAddr: "192.0.2.10:5000",
			Membership: p.Membership{
				Hub: p.Identity{ID: "host-a"},
			},
		},
		Peers: []p.ClientState{
			{
				Direct:  true,
				LANAddr: "192.0.2.20:5001",
				Membership: p.Membership{
					Hub: p.Identity{ID: "host-b"},
				},
			},
		},
	}

	if a.UpdateDirectAddr("host-a", "192.0.2.10:5000") {
		t.Fatal("unchanged primary address must return false")
	}
	if !a.UpdateDirectAddr("host-a", "198.51.100.10:5000") || a.LANAddr != "198.51.100.10:5000" {
		t.Fatalf("primary LANAddr not updated: %+v", a.ClientState)
	}
	if !a.UpdateDirectAddr("host-b", "198.51.100.20:5001") || a.Peers[0].LANAddr != "198.51.100.20:5001" {
		t.Fatalf("peer LANAddr not updated: %+v", a.Peers[0])
	}
	if a.UpdateDirectAddr("missing", "203.0.113.30:5002") {
		t.Fatal("unknown host must return false")
	}
}

func TestMobileDirectoryRefreshRecoversFromStaleSavedAddr(t *testing.T) {
	hostID := p.NewID()
	hostPub, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	ctrlPub, ctrlPriv, _ := ed25519.GenerateKey(rand.Reader)
	ctrlID := p.NewID()

	// Start blackhole listener as stale LANAddr from previous Wi-Fi.
	staleListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer staleListener.Close()
	go func() {
		for {
			c, err := staleListener.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()

	// Start real TLS 1.3 Host on new LAN address.
	sn, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	leaf := x509.Certificate{
		SerialNumber: sn,
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, _ := x509.CreateCertificate(rand.Reader, &leaf, &leaf, hostPub, hostPriv)
	tlsListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(p.Device{
			Identity: p.Identity{ID: hostID, PublicKey: hostPub},
			SpaceID:  hostID,
			Name:     "MacBook",
			Platform: "darwin",
			Role:     p.Workstation,
			Online:   true,
			Node: &p.NodeDescriptor{
				NodeID:                hostID,
				PublicKey:             hostPub,
				Name:                  "MacBook",
				Platform:              "darwin",
				ProtocolVersion:       p.Version,
				MinCompatibleProtocol: p.Version,
				Features:              []string{p.FeaturePeer},
				AccessLevel:           p.AccessWorkspace,
				Online:                true,
			},
		})
	})}
	go srv.Serve(tls.NewListener(tlsListener, &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: hostPriv}},
	}))
	defer srv.Close()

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
	accounts := Accounts{
		ClientState: p.ClientState{
			Direct:      true,
			LANAddr:     staleListener.Addr().String(),
			DirectGrant: grant,
			Key:         ctrlPriv,
			Membership: p.Membership{
				Hub:      hostIdent,
				SpaceID:  hostID,
				UserID:   "local",
				DeviceID: ctrlID,
				Role:     p.Controller,
			},
		},
	}
	lan := &lanclient.Client{
		DiscoverAddrs: func(_ context.Context, _ string) ([]string, error) {
			return []string{tlsListener.Addr().String()}, nil
		},
	}
	var dir MobileDirectory
	devices := dir.Refresh(t.Context(), accounts, lan, nil)
	if len(devices) != 1 || !devices[0].Online || devices[0].Name != "MacBook" {
		t.Fatalf("expected direct peer online via discovered addr, got %+v", devices)
	}
	if dir.HasOfflineDirect() {
		t.Fatal("expected HasOfflineDirect() == false when peer is online")
	}
	if dir.HasOfflineNode() {
		t.Fatal("expected HasOfflineNode() == false when peer is online")
	}
}

func TestHasOfflineNodeAndEncodePeerAttachmentUpload(t *testing.T) {
	var dir MobileDirectory
	hubNode := New(Target{
		Info: p.Device{
			Identity: p.Identity{ID: "hub-node"},
			Role:     p.Workstation,
			Online:   false,
		},
		Hub: &p.ClientState{Origin: "https://hub.example"},
	}, &lanclient.Client{})
	dir.nodes = map[string]*Node{"hub-node": hubNode}

	if dir.HasOfflineDirect() {
		t.Fatal("Hub-only node must not report HasOfflineDirect() == true")
	}
	if !dir.HasOfflineNode() {
		t.Fatal("offline Hub node must report HasOfflineNode() == true")
	}

	if !isPeerAttachmentUploadRoute(http.MethodPost, "chats/c1/attachments") ||
		!isPeerAttachmentUploadRoute(http.MethodPost, "agents/a1/attachments") ||
		isPeerAttachmentUploadRoute(http.MethodGet, "chats/c1/attachments") ||
		isPeerAttachmentUploadRoute(http.MethodPost, "chats/c1/messages") {
		t.Fatal("unexpected isPeerAttachmentUploadRoute match result")
	}

	rawImg := []byte("hello-image-bytes")
	body, _ := json.Marshal(map[string]string{
		"name": `..\..\weird/dir/photo.jpg`,
		"data": base64.StdEncoding.EncodeToString(rawImg),
	})
	mp, headers, err := encodePeerAttachmentUpload(string(body))
	if err != nil {
		t.Fatal(err)
	}
	mediaType, params, err := mime.ParseMediaType(headers.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		t.Fatalf("unexpected content-type: %q (%v)", headers.Get("Content-Type"), err)
	}
	mr := multipart.NewReader(bytes.NewReader(mp), params["boundary"])
	part, err := mr.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(part)
	if part.FormName() != "file" || part.FileName() != "photo.jpg" || !bytes.Equal(got, rawImg) {
		t.Fatalf("unexpected multipart upload: form=%q file=%q data=%q", part.FormName(), part.FileName(), got)
	}
	if _, _, err := encodePeerAttachmentUpload(`{"name":"a.png","data":"***not-base64***"}`); err == nil {
		t.Fatal("expected error for invalid base64 payload")
	}
}
