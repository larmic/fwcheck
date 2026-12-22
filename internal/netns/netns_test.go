package netns

import (
	"bytes"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"testing"

	"github.com/larmic/fwcheck/internal/snapshot"
	"github.com/larmic/fwcheck/internal/spec"
)

// network is a network managed by the gateway: gateway .1 in 10.0.<vlan>.0/24, DHCP .100-.254.
func network(name string, vlan int) snapshot.Network {
	sub := "10.0." + strconv.Itoa(vlan) + "."
	return snapshot.Network{
		ID: "net-" + strconv.Itoa(vlan), Name: name, Enabled: true, VLANID: vlan, Management: "GATEWAY",
		IPv4: &snapshot.IPv4Config{HostIPAddress: sub + "1", PrefixLength: 24, DHCP: &snapshot.DHCPConfig{
			Mode: "SERVER", IPAddressRange: &snapshot.IPRange{Start: sub + "100", Stop: sub + "254"},
		}},
	}
}

var checker = Host{
	Parent: "eth0",
	MAC:    net.HardwareAddr{0xb8, 0x27, 0xeb, 0x12, 0x34, 0x56},
	Addrs:  []netip.Prefix{netip.MustParsePrefix("10.0.1.100/24")},
}

func input(change func(*Input)) Input {
	in := Input{
		Networks: []spec.Network{{Name: "Smart Home", VLAN: 30}, {Name: "Management", VLAN: 1}, {Name: "Home", VLAN: 10}},
		Snapshot: &snapshot.Snapshot{Networks: []snapshot.Network{
			network("Management", 1), network("Home", 10), network("Smart Home", 30), network("Guest", 50),
		}},
		Host:   checker,
		Native: "Management",
		Prefix: "fwcheck-vlan",
	}
	if change != nil {
		change(&in)
	}
	return in
}

func TestBuild(t *testing.T) {
	s, problems := Build(input(nil))
	if problems != nil {
		t.Fatalf("problems: %v", problems)
	}
	if s.Parent != "eth0" || s.Prefix != "fwcheck-vlan" || s.Native != "Management" || s.NativeVLAN != 1 ||
		s.NativeSubnet != netip.MustParsePrefix("10.0.1.0/24") || s.NativeGateway != netip.MustParseAddr("10.0.1.1") {
		t.Errorf("setup = %+v", s)
	}
	want := []struct {
		network, name, dev, addr, gw, mac string
		vlan                              int
		native                            bool
	}{
		{"Management", "fwcheck-vlan1", "fwc1", "10.0.1.5/24", "10.0.1.1", "02:12:34:56:00:01", 1, true},
		{"Home", "fwcheck-vlan10", "fwc10", "10.0.10.5/24", "10.0.10.1", "02:12:34:56:00:0a", 10, false},
		{"Smart Home", "fwcheck-vlan30", "fwc30", "10.0.30.5/24", "10.0.30.1", "02:12:34:56:00:1e", 30, false},
	}
	if len(s.Namespaces) != len(want) {
		t.Fatalf("got %d namespaces, want %d (only the networks of the desired state, ordered by VLAN)", len(s.Namespaces), len(want))
	}
	for i, w := range want {
		n := s.Namespaces[i]
		if n.Network != w.network || n.Name != w.name || n.Dev != w.dev || n.Addr.String() != w.addr ||
			n.Gateway.String() != w.gw || n.MAC.String() != w.mac || n.VLAN != w.vlan || n.Native != w.native ||
			n.DHCP != ".100-.254" || len(n.Notes) != 0 {
			t.Errorf("namespace %d = %+v, want %+v", i, n, w)
		}
	}
}

