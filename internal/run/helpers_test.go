package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"syscall"
	"testing"
)

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "i/o timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

func TestClassify(t *testing.T) {
	tests := []struct {
		err  error
		want Outcome
	}{
		{nil, Connected},
		{&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}, Refused},
		{fmt.Errorf("dial: %w", context.DeadlineExceeded), TimedOut},
		{os.ErrDeadlineExceeded, TimedOut},
		{&net.OpError{Op: "read", Err: timeoutErr{}}, TimedOut},
		{&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.EHOSTUNREACH)}, Unreachable},
		{errors.New("something else"), Unreachable},
	}
	for _, tt := range tests {
		if got := classify(tt.err); got != tt.want {
			t.Errorf("classify(%v) = %v, want %v", tt.err, got, tt.want)
		}
	}
}

func TestDefaultGateway(t *testing.T) {
	route := []byte(`Iface	Destination	Gateway 	Flags	RefCnt	Use	Metric	Mask		MTU	Window	IRTT
eth0	00010A0A	00000000	0001	0	0	0	00FFFFFF	0	0	0
eth0	00000000	ZZZZZZZZ	0003	0	0	0	00000000	0	0	0
eth0	00000000	00000000	0003	0	0	0	00000000	0	0	0
eth0	00000000	010A0A0A	0003	0	0	0	00000000	0	0	0
`)
	got, ok := defaultGateway(route)
	if !ok || got != netip.MustParseAddr("10.10.10.1") {
		t.Errorf("defaultGateway = %v %v, want 10.10.10.1", got, ok)
	}
	if _, ok := defaultGateway([]byte("Iface\tDestination\tGateway\neth0\t00010A0A\t00000000\n")); ok {
		t.Error("found a gateway in a table without default route")
	}
}

func TestFirstIPv4(t *testing.T) {
	ifaces := []net.Interface{
		{Name: "lo", Flags: net.FlagUp | net.FlagLoopback},
		{Name: "down", Flags: 0},
		{Name: "broken", Flags: net.FlagUp},
		{Name: "v6only", Flags: net.FlagUp},
		{Name: "vlan5", Flags: net.FlagUp},
	}
	addrs := map[string][]net.Addr{
		"lo":     {&net.IPNet{IP: net.ParseIP("127.0.0.1")}},
		"down":   {&net.IPNet{IP: net.ParseIP("10.0.0.9")}},
		"v6only": {&net.IPNet{IP: net.ParseIP("2001:db8::1")}, &net.IPAddr{IP: net.ParseIP("10.0.0.8")}},
		"vlan5":  {&net.IPNet{IP: net.ParseIP("10.0.5.2"), Mask: net.CIDRMask(24, 32)}},
	}
	got, iface, ok := firstIPv4(ifaces, func(i net.Interface) ([]net.Addr, error) {
		if i.Name == "broken" {
			return nil, errors.New("no addresses")
		}
		return addrs[i.Name], nil
	})
	if !ok || got != netip.MustParsePrefix("10.0.5.2/24") || iface != "vlan5" {
		t.Errorf("firstIPv4 = %v %s %v, want 10.0.5.2/24 on vlan5", got, iface, ok)
	}
	if _, _, ok := firstIPv4(ifaces[:2], func(i net.Interface) ([]net.Addr, error) { return addrs[i.Name], nil }); ok {
		t.Error("found an address on loopback or a down interface")
	}
}

func TestDNSQuery(t *testing.T) {
	// header (12 bytes) + root name (1) + type and class (4)
	if len(dnsQuery) != 17 || dnsQuery[5] != 1 {
		t.Errorf("dnsQuery = % x", dnsQuery)
	}
}

func TestARP(t *testing.T) {
	mac := net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x00, 0x05}
	from, to := netip.MustParseAddr("10.0.5.2"), netip.MustParseAddr("10.0.5.40")
	req := arpRequest(mac, from, to)
	want := []byte{
		0, 1, 8, 0, 6, 4, 0, 1, // Ethernet, IPv4, request
		2, 0, 0, 0, 0, 5, 10, 0, 5, 2, // sender: the checker
		0, 0, 0, 0, 0, 0, 10, 0, 5, 40, // target: who has 10.0.5.40?
	}
	if !bytes.Equal(req, want) {
		t.Errorf("arpRequest = % x\nwant         % x", req, want)
	}

	reply := func(op byte, sender netip.Addr) []byte {
		s := sender.As4()
		b := []byte{0, 1, 8, 0, 6, 4, 0, op, 2, 0, 0, 0, 0, 0x40}
		b = append(b, s[:]...)
		return append(b, 2, 0, 0, 0, 0, 5, 10, 0, 5, 2)
	}
	tests := []struct {
		name string
		b    []byte
		want bool
	}{
		{"reply from the device", reply(2, to), true},
		{"reply from another device", reply(2, netip.MustParseAddr("10.0.5.41")), false},
		{"a request, e.g. our own", reply(1, to), false},
		{"too short", reply(2, to)[:20], false},
	}
	for _, tt := range tests {
		if got := arpReplyFrom(tt.b, to); got != tt.want {
			t.Errorf("%s: arpReplyFrom = %v, want %v", tt.name, got, tt.want)
		}
	}
}
