// Package netns works out the network namespaces fwcheck run tests from: one per network of the
// desired state, each with an interface in its VLAN, a fixed address outside DHCP, a default
// route to the gateway and a fixed MAC address. It only computes and writes the setup (see
// WriteScript); the person running the checker reviews the script and runs it.
//
// Everything here is derived from the snapshot (subnets, gateways, DHCP ranges and the addresses
// clients use) and from the checker itself (the interface on the trunk port). What the snapshot
// does not tell is never guessed: such a network is a problem, and no script is written.
package netns

import (
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/larmic/fwcheck/internal/snapshot"
	"github.com/larmic/fwcheck/internal/spec"
)

// autoScaleNote is the note of a network whose subnet UniFi may grow. UniFi turns that on by
// default, so the summary says it once when every network has it.
const autoScaleNote = "UniFi may grow this subnet (auto scale): run fwcheck netns again when it changes"

// DefaultHost is the host part the checker gets in every network, e.g. .5 in 10.0.30.0/24.
const DefaultHost = 5

// Host is the checker as fwcheck netns sees it: the wired interface with the default route.
type Host struct {
	Parent string           // e.g. eth0
	MAC    net.HardwareAddr // of Parent
	Addrs  []netip.Prefix   // IPv4 addresses of Parent with their prefix, e.g. 10.0.1.100/24
}

// Input is what a setup is computed from.
type Input struct {
	Networks []spec.Network // the networks to test, from the desired state
	Snapshot *snapshot.Snapshot
	Host     Host
	Native   string // the network Host.Parent is in, untagged (see NativeCandidates)
	Prefix   string // of the namespace names, e.g. "fwcheck-vlan"
	HostNum  int    // preferred host part, DefaultHost if 0
}

// Namespace is the setup of one network.
type Namespace struct {
	Network string
	VLAN    int
	Native  bool             // untagged on Parent: a macvlan instead of a VLAN interface
	IPv6    bool             // IPv6 by SLAAC from the gateway's router advertisements; off otherwise
	Name    string           // of the namespace, e.g. fwcheck-vlan30
	Dev     string           // of its interface, e.g. fwc30
	Addr    netip.Prefix     // the checker's address with the prefix of the subnet
	Gateway netip.Addr       // the default route
	MAC     net.HardwareAddr // fixed, so UniFi sees the same client after every reboot
	DHCP    string           // the DHCP range for the summary, "none" without DHCP
	Notes   []string         // what the summary points out, e.g. why the address is not .5
}

// Setup is the computed setup of all networks.
type Setup struct {
	Parent        string
	Prefix        string       // of the namespace names
	Native        string       // name of the network Parent is in
	NativeVLAN    int          // its VLAN
	NativeSubnet  netip.Prefix // its subnet
	NativeGateway netip.Addr   // its gateway; the script checks Parent reaches it directly
	Namespaces    []Namespace  // ordered by VLAN
	Left          []Left       // networks of the desired state that get no namespace, ordered by VLAN
}

// Left is a network of the desired state the checker cannot join, and why. fwcheck run skips the
// tests from it and to it.
type Left struct {
	Network string
	VLAN    int
	Why     string
}

// leftDefault says why UniFi's default network gets no namespace when another network is native.
const leftDefault = "UniFi does not tag its default network (VLAN 1) on a port whose native network is another one"

// Build computes the setup. It returns every problem it finds, one per line, and no setup if
// there is any: a network the snapshot does not describe well enough, or one without a free address.
func Build(in Input) (*Setup, []string) {
	var problems []string
	if len(in.Host.MAC) != 6 {
		problems = append(problems, fmt.Sprintf("%s has no Ethernet MAC address", in.Host.Parent))
	}
	hostNum := in.HostNum
	if hostNum == 0 {
		hostNum = DefaultHost
	}

	s := &Setup{Parent: in.Host.Parent, Prefix: in.Prefix}
	native, ok := findByName(in.Snapshot, in.Native)
	if !ok {
		problems = append(problems, fmt.Sprintf("the native network %q is not in the snapshot", in.Native))
	} else if subnet, gw, err := gatewayOf(native); err != nil {
		problems = append(problems, fmt.Sprintf("%s (VLAN %d), the native network: %v", native.Name, native.VLANID, err))
	} else {
		s.Native, s.NativeVLAN, s.NativeSubnet, s.NativeGateway = native.Name, native.VLANID, subnet, gw
	}

	networks := slices.SortedFunc(slices.Values(in.Networks), func(a, b spec.Network) int { return a.VLAN - b.VLAN })
	for _, want := range networks {
		if isDefault(in.Snapshot, want.VLAN) && s.Native != "" && want.VLAN != s.NativeVLAN {
			s.Left = append(s.Left, Left{Network: want.Name, VLAN: want.VLAN, Why: leftDefault})
			continue
		}
		ns, err := namespace(in, want, hostNum)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s (VLAN %d): %v", want.Name, want.VLAN, err))
			continue
		}
		s.Namespaces = append(s.Namespaces, ns)
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return s, nil
}

