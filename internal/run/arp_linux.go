package run

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"syscall"
	"time"
)

// arpRetry is how often an ARP request is repeated while waiting for an answer.
const arpRetry = time.Second

// Present asks with ARP from the checker's interface in the network whether addr answers there.
// ARP stays inside the VLAN, so no firewall is in between: this only tells whether the device is on.
func (s *linuxSystem) Present(ctx context.Context, in Network, addr netip.Addr) (bool, error) {
	var present bool
	err := inNamespace(s.namespace(in.VLAN), func() error {
		iface, err := net.InterfaceByName(in.Iface)
		if err != nil {
			return fmt.Errorf("interface %s: %w", in.Iface, err)
		}
		present, err = arp(ctx, iface, in.Addr, addr)
		return err
	})
	return present, err
}

// arp sends ARP requests for to from iface every arpRetry until an answer comes or ctx is done.
func arp(ctx context.Context, iface *net.Interface, from, to netip.Addr) (bool, error) {
	if len(iface.HardwareAddr) != 6 {
		return false, fmt.Errorf("interface %s has no Ethernet address", iface.Name)
	}
	proto := htons(syscall.ETH_P_ARP)
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_DGRAM|syscall.SOCK_CLOEXEC, int(proto))
	if err != nil {
		return false, fmt.Errorf("arp socket: %w", err)
	}
	defer func() { _ = syscall.Close(fd) }()
	if err := syscall.Bind(fd, &syscall.SockaddrLinklayer{Protocol: proto, Ifindex: iface.Index}); err != nil {
		return false, fmt.Errorf("arp bind: %w", err)
	}
	// short reads, so ctx is looked at and the request repeated in time
	wait := syscall.NsecToTimeval((100 * time.Millisecond).Nanoseconds())
	if err := syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &wait); err != nil {
		return false, fmt.Errorf("arp timeout: %w", err)
	}

	request := arpRequest(iface.HardwareAddr, from, to)
	broadcast := &syscall.SockaddrLinklayer{
		Protocol: proto, Ifindex: iface.Index, Halen: 6, Addr: [8]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff},
	}
	buf := make([]byte, 128)
	var sent time.Time
	for ctx.Err() == nil {
		if time.Since(sent) >= arpRetry {
			if err := syscall.Sendto(fd, request, 0, broadcast); err != nil {
				return false, fmt.Errorf("arp send: %w", err)
			}
			sent = time.Now()
		}
		n, _, err := syscall.Recvfrom(fd, buf, 0)
		switch {
		case errors.Is(err, syscall.EAGAIN), errors.Is(err, syscall.EINTR):
			continue
		case err != nil:
			return false, fmt.Errorf("arp receive: %w", err)
		case arpReplyFrom(buf[:n], to):
			return true, nil
		}
	}
	return false, nil
}

// htons turns a port or protocol number into network byte order (big endian) on the little-endian
// platforms fwcheck runs on.
func htons(v uint16) uint16 { return v<<8 | v>>8 }