func TestBuildAddress(t *testing.T) {
	home := func(change func(*snapshot.Network)) func(*Input) {
		return func(in *Input) {
			in.Networks = []spec.Network{{Name: "Home", VLAN: 10}}
			change(&in.Snapshot.Networks[1])
		}
	}
	tests := []struct {
		name     string
		change   func(*Input)
		wantAddr string
		wantGw   string
		wantDHCP string
		wantNote string
	}{
		{
			name:     ".5 is free",
			change:   home(func(*snapshot.Network) {}),
			wantAddr: "10.0.10.5/24", wantGw: "10.0.10.1", wantDHCP: ".100-.254",
		},
		{
			name: ".5 is in the DHCP range",
			change: home(func(n *snapshot.Network) {
				n.IPv4.DHCP.IPAddressRange = &snapshot.IPRange{Start: "10.0.10.2", Stop: "10.0.10.200"}
			}),
			wantAddr: "10.0.10.201/24", wantGw: "10.0.10.1", wantDHCP: ".2-.200", wantNote: ".5 is in the DHCP range, took .201",
		},
		{
			name: ".5 is used by a client",
			change: func(in *Input) {
				home(func(*snapshot.Network) {})(in)
				in.Snapshot.Clients = []snapshot.Client{
					{Name: "Printer", IPAddress: "10.0.10.5"},
					{MACAddress: "02:00:00:00:00:06", IPAddress: "10.0.10.6"},
					{Name: "elsewhere", IPAddress: "10.0.30.7"},
				}
			},
			wantAddr: "10.0.10.7/24", wantGw: "10.0.10.1", wantDHCP: ".100-.254", wantNote: ".5 is used by the client Printer, took .7",
		},
		{
			name: ".5 is the address of the checker itself",
			change: func(in *Input) {
				home(func(*snapshot.Network) {})(in)
				in.Host.Addrs = []netip.Prefix{netip.MustParsePrefix("10.0.10.5/24")}
			},
			wantAddr: "10.0.10.6/24", wantGw: "10.0.10.1", wantDHCP: ".100-.254", wantNote: ".5 is the address of eth0, took .6",
		},
		{
			name:     "no DHCP",
			change:   home(func(n *snapshot.Network) { n.IPv4.DHCP = nil }),
			wantAddr: "10.0.10.5/24", wantGw: "10.0.10.1", wantDHCP: "none",
		},
		{
			name: "DHCP hands out another gateway",
			change: home(func(n *snapshot.Network) {
				n.IPv4.DHCP.GatewayIPAddressOverride = "10.0.10.254"
				n.IPv4.DHCP.IPAddressRange = &snapshot.IPRange{Start: "10.0.10.100", Stop: "10.0.10.200"}
			}),
			wantAddr: "10.0.10.5/24", wantGw: "10.0.10.254", wantDHCP: ".100-.200",
			wantNote: "DHCP hands out 10.0.10.254 as gateway, not the UniFi gateway 10.0.10.1: so does the checker",
		},
		{
			name: "a DHCP range across a /16 is written in full",
			change: home(func(n *snapshot.Network) {
				n.IPv4.PrefixLength = 16
				n.IPv4.DHCP.IPAddressRange = &snapshot.IPRange{Start: "10.0.10.100", Stop: "10.0.11.254"}
			}),
			wantAddr: "10.0.0.5/16", wantGw: "10.0.10.1", wantDHCP: "10.0.10.100-10.0.11.254",
		},
		{
			name: "a subnet smaller than .5 starts at its first address",
			change: home(func(n *snapshot.Network) {
				n.IPv4.PrefixLength = 30
				n.IPv4.DHCP = nil
			}),
			wantAddr: "10.0.10.2/30", wantGw: "10.0.10.1", wantDHCP: "none", wantNote: ".1 is the gateway, took .2",
		},
		{
			name:     "auto scale",
			change:   home(func(n *snapshot.Network) { n.IPv4.AutoScaleEnabled = true }),
			wantAddr: "10.0.10.5/24", wantGw: "10.0.10.1", wantDHCP: ".100-.254",
			wantNote: "UniFi may grow this subnet (auto scale): run fwcheck netns again when it changes",
		},
		{
			name:     "a disabled network",
			change:   home(func(n *snapshot.Network) { n.Enabled = false }),
			wantAddr: "10.0.10.5/24", wantGw: "10.0.10.1", wantDHCP: ".100-.254",
			wantNote: "the network is disabled in UniFi",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, problems := Build(input(tt.change))
			if problems != nil {
				t.Fatalf("problems: %v", problems)
			}
			n := s.Namespaces[0]
			if n.Addr.String() != tt.wantAddr || n.Gateway.String() != tt.wantGw || n.DHCP != tt.wantDHCP {
				t.Errorf("got %s via %s, DHCP %s; want %s via %s, DHCP %s", n.Addr, n.Gateway, n.DHCP, tt.wantAddr, tt.wantGw, tt.wantDHCP)
			}
			if got := strings.Join(n.Notes, "; "); got != tt.wantNote {
				t.Errorf("notes = %q, want %q", got, tt.wantNote)
			}
		})
	}
}

