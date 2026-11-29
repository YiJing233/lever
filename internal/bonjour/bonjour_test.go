package bonjour

import (
	"context"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRankLocalAddrsPrioritizesRoutableLANIPs(t *testing.T) {
	loopback := net.IPv4(127, 0, 0, 1)
	linkLocal := net.IPv4(169, 254, 12, 34)
	publicIP := net.IPv4(198, 51, 100, 8)
	cgnat := net.IPv4(100, 64, 5, 6)
	privA := net.IPv4(192, 168, 1, 42)
	privB := net.IPv4(10, 0, 0, 8)

	got := rankLocalAddrs([]ipPort{
		{ip: loopback, port: 9000},
		{ip: linkLocal, port: 9000},
		{ip: publicIP, port: 9000},
		{ip: cgnat, port: 9000},
		{ip: privA, port: 9000},
		{ip: privA, port: 9000},
		{ip: privB, port: 9000},
	})
	want := []string{
		net.JoinHostPort(privA.String(), "9000"),
		net.JoinHostPort(privB.String(), "9000"),
		net.JoinHostPort(cgnat.String(), "9000"),
		net.JoinHostPort(linkLocal.String(), "9000"),
		net.JoinHostPort(loopback.String(), "9000"),
	}
	if !slices.Equal(got, want) {
		t.Fatalf("rankLocalAddrs() = %v, want %v", got, want)
	}
}

func TestAdvertiseDiscoverAddrsAndCancel(t *testing.T) {
	id := uuid.NewString()
	ad, err := Advertise(id, 41234, []net.IP{net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatalf("Advertise failed: %v", err)
	}
	defer ad.Close()

	if !Alive(ad) {
		t.Fatal("expected fresh advertisement to report Alive() == true")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	addrs, err := DiscoverAddrs(ctx, id)
	if err != nil {
		t.Fatalf("DiscoverAddrs failed: %v", err)
	}
	if len(addrs) == 0 {
		t.Fatal("expected at least one discovered address")
	}
	for _, a := range addrs {
		host, port, err := net.SplitHostPort(a)
		if err != nil || port != "41234" || !IsLocalAddr(net.ParseIP(host)) {
			t.Fatalf("unexpected discovered addr %q", a)
		}
	}

	// Verify context cancellation wakes up a missing-host resolve promptly.
	missingID := uuid.NewString()
	cancelCtx, cancelMissing := context.WithTimeout(t.Context(), 120*time.Millisecond)
	defer cancelMissing()
	start := time.Now()
	_, err = DiscoverAddrs(cancelCtx, missingID)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected error for missing Bonjour service")
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("DiscoverAddrs did not honor cancellation promptly: took %v", elapsed)
	}

	if err := ad.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if Alive(ad) {
		t.Fatal("expected closed advertisement to report Alive() == false")
	}
}
