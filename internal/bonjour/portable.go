//go:build (!darwin && !ios) || !cgo

package bonjour

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/mdns"
)

type advertisement struct{ server *mdns.Server }

func (a advertisement) Close() error { return a.server.Shutdown() }

func Advertise(id string, port int, ips []net.IP) (io.Closer, error) {
	zone, err := mdns.NewMDNSService(id, "_lever._tcp", "local.", "lever-"+id+".local.", port, ips, serviceTXT(id))
	if err != nil {
		return nil, err
	}
	server, err := mdns.NewServer(&mdns.Config{Zone: zone})
	if err != nil {
		return nil, err
	}
	return advertisement{server}, nil
}

func DiscoverAddrs(ctx context.Context, id string) ([]string, error) {
	entries := make(chan *mdns.ServiceEntry, 32)
	params := mdns.DefaultParams("_lever._tcp")
	params.Entries = entries
	params.WantUnicastResponse = true
	params.DisableIPv6 = true
	params.Timeout = 1200 * time.Millisecond
	ctx, cancel := context.WithTimeout(ctx, params.Timeout)
	defer cancel()
	done := make(chan error, 1)
	go func() { err := mdns.QueryContext(ctx, params); close(entries); done <- err }()
	var candidates []ipPort
	for e := range entries {
		if !strings.EqualFold(e.Name, id+"._lever._tcp.local.") {
			continue
		}
		if e.AddrV4 != nil {
			candidates = append(candidates, ipPort{ip: e.AddrV4, port: e.Port})
		}
		if e.AddrV6 != nil {
			candidates = append(candidates, ipPort{ip: e.AddrV6, port: e.Port})
		}
	}
	addrs := rankLocalAddrs(candidates)
	if len(addrs) > 0 {
		return addrs, nil
	}
	if err := <-done; err != nil {
		return nil, err
	}
	return nil, errors.New("Host not on this LAN")
}

func Discover(ctx context.Context, id string) (string, error) {
	addrs, err := DiscoverAddrs(ctx, id)
	if err != nil || len(addrs) == 0 {
		return "", err
	}
	return addrs[0], nil
}

func Browse(ctx context.Context) ([]string, error) {
	peers, err := BrowsePeers(ctx)
	ids := make([]string, 0, len(peers))
	for _, p := range peers {
		ids = append(ids, p.ID)
	}
	slices.Sort(ids)
	return ids, err
}

func BrowsePeers(ctx context.Context) ([]PeerHint, error) {
	entries := make(chan *mdns.ServiceEntry, 32)
	params := mdns.DefaultParams("_lever._tcp")
	params.Entries = entries
	params.WantUnicastResponse = true
	params.DisableIPv6 = true
	params.Timeout = 1000 * time.Millisecond
	ctx, cancel := context.WithTimeout(ctx, params.Timeout)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- mdns.QueryContext(ctx, params); close(entries) }()
	seen := map[string]int{}
	peers := []PeerHint{}
	for entry := range entries {
		id, ok := strings.CutSuffix(strings.ToLower(entry.Name), "._lever._tcp.local.")
		if !ok || !validInstance(id) || len(peers) >= 64 {
			continue
		}
		name, platform := parseTXTFields(entry.InfoFields)
		addr := ""
		ip := entry.AddrV4
		if ip == nil {
			ip = entry.AddrV6
		}
		if IsLocalAddr(ip) && entry.Port > 0 {
			addr = net.JoinHostPort(ip.String(), strconv.Itoa(entry.Port))
		}
		hint := PeerHint{ID: id, Name: name, Platform: platform, Address: addr}
		if idx, exists := seen[id]; exists {
			if peers[idx].Address == "" && hint.Address != "" {
				peers[idx] = hint
			}
			continue
		}
		seen[id] = len(peers)
		peers = append(peers, hint)
	}
	err := <-done
	if errors.Is(err, context.DeadlineExceeded) {
		err = nil
	}
	slices.SortFunc(peers, func(a, b PeerHint) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return peers, err
}