func TestBuildProblems(t *testing.T) {
	home := func(change func(*snapshot.Network)) func(*Input) {
		return func(in *Input) { change(&in.Snapshot.Networks[1]) }
	}
	tests := []struct {
		name   string
		change func(*Input)
		want   string
	}{
		{
			name:   "an older snapshot without details",
			change: home(func(n *snapshot.Network) { n.IPv4 = nil }),
			want:   "Home (VLAN 10): the snapshot has no IPv4 configuration: export again with this fwcheck; if it is still missing, your UniFi Network does not provide it",
		},
		{
			name:   "a network not managed by the gateway",
			change: home(func(n *snapshot.Network) { n.IPv4, n.Management = nil, "UNMANAGED" }),
			want:   "Home (VLAN 10): not managed by the UniFi gateway (UNMANAGED), so the snapshot has no subnet",
		},
		{
			name:   "a VLAN the snapshot does not have",
			change: func(in *Input) { in.Networks = append(in.Networks, spec.Network{Name: "Lab", VLAN: 99}) },
			want:   "Lab (VLAN 99): no network with this VLAN in the snapshot",
		},
		{
			name:   "DHCP relayed elsewhere",
			change: home(func(n *snapshot.Network) { n.IPv4.DHCP.Mode = "RELAY" }),
			want:   "Home (VLAN 10): DHCP mode RELAY: fwcheck cannot tell which addresses DHCP hands out",
		},
		{
			name:   "DHCP without a range",
			change: home(func(n *snapshot.Network) { n.IPv4.DHCP.IPAddressRange = nil }),
			want:   "Home (VLAN 10): DHCP is on, but the snapshot has no DHCP range",
		},
		{
			name: "a DHCP range outside the subnet",
			change: home(func(n *snapshot.Network) {
				n.IPv4.DHCP.IPAddressRange = &snapshot.IPRange{Start: "10.0.11.100", Stop: "10.0.11.254"}
			}),
			want: "Home (VLAN 10): DHCP range 10.0.11.100-10.0.11.254 is not a range in 10.0.10.0/24",
		},
		{
			name:   "a gateway override outside the subnet",
			change: home(func(n *snapshot.Network) { n.IPv4.DHCP.GatewayIPAddressOverride = "192.0.2.1" }),
			want:   `Home (VLAN 10): DHCP gateway override "192.0.2.1" is not an address in 10.0.10.0/24`,
		},
		{
			name:   "a gateway address that is no IPv4 address",
			change: home(func(n *snapshot.Network) { n.IPv4.HostIPAddress = "fe80::1" }),
			want:   `Home (VLAN 10): gateway address "fe80::1" is not an IPv4 address`,
		},
		{
			name:   "a prefix length out of range",
			change: home(func(n *snapshot.Network) { n.IPv4.PrefixLength = 31 }),
			want:   "Home (VLAN 10): prefix length 31 is not between 8 and 30",
		},
		{
			name: "no free address",
			change: home(func(n *snapshot.Network) {
				n.IPv4.DHCP.IPAddressRange = &snapshot.IPRange{Start: "10.0.10.2", Stop: "10.0.10.254"}
			}),
			want: "Home (VLAN 10): no free address in 10.0.10.0/24 outside the DHCP range",
		},
		{
			name:   "a native network the snapshot does not have",
			change: func(in *Input) { in.Native = "Office" },
			want:   `the native network "Office" is not in the snapshot`,
		},
		{
			name:   "a native network without subnet",
			change: func(in *Input) { in.Snapshot.Networks[0].IPv4 = nil },
			want:   "Management (VLAN 1), the native network: the snapshot has no IPv4 configuration",
		},
		{
			name:   "an interface without MAC address",
			change: func(in *Input) { in.Host.MAC = nil },
			want:   "eth0 has no Ethernet MAC address",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, problems := Build(input(tt.change))
			if s != nil {
				t.Errorf("setup = %+v, want none when there is a problem", s)
			}
			if !strings.Contains(strings.Join(problems, "\n"), tt.want) {
				t.Errorf("problems = %q, want one with %q", problems, tt.want)
			}
		})
	}
}

