//go:build linux

package run

import (
	"context"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/larmic/fwcheck/internal/spec"
)

// TestLinuxSystem runs the Linux implementation against real network namespaces: two "VLANs"
// (fwtest-vlan10, fwtest-vlan30) connected through a router namespace whose nftables rules
// play the UniFi gateway, set up by testdata/netns-setup.sh. It needs root, so it only runs
// with FWCHECK_NETNS_TEST=1, see `make integration`.
func TestLinuxSystem(t *testing.T) {
	if os.Getenv("FWCHECK_NETNS_TEST") != "1" {
		t.Skip("set FWCHECK_NETNS_TEST=1 and run as root to test real network namespaces (make integration)")
	}
	sys, err := NewSystem("fwtest-vlan")
	if err != nil {
		t.Fatal(err)
	}
	home, err := sys.Network("Home", 10)
	if err != nil {
		t.Fatal(err)
	}
	iot, err := sys.Network("IoT", 30)
	if err != nil {
		t.Fatal(err)
	}
	if home.Addr != netip.MustParseAddr("10.10.0.2") || home.Gateway != netip.MustParseAddr("10.10.0.1") ||
		home.Prefix != netip.MustParsePrefix("10.10.0.0/24") || home.Iface != "v10" {
		t.Fatalf("Home = %+v", home)
	}

	if !slices.Equal(home.Addrs6, []netip.Addr{netip.MustParseAddr("2001:db8:10::2")}) ||
		home.Gateway6 != netip.MustParseAddr("2001:db8:10::1") {
		t.Fatalf("Home IPv6 = %v via %v", home.Addrs6, home.Gateway6)
	}

	// ARP inside the network: the router answers for its address, nobody for .99
	for addr, want := range map[string]bool{"10.10.0.1": true, "10.10.0.99": false} {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		present, err := sys.Present(ctx, home, netip.MustParseAddr(addr))
		cancel()
		if err != nil || present != want {
			t.Errorf("Present(%s) = %v %v, want %v", addr, present, err, want)
		}
	}

	own := func(a netip.Addr) bool {
		return a == home.Addr || a == iot.Addr || slices.Contains(home.Addrs6, a) || slices.Contains(iot.Addrs6, a)
	}
	for _, ip := range []int{spec.IPv4, spec.IPv6} {
		for _, p := range []Port{{"tcp", 22}, {"tcp", 443}, {"tcp", 8080}, {"tcp", 8081}, {"udp", 5353}, {"udp", 5354}} {
			closeFn, err := sys.Listen(home, p, ip, own)
			if err != nil {
				t.Fatalf("listen %s IPv%d: %v", p, ip, err)
			}
			t.Cleanup(func() { _ = closeFn() })
		}
	}
	home6 := home.Addrs6[0]

	probe := func(from Network, p Port, to netip.Addr) Outcome {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		return sys.Probe(ctx, from, p, to)
	}
	tests := []struct {
		name string
		from Network
		port Port
		to   netip.Addr
		want Outcome
	}{
		{"allowed through the router", iot, Port{"tcp", 8080}, home.Addr, Connected},
		{"rejected by the router", iot, Port{"tcp", 443}, home.Addr, Refused},
		{"dropped by the router", iot, Port{"tcp", 22}, home.Addr, TimedOut},
		{"udp echoed by the test port", iot, Port{"udp", 5353}, home.Addr, Connected},
		{"udp dropped by the router", iot, Port{"udp", 5354}, home.Addr, TimedOut},
		{"closed port on the gateway", iot, Port{"tcp", 9}, iot.Gateway, Refused},
		{"no route", iot, Port{"tcp", 80}, netip.MustParseAddr("10.99.0.1"), Unreachable},
		{"IPv4 where only IPv6 is dropped", iot, Port{"tcp", 8081}, home.Addr, Connected},
		{"IPv6 allowed through the router", iot, Port{"tcp", 8080}, home6, Connected},
		{"IPv6 rejected by the router", iot, Port{"tcp", 443}, home6, Refused},
		{"IPv6 dropped by the router", iot, Port{"tcp", 8081}, home6, TimedOut},
		{"IPv6 udp echoed by the test port", iot, Port{"udp", 5353}, home6, Connected},
		{"IPv6 closed port on the gateway", iot, Port{"tcp", 9}, iot.Gateway6, Refused},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := probe(tt.from, tt.port, tt.to); got != tt.want {
				t.Errorf("probe %s %s = %v, want %v", tt.to, tt.port, got, tt.want)
			}
		})
	}

	if _, err := sys.Network("Nope", 99); err == nil || !strings.Contains(err.Error(), "fwtest-vlan99 does not exist") {
		t.Errorf("missing namespace: err = %v", err)
	}
}
