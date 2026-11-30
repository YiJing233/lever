package hub

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/base32"
	"encoding/json"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	p "lever/internal/remoteproto"
)

func loadOrCreateSelfSignedKey(dir string) (*ecdsa.PrivateKey, error) {
	path := filepath.Join(dir, "identity", "hub.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	id, err := parseIdentity(raw)
	if err != nil {
		return nil, err
	}
	if len(id.TLSKey) > 0 {
		parsed, err := x509.ParsePKCS8PrivateKey(id.TLSKey)
		if err != nil {
			return nil, errors.New("invalid Hub TLS key")
		}
		priv, ok := parsed.(*ecdsa.PrivateKey)
		if !ok {
			return nil, errors.New("invalid Hub TLS key type")
		}
		return priv, nil
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, err
	}
	id.TLSKey = der
	updated, err := json.Marshal(id)
	if err != nil {
		return nil, err
	}
	tmp := path + ".tmp"
	if err = os.WriteFile(tmp, updated, 0600); err != nil {
		return nil, err
	}
	if err = os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	return priv, nil
}

func selfSignedPinFromDisk(dir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "identity", "hub.json"))
	if err != nil {
		return "", err
	}
	id, err := parseIdentity(raw)
	if err != nil || len(id.TLSKey) == 0 {
		return "", err
	}
	parsed, err := x509.ParsePKCS8PrivateKey(id.TLSKey)
	if err != nil {
		return "", err
	}
	priv, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return "", errors.New("invalid Hub TLS key type")
	}
	return p.PublicKeySPKIPin(&priv.PublicKey)
}

func collectSelfSignedSANs() ([]string, []net.IP) {
	dns := []string{"localhost"}
	if host, err := os.Hostname(); err == nil {
		host = strings.TrimSpace(host)
		if host != "" && host != "localhost" {
			dns = append(dns, host)
		}
	}
	ips := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	seen := map[string]bool{"127.0.0.1": true, "::1": true}
	ifaces, err := net.Interfaces()
	if err != nil {
		return dns, ips
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ip, _, err := net.ParseCIDR(addr.String())
			if err != nil || ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
				continue
			}
			if v4 := ip.To4(); v4 != nil {
				ip = v4
			}
			key := ip.String()
			if !seen[key] {
				seen[key] = true
				ips = append(ips, ip)
			}
		}
	}
	return dns, ips
}

func issueSelfSignedCert(priv *ecdsa.PrivateKey) (*tls.Certificate, time.Time, error) {
	sn, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, time.Time{}, err
	}
	dnsNames, ipAddrs := collectSelfSignedSANs()
	now := time.Now()
	leaf := x509.Certificate{
		SerialNumber:          sn,
		Subject:               pkix.Name{CommonName: "Lever Hub"},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(90 * 24 * time.Hour),
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:              dnsNames,
		IPAddresses:           ipAddrs,
	}
	der, err := x509.CreateCertificate(rand.Reader, &leaf, &leaf, &priv.PublicKey, priv)
	if err != nil {
		return nil, time.Time{}, err
	}
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}, now.Add(60 * 24 * time.Hour), nil
}

// SelfSignedTLS configures a persistent ECDSA P-256 identity and auto-rotating
// self-signed X.509 certificate for zero-CA self-hosted Hub deployments.
// Paired clients pin the stable SPKI SHA-256 fingerprint across renewals.
func (h *Hub) SelfSignedTLS() (func(*tls.ClientHelloInfo) (*tls.Certificate, error), string, error) {
	priv, err := loadOrCreateSelfSignedKey(h.dir)
	if err != nil {
		return nil, "", err
	}
	pin, err := p.PublicKeySPKIPin(&priv.PublicKey)
	if err != nil {
		return nil, "", err
	}
	cert, rotateAt, err := issueSelfSignedCert(priv)
	if err != nil {
		return nil, "", err
	}
	h.SetTLSPin(pin)
	var mu sync.Mutex
	return func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		mu.Lock()
		defer mu.Unlock()
		if time.Now().After(rotateAt) {
			if fresh, nextRotate, err := issueSelfSignedCert(priv); err == nil {
				cert = fresh
				rotateAt = nextRotate
			}
		}
		return cert, nil
	}, pin, nil
}

// IssueTicket mints a one-time pairing ticket for user's personal space without
// requiring the running Hub's exclusive directory lock.
func IssueTicket(dir, user string, role p.Role) (code string, expires int64, tlsPin string, err error) {
	user = strings.TrimSpace(user)
	if role == "" {
		role = p.Workstation
	}
	if !role.Valid() {
		return "", 0, "", errors.New("invalid device role")
	}
	db, err := database(dir)
	if err != nil {
		return "", 0, "", err
	}
	defer db.Close()
	var spaceID, userID string
	err = db.QueryRow(`SELECT s.id, u.id FROM users u
		JOIN memberships m ON m.user_id=u.id
		JOIN spaces s ON s.id=m.space_id
		WHERE u.name=? AND s.kind='personal'
		ORDER BY s.id LIMIT 1`, user).Scan(&spaceID, &userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, "", errors.New("administrator personal space not found; run setup first")
	}
	if err != nil {
		return "", 0, "", err
	}
	var b [8]byte
	if _, err = rand.Read(b[:]); err != nil {
		return "", 0, "", err
	}
	code = base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b[:])
	expires = time.Now().Add(10 * time.Minute).Unix()
	if err = write(db, func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO tickets VALUES(?,?,?,?,?)", p.Digest([]byte(code)), spaceID, userID, role, expires)
		return err
	}); err != nil {
		return "", 0, "", err
	}
	tlsPin, _ = selfSignedPinFromDisk(dir)
	return code, expires, tlsPin, nil
}
