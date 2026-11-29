package bonjour

import (
	"io"
	"net"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

type PeerHint struct {
	ID       string `json:"id"`
	Name     string `json:"name,omitempty"`
	Platform string `json:"platform,omitempty"`
	Address  string `json:"address,omitempty"`
}

// Alive reports whether a Bonjour advertisement handle is still connected to
// its system service daemon. Non-Apple implementations have no daemon socket
// and report true while non-nil.
func Alive(ad io.Closer) bool {
	if ad == nil {
		return false
	}
	if checker, ok := ad.(interface{ Alive() bool }); ok {
		return checker.Alive()
	}
	return true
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

type scoredAddr struct {
	addr     string
	priority int
	order    int
}

func localAddrPriority(ip net.IP) (int, bool) {
	if ip == nil {
		return 0, false
	}
	if v4 := ip.To4(); v4 != nil {
		switch {
		case v4.IsPrivate():
			return 1, true
		case v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127:
			return 2, true
		case v4.IsLinkLocalUnicast():
			return 4, true
		case v4.IsLoopback():
			return 5, true
		default:
			return 0, false
		}
	}
	switch {
	case ip.IsPrivate():
		return 3, true
	case ip.IsLinkLocalUnicast():
		return 4, true
	case ip.IsLoopback():
		return 5, true
	default:
		return 0, false
	}
}

type ipPort struct {
	ip   net.IP
	port int
}

// rankLocalAddrs filters to local-link/private addresses, deduplicates, and
// orders routable private/CGNAT IPv4 ahead of link-local and loopback fallbacks.
func rankLocalAddrs(candidates []ipPort) []string {
	seen := make(map[string]int, len(candidates))
	scored := make([]scoredAddr, 0, len(candidates))
	for i, c := range candidates {
		if c.port <= 0 || c.port > 65535 {
			continue
		}
		prio, ok := localAddrPriority(c.ip)
		if !ok {
			continue
		}
		host := c.ip.String()
		if v4 := c.ip.To4(); v4 != nil {
			host = v4.String()
		}
		addr := net.JoinHostPort(host, strconv.Itoa(c.port))
		if idx, exists := seen[addr]; exists {
			if prio < scored[idx].priority {
				scored[idx].priority = prio
			}
			continue
		}
		seen[addr] = len(scored)
		scored = append(scored, scoredAddr{addr: addr, priority: prio, order: i})
	}
	slices.SortStableFunc(scored, func(a, b scoredAddr) int {
		if a.priority != b.priority {
			return a.priority - b.priority
		}
		return a.order - b.order
	})
	out := make([]string, len(scored))
	for i, s := range scored {
		out[i] = s.addr
	}
	return out
}

// Instances are untrusted service hints. The advertised service name is the
// stable device ID. Pairing separately verifies the TLS public key.
func validInstance(s string) bool { _, err := uuid.Parse(s); return err == nil && len(s) == 36 }
