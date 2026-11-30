package remoteproto

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base32"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/argon2"
)

type LANIdentity struct {
	Identity
	Name     string `json:"name"`
	Platform string `json:"platform"`
}

func Fingerprint(key []byte) string {
	sum := Digest(key)[:32]
	groups := make([]string, 0, 8)
	for i := 0; i < len(sum); i += 4 {
		groups = append(groups, sum[i:i+4])
	}
	return strings.Join(groups, " ")
}

// LANKeyTag derives a 5-character memory-hard public-key binding prefix used in
// short pairing codes (ABCDE-123456) so address/mDNS pairing rejects an active
// LAN MITM locally before transmitting the one-time secret or reciprocal grant.
func LANKeyTag(pub []byte) string {
	sum := argon2.IDKey(pub, []byte("lever-lan-keytag-v1"), 2, 16*1024, 1, 4)
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum)[:5]
}

func FormatLANTicketCode(pub []byte, sixDigitSecret string) string {
	return LANKeyTag(pub) + "-" + sixDigitSecret
}

func ParseLANTicketCode(raw string) (tag, canonical string, ok bool) {
	cleaned := strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(raw), "-", ""), " ", ""))
	if len(cleaned) != 11 {
		return "", "", false
	}
	tagPart, pinPart := cleaned[:5], cleaned[5:]
	for i := 0; i < len(tagPart); i++ {
		c := tagPart[i]
		if !((c >= 'A' && c <= 'Z') || (c >= '2' && c <= '7')) {
			return "", "", false
		}
	}
	for i := 0; i < len(pinPart); i++ {
		if pinPart[i] < '0' || pinPart[i] > '9' {
			return "", "", false
		}
	}
	return tagPart, tagPart + "-" + pinPart, true
}

func VerifyLANKeyTag(pub []byte, tag string) bool {
	if parsed, _, ok := ParseLANTicketCode(tag); ok {
		tag = parsed
	}
	if len(pub) != ed25519.PublicKeySize || len(tag) != 5 {
		return false
	}
	expected := LANKeyTag(pub)
	return subtle.ConstantTimeCompare([]byte(expected), []byte(strings.ToUpper(tag))) == 1
}

func ValidPeerAddress(address string) bool {
	host, port, err := net.SplitHostPort(strings.TrimSpace(address))
	n, e := strconv.Atoi(port)
	if err != nil || e != nil || n < 1 || n > 65535 || host == "" || strings.ContainsAny(host, "/@?# ") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		return false
	}
	return true
}

var ErrHostIdentityMismatch = errors.New("Host identity mismatch")

func PeerCertificate(cs tls.ConnectionState, expected []byte) (ed25519.PublicKey, error) {
	if len(cs.PeerCertificates) == 1 {
		leaf := cs.PeerCertificates[0]
		key, ok := leaf.PublicKey.(ed25519.PublicKey)
		now := time.Now()
		if ok && (expected == nil || bytes.Equal(key, expected)) && !now.Before(leaf.NotBefore) && now.Before(leaf.NotAfter) && leaf.CheckSignature(x509.PureEd25519, leaf.RawTBSCertificate, leaf.Signature) == nil {
			return key, nil
		}
	}
	return nil, ErrHostIdentityMismatch
}

// ProbeLANIdentity queries /identity over TLS 1.3 and verifies the leaf Ed25519
// certificate matches the returned public key. Supports IPv4, IPv6, and MagicDNS/LAN hostnames.
func ProbeLANIdentity(ctx context.Context, address string) (LANIdentity, error) {
	var out LANIdentity
	address = strings.TrimSpace(address)
	if !ValidPeerAddress(address) {
		return out, errors.New("请输入有效的 Host:Port 地址")
	}
	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ifaceIndex, err := VerifyLANTLS(probeCtx, address, nil, 3*time.Second)
	if err != nil {
		return out, err
	}
	client := http.Client{Timeout: 3 * time.Second, CheckRedirect: Client.CheckRedirect, Transport: &http.Transport{
		DialContext:       LANDialer(3*time.Second, ifaceIndex).DialContext,
		DisableKeepAlives: true,
		TLSClientConfig:   LANTLSConfig(nil),
	}}
	req, err := http.NewRequestWithContext(probeCtx, "GET", "https://"+address+"/identity", nil)
	if err != nil {
		return out, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.TLS == nil {
		return out, errors.New("此设备暂不支持地址配对，请使用二维码或更新 Lever")
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&out); err != nil {
		return out, err
	}
	if _, err = uuid.Parse(out.ID); err != nil || len(out.PublicKey) != ed25519.PublicKeySize {
		return out, errors.New("invalid peer identity")
	}
	_, err = PeerCertificate(*resp.TLS, out.PublicKey)
	return out, err
}