func TestNativeCandidates(t *testing.T) {
	snap := input(nil).Snapshot
	snap.Networks = append(snap.Networks, snapshot.Network{Name: "Old", VLANID: 60})
	tests := []struct {
		name  string
		addrs []string
		want  string
	}{
		{name: "one address in one network", addrs: []string{"10.0.1.100/24"}, want: "Management"},
		{name: "addresses in two networks", addrs: []string{"10.0.10.9/24", "10.0.50.9/24"}, want: "Home,Guest"},
		{name: "an address in no network", addrs: []string{"192.168.1.20/24"}, want: ""},
		{name: "no address", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := Host{Parent: "eth0"}
			for _, a := range tt.addrs {
				h.Addrs = append(h.Addrs, netip.MustParsePrefix(a))
			}
			var names []string
			for _, n := range NativeCandidates(snap, h) {
				names = append(names, n.Name)
			}
			if got := strings.Join(names, ","); got != tt.want {
				t.Errorf("candidates = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSubnet(t *testing.T) {
	if p, ok := Subnet(network("Home", 10)); !ok || p != netip.MustParsePrefix("10.0.10.0/24") {
		t.Errorf("Subnet = %v, %v", p, ok)
	}
	if _, ok := Subnet(snapshot.Network{Name: "Old"}); ok {
		t.Error("a network without IPv4 configuration has no subnet")
	}
}

func TestBuildDefaultNetwork(t *testing.T) {
	defaultMgmt := func(native string, addr string) func(*Input) {
		return func(in *Input) {
			in.Snapshot.Networks[0].Default = true // Management, VLAN 1
			in.Native = native
			in.Host.Addrs = []netip.Prefix{netip.MustParsePrefix(addr)}
		}
	}
	t.Run("the default network is native: joined", func(t *testing.T) {
		s, problems := Build(input(defaultMgmt("Management", "10.0.1.100/24")))
		if problems != nil {
			t.Fatal(problems)
		}
		if len(s.Left) != 0 || len(s.Namespaces) != 3 || !s.Namespaces[0].Native {
			t.Errorf("namespaces %+v, left %+v; want Management as the native one", s.Namespaces, s.Left)
		}
	})
	t.Run("another network is native: the default network is left out", func(t *testing.T) {
		s, problems := Build(input(defaultMgmt("Home", "10.0.10.100/24")))
		if problems != nil {
			t.Fatal(problems)
		}
		if len(s.Left) != 1 || s.Left[0] != (Left{Network: "Management", VLAN: 1, Why: leftDefault}) {
			t.Errorf("left = %+v, want Management", s.Left)
		}
		for _, n := range s.Namespaces {
			if n.VLAN == 1 {
				t.Errorf("namespace for VLAN 1: %+v", n)
			}
		}
		if len(s.Namespaces) != 2 || !s.Namespaces[0].Native || s.Namespaces[0].Network != "Home" {
			t.Errorf("namespaces = %+v, want Home (native) and Smart Home", s.Namespaces)
		}

		var sum, script bytes.Buffer
		if err := WriteSummary(&sum, s, source, "eth0 has 10.0.10.100/24 in it"); err != nil {
			t.Fatal(err)
		}
		if err := WriteScript(&script, s, source); err != nil {
			t.Fatal(err)
		}
		want := "Not joined; fwcheck run skips the tests from and to these networks:\n     1  Management: " + leftDefault
		if !strings.Contains(sum.String(), want) {
			t.Errorf("summary lacks %q:\n%s", want, sum.String())
		}
		if !strings.Contains(script.String(), "#   not joined: VLAN 1 Management: "+leftDefault) ||
			strings.Contains(heredoc(t, script.String(), "FWCHECK_NETNS"), "10.0.1.5") {
			t.Errorf("script must name VLAN 1 as not joined and set up no namespace for it:\n%s", script.String())
		}
	})
}
