//go:build darwin || ios

package remoteproto

import (
	"net"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func bindInterfaceControl(ifaceIndex int) func(network, address string, c syscall.RawConn) error {
	if ifaceIndex <= 0 {
		return nil
	}
	return func(network, _ string, c syscall.RawConn) error {
		var setErr error
		err := c.Control(func(fd uintptr) {
			switch network {
			case "tcp4", "udp4":
				setErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, ifaceIndex)
			case "tcp6", "udp6":
				setErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_BOUND_IF, ifaceIndex)
			}
		})
		if err != nil {
			return err
		}
		return setErr
	}
}

// LANInterfaceIndices returns active physical LAN interface indices (Wi-Fi en0,
// wired/USB Ethernet en*) eligible to reach a local/CGNAT target directly when
// a VPN/proxy TUN claims the subnet on the default routing table.
func LANInterfaceIndices(targetAddr string) []int {
	ip := parseLANTargetIP(targetAddr)
	if ip == nil {
		return nil
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	wantV4 := ip.To4() != nil
	isLinkLocal := ip.IsLinkLocalUnicast()
	var exact, fallback []int
	for _, iface := range ifaces {
		if iface.Index <= 0 ||
			iface.Flags&net.FlagUp == 0 ||
			iface.Flags&net.FlagLoopback != 0 ||
			iface.Flags&net.FlagPointToPoint != 0 {
			continue
		}
		lower := strings.ToLower(iface.Name)
		if !strings.HasPrefix(lower, "en") {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		matchedSubnet := false
		hasRoutableLAN := false
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			if (ipNet.IP.To4() != nil) != wantV4 {
				continue
			}
			if ipNet.Contains(ip) {
				matchedSubnet = true
				break
			}
			if !isLinkLocal && isLocalLANIP(ipNet.IP) && !ipNet.IP.IsLinkLocalUnicast() {
				hasRoutableLAN = true
			}
		}
		if matchedSubnet {
			exact = append(exact, iface.Index)
		} else if hasRoutableLAN {
			fallback = append(fallback, iface.Index)
		}
	}
	out := append(exact, fallback...)
	if len(out) > 4 {
		out = out[:4]
	}
	return out
}