// NativeCandidates returns the networks of the snapshot whose subnet holds an address of the
// checker's interface: exactly one when it is clear which network arrives untagged.
func NativeCandidates(snap *snapshot.Snapshot, host Host) []snapshot.Network {
	var out []snapshot.Network
	for _, n := range snap.Networks {
		subnet, _, err := gatewayOf(n)
		if err != nil {
			continue
		}
		if slices.ContainsFunc(host.Addrs, func(a netip.Prefix) bool { return subnet.Contains(a.Addr()) }) {
			out = append(out, n)
		}
	}
	return out
}

// Subnet returns the subnet of a network of the snapshot, if the snapshot knows it.
func Subnet(n snapshot.Network) (netip.Prefix, bool) {
	subnet, _, err := gatewayOf(n)
	return subnet, err == nil
}

// isDefault reports whether the network with the VLAN is UniFi's default network.
func isDefault(snap *snapshot.Snapshot, vlan int) bool {
	return slices.ContainsFunc(snap.Networks, func(n snapshot.Network) bool { return n.VLANID == vlan && n.Default })
}

func findByName(snap *snapshot.Snapshot, name string) (snapshot.Network, bool) {
	i := slices.IndexFunc(snap.Networks, func(n snapshot.Network) bool { return n.Name == name })
	if i < 0 {
		return snapshot.Network{}, false
	}
	return snap.Networks[i], true
}

// gatewayOf returns the subnet of a network and the gateway's own address in it.
func gatewayOf(n snapshot.Network) (netip.Prefix, netip.Addr, error) {
	if n.IPv4 == nil {
		if n.Management != "" && n.Management != "GATEWAY" {
			return netip.Prefix{}, netip.Addr{}, fmt.Errorf("not managed by the UniFi gateway (%s), so the snapshot has no subnet", n.Management)
		}
		return netip.Prefix{}, netip.Addr{}, fmt.Errorf("the snapshot has no IPv4 configuration: export again with this fwcheck; " +
			"if it is still missing, your UniFi Network does not provide it")
	}
	gw, err := netip.ParseAddr(n.IPv4.HostIPAddress)
	if err != nil || !gw.Is4() {
		return netip.Prefix{}, netip.Addr{}, fmt.Errorf("gateway address %q is not an IPv4 address", n.IPv4.HostIPAddress)
	}
	if n.IPv4.PrefixLength < 8 || n.IPv4.PrefixLength > 30 {
		return netip.Prefix{}, netip.Addr{}, fmt.Errorf("prefix length %d is not between 8 and 30", n.IPv4.PrefixLength)
	}
	return netip.PrefixFrom(gw, n.IPv4.PrefixLength).Masked(), gw, nil
}

func namespace(in Input, want spec.Network, hostNum int) (Namespace, error) {
	i := slices.IndexFunc(in.Snapshot.Networks, func(n snapshot.Network) bool { return n.VLANID == want.VLAN })
	if i < 0 {
		return Namespace{}, fmt.Errorf("no network with this VLAN in the snapshot")
	}
	n := in.Snapshot.Networks[i]
	subnet, gw, err := gatewayOf(n)
	if err != nil {
		return Namespace{}, err
	}

	taken := map[netip.Addr]string{gw: "the gateway"}
	ns := Namespace{
		Network: want.Name,
		VLAN:    want.VLAN,
		Native:  n.Name == in.Native,
		IPv6:    want.IPv6,
		Name:    in.Prefix + strconv.Itoa(want.VLAN),
		Dev:     "fwc" + strconv.Itoa(want.VLAN),
		Gateway: gw,
		MAC:     mac(in.Host.MAC, want.VLAN),
		DHCP:    "none",
	}
	if !n.Enabled {
		ns.Notes = append(ns.Notes, "the network is disabled in UniFi")
	}
	if n.IPv4.AutoScaleEnabled {
		ns.Notes = append(ns.Notes, autoScaleNote)
	}

	var dhcp *[2]netip.Addr
	if d := n.IPv4.DHCP; d != nil {
		if d.Mode != "SERVER" {
			return Namespace{}, fmt.Errorf("DHCP mode %s: fwcheck cannot tell which addresses DHCP hands out", d.Mode)
		}
		r, err := dhcpRange(d, subnet)
		if err != nil {
			return Namespace{}, err
		}
		dhcp = &r
		ns.DHCP = shortRange(r)
		if d.GatewayIPAddressOverride != "" {
			override, err := netip.ParseAddr(d.GatewayIPAddressOverride)
			if err != nil || !subnet.Contains(override) {
				return Namespace{}, fmt.Errorf("DHCP gateway override %q is not an address in %s", d.GatewayIPAddressOverride, subnet)
			}
			ns.Gateway = override
			taken[override] = "the gateway DHCP hands out"
			ns.Notes = append(ns.Notes, fmt.Sprintf("DHCP hands out %s as gateway, not the UniFi gateway %s: so does the checker", override, gw))
		}
	}
	for _, c := range in.Snapshot.Clients {
		if a, err := netip.ParseAddr(c.IPAddress); err == nil && subnet.Contains(a) {
			taken[a] = "used by the client " + clientName(c)
		}
	}
	for _, a := range in.Host.Addrs {
		if subnet.Contains(a.Addr()) {
			taken[a.Addr()] = "the address of " + in.Host.Parent
		}
	}

	addr, note, err := pick(subnet, hostNum, dhcp, taken)
	if err != nil {
		return Namespace{}, err
	}
	if note != "" {
		ns.Notes = append([]string{note}, ns.Notes...)
	}
	ns.Addr = netip.PrefixFrom(addr, subnet.Bits())
	return ns, nil
}

