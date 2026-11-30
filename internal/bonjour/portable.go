//go:build (!darwin && !ios) || !cgo

package bonjour

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/hashicorp/mdns"
)

type advertisement struct {
	server *mdns.Server
	closed atomic.Bool
}

func (a *advertisement) Close() error {
	a.closed.Store(true)
	return a.server.Shutdown()
}

func (a *advertisement) Alive() bool {
	return a != nil && !a.closed.Load()
}

func Advertise(id string, port int, ips []net.IP) (io.Closer, error) {
	zone, err := mdns.NewMDNSService(id, "_lever._tcp", "local.", "lever-"+id+".local.", port, ips, serviceTXT(id))
	if err != nil {
		return nil, err
	}
	server, err := mdns.NewServer(&mdns.Config{Zone: zone})
	if err != nil {
		return nil, err
	}
	return &advertisement{server: server}, nil
}

var discardMDNSLogger = log.New(io.Discard, "", 0)

func queryTimeout(ctx context.Context, maxWait time.Duration) time.Duration {
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return 0
		}
		if remaining < maxWait {
			return remaining
		}
	}
	return maxWait
}

func runMDNSQuery(ctx context.Context, maxWait time.Duration) (<-chan *mdns.ServiceEntry, <-chan error, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	timeout := queryTimeout(ctx, maxWait)
	if timeout <= 0 {
		return nil, nil, context.DeadlineExceeded
	}
	entries := make(chan *mdns.ServiceEntry, 32)
	params := mdns.DefaultParams("_lever._tcp")
	params.Entries = entries
	params.WantUnicastResponse = true
	params.DisableIPv6 = true
	params.Timeout = timeout
	params.Logger = discardMDNSLogger
	done := make(chan error, 1)
	// Use mdns.Query (context.Background) rather than mdns.QueryContext to avoid
	// hashicorp/mdns@v1.0.6's data race between concurrent Close() calls logging *c.
	go func() {
		err := mdns.Query(params)
		close(entries)
		done <- err
	}()
	return entries, done, nil
}

func drainEntries(entries <-chan *mdns.ServiceEntry) {
	go func() {
		for range entries {
		}
	}()
}

func DiscoverAddrs(ctx context.Context, id string) ([]string, error) {
	entries, done, err := runMDNSQuery(ctx, 1200*time.Millisecond)
	if err != nil {
		return nil, err
	}
	var candidates []ipPort
	for {
		select {
		case <-ctx.Done():
			drainEntries(entries)
			if addrs := rankLocalAddrs(candidates); len(addrs) > 0 {
				return addrs, nil
			}
			return nil, ctx.Err()
		case e, ok := <-entries:
			if !ok {
				addrs := rankLocalAddrs(candidates)
				if len(addrs) > 0 {
					return addrs, nil
				}
				if err := <-done; err != nil {
					return nil, err
				}
				return nil, errors.New("Host not on this LAN")
			}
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
	}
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
	entries, done, err := runMDNSQuery(ctx, 1000*time.Millisecond)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return []PeerHint{}, nil
		}
		return nil, err
	}
	seen := map[string]int{}
	peers := []PeerHint{}
	var queryErr error
loop:
	for {
		select {
		case <-ctx.Done():
			drainEntries(entries)
			queryErr = ctx.Err()
			break loop
		case entry, ok := <-entries:
			if !ok {
				queryErr = <-done
				break loop
			}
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
	}
	if errors.Is(queryErr, context.DeadlineExceeded) {
		queryErr = nil
	}
	slices.SortFunc(peers, func(a, b PeerHint) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return peers, queryErr
}
