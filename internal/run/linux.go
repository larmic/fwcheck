//go:build linux

package run

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"runtime"
	"strconv"
	"syscall"

	"github.com/larmic/fwcheck/internal/spec"
)

// netnsDir is where `ip netns add` and systemd keep named network namespaces.
const netnsDir = "/run/netns"

// NewSystem returns the Linux access to the networks: the network of VLAN n is the named
// network namespace prefix+n (e.g. fwcheck-vlan5), set up beforehand by the system.
func NewSystem(prefix string) (System, error) {
	return &linuxSystem{prefix: prefix}, nil
}

type linuxSystem struct {
	prefix string
}

func (s *linuxSystem) namespace(vlan int) string { return s.prefix + strconv.Itoa(vlan) }

// inNamespace runs fn on an OS thread that has entered the network namespace. Sockets created
// in fn belong to that namespace and can be used from anywhere afterwards. The thread is never
// unlocked: it ends with its goroutine, so nothing else ever runs in the namespace.
func inNamespace(name string, fn func() error) error {
	errc := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		errc <- enter(name, fn)
	}()
	return <-errc
}

func enter(name string, fn func() error) error {
	root, err := os.OpenRoot(netnsDir)
	if err != nil {
		return fmt.Errorf("open %s: %w", netnsDir, err)
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("network namespace %s does not exist", name)
	}
	if err != nil {
		return fmt.Errorf("open network namespace %s: %w", name, err)
	}
	defer func() { _ = f.Close() }()

	if _, _, errno := syscall.RawSyscall(sysSetns, f.Fd(), syscall.CLONE_NEWNET, 0); errno != 0 {
		if errno == syscall.EPERM {
			return fmt.Errorf("enter network namespace %s: %w (run as root or with CAP_SYS_ADMIN)", name, errno)
		}
		return fmt.Errorf("enter network namespace %s: %w", name, errno)
	}
	return fn()
}

func (s *linuxSystem) Network(name string, vlan int) (Network, error) {
	n := Network{Name: name, VLAN: vlan}
	err := inNamespace(s.namespace(vlan), func() error {
		ifaces, err := net.Interfaces()
		if err != nil {
			return fmt.Errorf("list interfaces: %w", err)
		}
		prefix, iface, ok := firstIPv4(ifaces, func(i net.Interface) ([]net.Addr, error) { return i.Addrs() })
		if !ok {
			return errors.New("no interface with an IPv4 address")
		}
		n.Addr, n.Prefix, n.Iface = prefix.Addr(), prefix.Masked(), iface
		n.Addrs6 = globalIPv6(ifaces, func(i net.Interface) ([]net.Addr, error) { return i.Addrs() })
		// thread-self: the routes of the namespace this thread is in, not those of the process
		if route, err := os.ReadFile("/proc/thread-self/net/route"); err == nil {
			n.Gateway, _ = defaultGateway(route)
		}
		if len(n.Addrs6) > 0 {
			if route, err := os.ReadFile("/proc/thread-self/net/ipv6_route"); err == nil {
				n.Gateway6, _ = defaultGateway6(route)
			}
		}
		return nil
	})
	return n, err
}

func (s *linuxSystem) Listen(n Network, p Port, ip int, allowed func(netip.Addr) bool) (func() error, error) {
	var closeFn func() error
	family := "4"
	if ip == spec.IPv6 {
		family = "6"
	}
	err := inNamespace(s.namespace(n.VLAN), func() error {
		var lc net.ListenConfig
		addr := ":" + strconv.Itoa(p.Num)
		if p.Proto == "udp" {
			pc, err := lc.ListenPacket(context.Background(), "udp"+family, addr)
			if err != nil {
				return fmt.Errorf("listen: %w", err)
			}
			go echo(pc, allowed)
			closeFn = pc.Close
			return nil
		}
		ln, err := lc.Listen(context.Background(), "tcp"+family, addr)
		if err != nil {
			return fmt.Errorf("listen: %w", err)
		}
		go accept(ln)
		closeFn = ln.Close
		return nil
	})
	return closeFn, err
}

// accept closes every connection right away: the test only needs the handshake to succeed.
func accept(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return // closed at the end of the run
		}
		_ = c.Close()
	}
}

// echo answers UDP datagrams from the checker's own addresses with their content.
func echo(pc net.PacketConn, allowed func(netip.Addr) bool) {
	buf := make([]byte, 512)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			return // closed at the end of the run
		}
		if ua, ok := from.(*net.UDPAddr); ok && allowed(ua.AddrPort().Addr()) {
			_, _ = pc.WriteTo(buf[:n], from) // a lost answer shows up as a timeout at the sender
		}
	}
}

func (s *linuxSystem) Probe(ctx context.Context, from Network, p Port, addr netip.Addr) Outcome {
	outcome := Unreachable
	target := net.JoinHostPort(addr.String(), strconv.Itoa(p.Num))
	family := "4"
	if !addr.Is4() {
		family = "6"
	}
	err := inNamespace(s.namespace(from.VLAN), func() error {
		var d net.Dialer
		conn, err := d.DialContext(ctx, p.Proto+family, target)
		if err != nil || p.Proto == "tcp" {
			outcome = classify(err)
			if conn != nil {
				_ = conn.Close()
			}
			return nil
		}
		defer func() { _ = conn.Close() }()
		if deadline, ok := ctx.Deadline(); ok {
			_ = conn.SetDeadline(deadline)
		}
		if _, err := conn.Write(dnsQuery); err != nil {
			outcome = classify(err)
			return nil
		}
		_, err = conn.Read(make([]byte, 512))
		outcome = classify(err)
		return nil
	})
	if err != nil {
		return Unreachable
	}
	return outcome
}

func (s *linuxSystem) Resolve(ctx context.Context, host string, ip int) (netip.Addr, error) {
	network := "ip4"
	if ip == spec.IPv6 {
		network = "ip6"
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, network, host)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("resolve %s: %w", host, err)
	}
	return addrs[0].Unmap(), nil
}