func dhcpRange(d *snapshot.DHCPConfig, subnet netip.Prefix) ([2]netip.Addr, error) {
	if d.IPAddressRange == nil {
		return [2]netip.Addr{}, fmt.Errorf("DHCP is on, but the snapshot has no DHCP range")
	}
	start, err1 := netip.ParseAddr(d.IPAddressRange.Start)
	stop, err2 := netip.ParseAddr(d.IPAddressRange.Stop)
	if err1 != nil || err2 != nil || !subnet.Contains(start) || !subnet.Contains(stop) || stop.Less(start) {
		return [2]netip.Addr{}, fmt.Errorf("DHCP range %s-%s is not a range in %s", d.IPAddressRange.Start, d.IPAddressRange.Stop, subnet)
	}
	return [2]netip.Addr{start, stop}, nil
}

// pick returns the preferred address subnet+hostNum if it is free, or else the next free one
// above it (wrapping around), with a note why it is not the preferred one.
func pick(subnet netip.Prefix, hostNum int, dhcp *[2]netip.Addr, taken map[netip.Addr]string) (netip.Addr, string, error) {
	first, last := subnet.Addr().Next(), broadcast(subnet).Prev()
	why := func(a netip.Addr) string {
		if dhcp != nil && !a.Less(dhcp[0]) && !dhcp[1].Less(a) {
			return "in the DHCP range"
		}
		return taken[a]
	}

	preferred := first
	for range hostNum - 1 {
		if preferred == last {
			preferred = first // the subnet is smaller than hostNum
			break
		}
		preferred = preferred.Next()
	}
	a := preferred
	for {
		if why(a) == "" {
			if a == preferred {
				return a, "", nil
			}
			return a, fmt.Sprintf(".%s is %s, took .%s", lastPart(preferred), why(preferred), lastPart(a)), nil
		}
		a = a.Next()
		if !subnet.Contains(a) || a == last.Next() {
			a = first
		}
		if a == preferred {
			return netip.Addr{}, "", fmt.Errorf("no free address in %s outside the DHCP range", subnet)
		}
	}
}

func broadcast(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().As4()
	for i := p.Bits(); i < 32; i++ {
		b[i/8] |= 0x80 >> (i % 8)
	}
	return netip.AddrFrom4(b)
}

// lastPart is the part of an address after the last dot, e.g. "5" for 10.0.30.5.
func lastPart(a netip.Addr) string {
	s := a.String()
	return s[strings.LastIndexByte(s, '.')+1:]
}

// shortRange writes a range as .100-.254 when both ends differ only in the last part.
func shortRange(r [2]netip.Addr) string {
	a, b := r[0].As4(), r[1].As4()
	if a[0] == b[0] && a[1] == b[1] && a[2] == b[2] {
		return "." + lastPart(r[0]) + "-." + lastPart(r[1])
	}
	return r[0].String() + "-" + r[1].String()
}

// mac derives the fixed MAC address of a test interface from the checker's own: locally
// administered (02), the last three bytes of the checker's MAC, then the VLAN ID. Unique per
// VLAN and per checker, and the same every time.
func mac(parent net.HardwareAddr, vlan int) net.HardwareAddr {
	if len(parent) != 6 || vlan < 0 || vlan > 0xffff {
		return nil
	}
	hi, lo := vlan>>8, vlan&0xff
	if hi > 0xff || lo > 0xff {
		return nil
	}
	return net.HardwareAddr{0x02, parent[3], parent[4], parent[5], byte(hi), byte(lo)}
}

func clientName(c snapshot.Client) string {
	if c.Name != "" {
		return c.Name
	}
	return c.MACAddress
}
