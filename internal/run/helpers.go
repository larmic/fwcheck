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

// firstIPv4 returns the first IPv4 address of the interfaces that are up and not loopback.
func firstIPv4(ifaces []net.Interface, addrs func(net.Interface) ([]net.Addr, error)) (netip.Addr, bool) {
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
					return ip.Unmap(), true
				}
			}
		}
	}
	return netip.Addr{}, false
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
