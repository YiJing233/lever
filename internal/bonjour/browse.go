package bonjour

import (
	"net"
	"os"
	"runtime"
	"strings"

	"github.com/google/uuid"
)

type PeerHint struct {
	ID       string `json:"id"`
	Name     string `json:"name,omitempty"`
	Platform string `json:"platform,omitempty"`
	Address  string `json:"address,omitempty"`
}

func serviceTXT(id string) []string {
	name, _ := os.Hostname()
	for len(name) > 240 {
		i := strings.LastIndexByte(name, '.')
		if i > 0 {
			name = name[:i]
		} else {
			name = id
			break
		}
	}
	return []string{"id=" + id, "name=" + name, "platform=" + runtime.GOOS, "v=1"}
}

func parseTXTFields(fields []string) (name, platform string) {
	for _, f := range fields {
		if v, ok := strings.CutPrefix(f, "name="); ok && name == "" {
			name = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(f, "platform="); ok && platform == "" {
			platform = strings.TrimSpace(v)
		}
	}
	return name, platform
}

func parseTXTBytes(raw []byte) (name, platform string) {
	var fields []string
	for len(raw) > 0 {
		n := int(raw[0])
		raw = raw[1:]
		if n > len(raw) {
			break
		}
		if n > 0 {
			fields = append(fields, string(raw[:n]))
		}
		raw = raw[n:]
	}
	return parseTXTFields(fields)
}

// IsLocalAddr accepts RFC 1918 private networks, loopback, link-local, and
// RFC 6598 CGNAT (100.64.0.0/10) used by corporate Wi-Fi and Tailscale/WireGuard.
func IsLocalAddr(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		if v4.IsPrivate() || v4.IsLoopback() || v4.IsLinkLocalUnicast() {
			return true
		}
		return v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127
	}
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
}

// Instances are untrusted service hints. The advertised service name is the
// stable device ID. Pairing separately verifies the TLS public key.
func validInstance(s string) bool { _, err := uuid.Parse(s); return err == nil && len(s) == 36 }
