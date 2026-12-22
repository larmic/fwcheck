package netns

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

// ReadHost finds the checker's interface on the trunk port: the one with the IPv4 default route
// (from /proc/net/route, so Linux only), with its MAC and IPv4 addresses. A wireless interface
// is refused: VLANs arrive over the cable.
func ReadHost() (Host, error) {
	f, err := os.Open("/proc/net/route")
	if errors.Is(err, fs.ErrNotExist) {
		return Host{}, errors.New("no /proc/net/route: fwcheck netns runs on the checker (Linux)")
	}
	if err != nil {
		return Host{}, fmt.Errorf("read routes: %w", err)
	}
	defer func() { _ = f.Close() }()
	name, err := defaultRoute(f)
	if err != nil {
		return Host{}, err
	}
	if _, err := os.Stat("/sys/class/net/" + name + "/wireless"); err == nil {
		return Host{}, fmt.Errorf("the default route goes over %s, a wireless interface: the checker needs the cable", name)
	}
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return Host{}, fmt.Errorf("interface %s: %w", name, err)
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return Host{}, fmt.Errorf("addresses of %s: %w", name, err)
	}
	return hostOf(name, iface.HardwareAddr, addrs), nil
}

// hostOf keeps the IPv4 addresses of an interface.
func hostOf(name string, mac net.HardwareAddr, addrs []net.Addr) Host {
	h := Host{Parent: name, MAC: mac}
	for _, a := range addrs {
		p, err := netip.ParsePrefix(a.String())
		if err == nil && p.Addr().Is4() {
			h.Addrs = append(h.Addrs, p)
		}
	}
	return h
}

// defaultRoute returns the interface of the IPv4 default route with the lowest metric, read from
// the format of /proc/net/route: Iface Destination Gateway Flags RefCnt Use Metric Mask ...
func defaultRoute(r io.Reader) (string, error) {
	const rtfUp = 0x1
	best, bestMetric := "", -1
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue // the header, or not a default route
		}
		flags, err1 := strconv.ParseUint(f[3], 16, 32)
		metric, err2 := strconv.Atoi(f[6])
		if err1 != nil || err2 != nil || flags&rtfUp == 0 {
			continue
		}
		if bestMetric < 0 || metric < bestMetric {
			best, bestMetric = f[0], metric
		}
	}
	if err := sc.Err(); err != nil {
		return "", fmt.Errorf("read routes: %w", err)
	}
	if best == "" {
		return "", errors.New("no IPv4 default route: the checker needs a working connection on its trunk port")
	}
	return best, nil
}
