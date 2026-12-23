package run

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"syscall"
)

// classify turns the error of a connection attempt into an Outcome.
func classify(err error) Outcome {
	var netErr net.Error
	switch {
	case err == nil:
		return Connected
	case errors.Is(err, syscall.ECONNREFUSED):
		return Refused
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded),
		errors.As(err, &netErr) && netErr.Timeout():
		return TimedOut
	default: // EHOSTUNREACH, ENETUNREACH and anything else that is not an answer from the target
		return Unreachable
	}
}

// defaultGateway reads the default IPv4 gateway from the contents of /proc/net/route, where
// addresses are hex encoded in host byte order (little endian on the platforms fwcheck runs on).
func defaultGateway(route []byte) (netip.Addr, bool) {
	s := bufio.NewScanner(bytes.NewReader(route))
	for s.Scan() {
		f := strings.Fields(s.Text())
		if len(f) < 3 || f[1] != "00000000" {
			continue
		}
		b, err := hex.DecodeString(f[2])
		if err != nil || len(b) != 4 {
			continue
		}
		slices.Reverse(b) // little endian
		if ip := netip.AddrFrom4([4]byte(b)); !ip.IsUnspecified() {
			return ip, true
		}
	}
	return netip.Addr{}, false
}

// firstIPv4 returns the first IPv4 address of the interfaces that are up and not loopback, with the
// length of its subnet, and the name of its interface.
func firstIPv4(ifaces []net.Interface, addrs func(net.Interface) ([]net.Addr, error)) (netip.Prefix, string, bool) {
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		list, err := addrs(iface)
		if err != nil {
			continue
		}
		for _, a := range list {
			if ipNet, ok := a.(*net.IPNet); ok {
				if ip, ok := netip.AddrFromSlice(ipNet.IP); ok && ip.Unmap().Is4() {
					bits, _ := ipNet.Mask.Size()
					return netip.PrefixFrom(ip.Unmap(), bits), iface.Name, true
				}
			}
		}
	}
	return netip.Prefix{}, "", false
}

// globalIPv6 returns the global IPv6 addresses (SLAAC, not link-local) of the interfaces that are
// up and not loopback.
func globalIPv6(ifaces []net.Interface, addrs func(net.Interface) ([]net.Addr, error)) []netip.Addr {
	var out []netip.Addr
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		list, err := addrs(iface)
		if err != nil {
			continue
		}
		for _, a := range list {
			if ipNet, ok := a.(*net.IPNet); ok {
				if ip, ok := netip.AddrFromSlice(ipNet.IP); ok && ip.Is6() && !ip.Is4In6() && ip.IsGlobalUnicast() {
					out = append(out, ip)
				}
			}
		}
	}
	return out
}

// defaultGateway6 reads the IPv6 default gateway from the contents of /proc/net/ipv6_route: the
// next hop of the route to ::/0, usually the link-local address of the router, which needs the
// interface (the last field) as its zone.
func defaultGateway6(route []byte) (netip.Addr, bool) {
	s := bufio.NewScanner(bytes.NewReader(route))
	for s.Scan() {
		f := strings.Fields(s.Text())
		if len(f) < 10 || f[0] != strings.Repeat("0", 32) || f[1] != "00" {
			continue
		}
		b, err := hex.DecodeString(f[4])
		if err != nil || len(b) != 16 {
			continue
		}
		ip := netip.AddrFrom16([16]byte(b))
		if ip.IsUnspecified() {
			continue
		}
		if ip.IsLinkLocalUnicast() {
			ip = ip.WithZone(f[9])
		}
		return ip, true
	}
	return netip.Addr{}, false
}

// arpRequest is an ARP request for Ethernet and IPv4: who has to? Tell mac, from.
func arpRequest(mac net.HardwareAddr, from, to netip.Addr) []byte {
	b := []byte{
		0x00, 0x01, // hardware: Ethernet
		0x08, 0x00, // protocol: IPv4
		6, 4, // address lengths
		0x00, 0x01, // request
	}
	f, t := from.As4(), to.As4()
	b = append(b, mac[:6]...)
	b = append(b, f[:]...)
	b = append(b, make([]byte, 6)...) // the hardware address asked for
	return append(b, t[:]...)
}

// arpReplyFrom reports whether b is an ARP reply from addr: addr is on and answers in the network.
func arpReplyFrom(b []byte, addr netip.Addr) bool {
	if len(b) < 28 || b[6] != 0x00 || b[7] != 0x02 {
		return false
	}
	a := addr.As4()
	return bytes.Equal(b[14:18], a[:])
}

// dnsQuery is a DNS query for the name servers of the root zone. Any DNS server answers it,
// which is all a UDP test on port 53 needs; the checker's own test port echoes it back.
var dnsQuery = []byte{
	0x66, 0x77, // id
	0x01, 0x00, // standard query, recursion desired
	0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, // one question
	0x00,       // root
	0x00, 0x02, // NS
	0x00, 0x01, // IN
}
