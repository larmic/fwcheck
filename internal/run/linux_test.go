//go:build linux

package run

import (
	"context"
	"net/netip"
	"strings"
	"testing"

	"github.com/larmic/fwcheck/internal/spec"
)

// The paths that need no root: a namespace that cannot be entered is reported, never ignored.
func TestLinuxSystemWithoutNamespace(t *testing.T) {
	sys, err := NewSystem("fwcheck-test-missing-")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sys.Network("Home", 4093); err == nil || !strings.Contains(err.Error(), "fwcheck-test-missing-4093") && !strings.Contains(err.Error(), netnsDir) {
		t.Errorf("Network: err = %v", err)
	}
	if _, err := sys.Listen(Network{VLAN: 4093}, Port{"tcp", 1}, spec.IPv4, nil); err == nil {
		t.Error("Listen: want error")
	}
	if got := sys.Probe(context.Background(), Network{VLAN: 4093}, Port{"tcp", 1}, netip.MustParseAddr("192.0.2.1")); got != Unreachable {
		t.Errorf("Probe = %v, want unreachable", got)
	}
	if _, err := sys.Present(context.Background(), Network{VLAN: 4093, Iface: "fwc4093"}, netip.MustParseAddr("192.0.2.1")); err == nil {
		t.Error("Present: want error")
	}
	if _, err := sys.Resolve(context.Background(), "name.invalid", spec.IPv4); err == nil {
		t.Error("Resolve: want error for .invalid")
	}
}
