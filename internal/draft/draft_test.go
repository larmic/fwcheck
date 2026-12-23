package draft

import (
	"bytes"
	"encoding/json"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/larmic/fwcheck/internal/plan"
	"github.com/larmic/fwcheck/internal/snapshot"
	"github.com/larmic/fwcheck/internal/spec"
	"github.com/larmic/fwcheck/internal/specfile"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// render writes the draft of s and checks that fwcheck validate accepts it and fwcheck plan
// finds no conflict in it: a draft must always be a usable desired state.
func render(t *testing.T, s *snapshot.Snapshot) string {
	t.Helper()
	var buf bytes.Buffer
	if err := specfile.Write(&buf, Build(s)); err != nil {
		t.Fatal(err)
	}
	read, problems := specfile.Read(buf.Bytes())
	if problems == nil {
		problems = spec.Validate(read)
	}
	for _, p := range problems {
		t.Errorf("draft does not validate: %s\n%s", p, buf.String())
	}
	if problems == nil {
		for _, c := range plan.Build(read).Conflicts {
			t.Errorf("draft has a conflict: %+v\n%s", c, buf.String())
		}
	}
	return buf.String()
}

// TestGolden derives the draft of the example network (the one on the design board) and
// compares it with testdata/example.draft.yaml. Run with -update after an intended change
// and review the diff.
func TestGolden(t *testing.T) {
	s, err := snapshot.Read(filepath.Join("testdata", "example"))
	if err != nil {
		t.Fatal(err)
	}
	got := render(t, s)

	golden := filepath.Join("testdata", "example.draft.yaml")
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := fs.ReadFile(os.DirFS("testdata"), "example.draft.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("draft differs from %s (run go test ./internal/draft -update and review the diff):\n%s", golden, got)
	}
}

// base is a site with two zones of one network each plus gateway and internet, where every
// zone pair has its catch-all system rule: Internal may go anywhere, IoT only to the internet.
func base() *snapshot.Snapshot {
	s := &snapshot.Snapshot{
		Dir: "test",
		Zones: []snapshot.Zone{
			{ID: "z-int", Name: "Internal"},
			{ID: "z-iot", Name: "IoT"},
			{ID: "z-gw", Name: "Gateway"},
			{ID: "z-ext", Name: "External"},
		},
		Networks: []snapshot.Network{
			{ID: "n-home", Name: "Home", Enabled: true, VLANID: 10, ZoneID: "z-int", IPv4: &snapshot.IPv4Config{HostIPAddress: "192.168.10.1", PrefixLength: 24}},
			{ID: "n-iot", Name: "Smart Home", Enabled: true, VLANID: 30, ZoneID: "z-iot", IPv4: &snapshot.IPv4Config{HostIPAddress: "192.168.30.1", PrefixLength: 24}},
		},
		Clients: []snapshot.Client{
			{Name: "NAS", IPAddress: "192.168.10.20", MACAddress: "aa:aa:aa:aa:aa:01"},
			{Name: "Home Assistant", IPAddress: "192.168.30.5", MACAddress: "aa:aa:aa:aa:aa:02"},
			{Name: "nas", IPAddress: "192.168.10.21"},
			{Name: "", IPAddress: "192.168.10.22"},
		},
		Lists: []snapshot.TrafficMatchingList{
			{ID: "l-ports", Name: "Ports", Items: items(`{"type":"PORT_NUMBER_RANGE","start":1,"stop":9}`)},
			{ID: "l-empty", Name: "Empty"},
		},
	}
	for _, p := range [][3]string{
		{"z-int", "z-iot", "ALLOW"},
		{"z-int", "z-gw", "ALLOW"},
		{"z-int", "z-ext", "ALLOW"},
		{"z-iot", "z-int", "BLOCK"},
		{"z-iot", "z-gw", "BLOCK"},
		{"z-iot", "z-ext", "ALLOW"},
	} {
		s.Policies = append(s.Policies, snapshot.Policy{
			Name: "All Traffic", Enabled: true, Index: 2147483647, Action: snapshot.Action{Type: p[2]},
			Source: snapshot.Endpoint{ZoneID: p[0]}, Destination: snapshot.Endpoint{ZoneID: p[1]},
			IPProtocolScope: snapshot.Scope{IPVersion: "IPV4_AND_IPV6"},
			Metadata:        snapshot.Metadata{Origin: snapshot.OriginSystem},
		})
	}
	// as UniFi does for an allowed zone pair: the answers may come back
	s.Policies = append(s.Policies, returnTraffic("z-iot", "z-int"))
	return s
}

func returnTraffic(src, dst string) snapshot.Policy {
	return snapshot.Policy{
		ID: "return-" + src + "-" + dst, Name: "Allow Return Traffic", Enabled: true, Index: 30002, Action: snapshot.Action{Type: "ALLOW"},
		Source: snapshot.Endpoint{ZoneID: src}, Destination: snapshot.Endpoint{ZoneID: dst},
		IPProtocolScope:       snapshot.Scope{IPVersion: "IPV4_AND_IPV6"},
		ConnectionStateFilter: []string{"ESTABLISHED", "RELATED"},
		Metadata:              snapshot.Metadata{Origin: snapshot.OriginSystem},
	}
}

func items(raw ...string) []snapshot.Item {
	out := make([]snapshot.Item, len(raw))
	for i, r := range raw {
		if err := json.Unmarshal([]byte(r), &out[i]); err != nil {
			panic(err)
		}
	}
	return out
}

func filter(raw string) *snapshot.TrafficFilter {
	var f snapshot.TrafficFilter
	if err := json.Unmarshal([]byte(raw), &f); err != nil {
		panic(err)
	}
	return &f
}

func tcp() *snapshot.ProtocolFilter {
	return &snapshot.ProtocolFilter{Protocol: &snapshot.Name{Name: "TCP"}}
}

// user returns an enabled user policy from IoT to Internal, which blocks by default.
func user(action string, src, dst *snapshot.TrafficFilter, proto *snapshot.ProtocolFilter) snapshot.Policy {
	return snapshot.Policy{
		Name: "rule", Enabled: true, Index: 10000, Action: snapshot.Action{Type: action},
		Source:          snapshot.Endpoint{ZoneID: "z-iot", TrafficFilter: src},
		Destination:     snapshot.Endpoint{ZoneID: "z-int", TrafficFilter: dst},
		IPProtocolScope: snapshot.Scope{IPVersion: "IPV4_AND_IPV6", ProtocolFilter: proto},
		Metadata:        snapshot.Metadata{Origin: snapshot.OriginUser},
	}
}

const nasIP = `{"ipAddressFilter":{"items":[{"type":"IP_ADDRESS","value":"192.168.10.20"}]}}`

func TestPolicies(t *testing.T) {
	tests := []struct {
		name   string
		policy func(*snapshot.Policy)
		want   []string // in the rendered draft
		absent []string
	}{
		{
			name: "network to device on ports",
			policy: func(p *snapshot.Policy) {
				*p = user("ALLOW", filter(`{"networkFilter":{"networkIds":["n-iot"]}}`), filter(`{"ipAddressFilter":{"items":[{"type":"IP_ADDRESS","value":"192.168.10.20/32"}]},"portFilter":{"items":[{"type":"PORT_NUMBER","value":445},{"type":"PORT_NUMBER","value":139},{"type":"PORT_NUMBER","value":445}]}}`), tcp())
			},
			want:   []string{"from: Smart Home, to: nas, ports: [tcp/139, tcp/445], allow: true", ` nas: 192.168.10.20`, `# policy "rule"`},
			absent: []string{"why:"}, // no description, no why
		},
		{
			name: "ports without protocol are tested on tcp and udp",
			policy: func(p *snapshot.Policy) {
				*p = user("ALLOW", nil, filter(`{"portFilter":{"items":[{"type":"PORT_NUMBER","value":53}]}}`), nil)
			},
			want: []string{"to: zone:Internal, ports: [tcp/53, udp/53], allow: true"},
		},
		{
			name: "destination network",
			policy: func(p *snapshot.Policy) {
				*p = user("ALLOW", nil, filter(`{"networkFilter":{"networkIds":["n-home"]}}`), nil)
			},
			want: []string{"to: Home, allow: true"},
		},
		{
			name: "source device by MAC: tests the rest of the zone",
			policy: func(p *snapshot.Policy) {
				*p = user("ALLOW", filter(`{"macAddressFilter":{"macAddresses":["AA:AA:AA:AA:AA:02"]}}`), filter(nasIP), tcp())
			},
			want: []string{
				"from: home-assistant, to: nas, allow: true", `# policy "rule", not testable: the checker cannot send as home-assistant`,
				"from: zone:IoT, to: nas, allow: false } # only home-assistant is allowed, policy \"rule\"",
				" home-assistant: aa:aa:aa:aa:aa:02",
			},
			absent: []string{"Not tested"},
		},
		{
			name: "source device by IP without destination filter: zone line covers the rest",
			policy: func(p *snapshot.Policy) {
				*p = user("ALLOW", filter(`{"ipAddressFilter":{"items":[{"type":"IP_ADDRESS","value":"192.168.30.99"}]}}`), nil, nil)
			},
			want:   []string{"from: host-192-168-30-99, to: zone:Internal, allow: true", "not testable"},
			absent: []string{"is allowed"},
		},
		{
			name: "unknown MAC is shown as is",
			policy: func(p *snapshot.Policy) {
				*p = user("ALLOW", filter(`{"macAddressFilter":{"macAddresses":["bb:bb:bb:bb:bb:bb"]}}`), filter(nasIP), nil)
			},
			want: []string{"only host-bb-bb-bb-bb-bb-bb is allowed", " host-bb-bb-bb-bb-bb-bb: bb:bb:bb:bb:bb:bb # TODO: name it"},
		},
		{
			name: "named client of an IP source",
			policy: func(p *snapshot.Policy) {
				*p = user("ALLOW", filter(`{"ipAddressFilter":{"items":[{"type":"IP_ADDRESS","value":"192.168.30.5"}]}}`), filter(nasIP), nil)
			},
			want: []string{"only home-assistant is allowed"},
		},
		{
			name: "same slug gets a suffix, unnamed client a host name",
			policy: func(p *snapshot.Policy) {
				*p = user("ALLOW", nil, filter(`{"ipAddressFilter":{"items":[{"type":"IP_ADDRESS","value":"192.168.10.20"},{"type":"IP_ADDRESS","value":"192.168.10.21"},{"type":"IP_ADDRESS","value":"192.168.10.22"}]}}`), nil)
			},
			want: []string{"to: [nas, nas-2, host-192-168-10-22]", "no UniFi client has this address"},
		},
		{
			name: "why comes from the description",
			policy: func(p *snapshot.Policy) {
				p.Description = "  backups\n to the NAS "
				p.Destination.TrafficFilter = filter(nasIP)
			},
			want: []string{"to: nas, allow: true, why: backups to the NAS }"},
		},
		{
			name: "device rule and its counterpart share the description",
			policy: func(p *snapshot.Policy) {
				*p = user("ALLOW", filter(`{"macAddressFilter":{"macAddresses":["aa:aa:aa:aa:aa:02"]}}`), filter(nasIP), nil)
				p.Description = "backups"
			},
			want: []string{"from: home-assistant, to: nas, allow: true, why: backups }", "from: zone:IoT, to: nas, allow: false, why: backups }"},
		},
		{
			name: "one client by MAC and by IP is one device",
			policy: func(p *snapshot.Policy) {
				*p = user("ALLOW", filter(`{"macAddressFilter":{"macAddresses":["aa:aa:aa:aa:aa:01"]}}`), filter(`{"ipAddressFilter":{"items":[{"type":"IP_ADDRESS","value":"192.168.10.20"}]}}`), nil)
			},
			want: []string{" nas: [aa:aa:aa:aa:aa:01, 192.168.10.20]", "from: nas, to: nas"},
		},
		{
			name: "not tested with description",
			policy: func(p *snapshot.Policy) {
				p.IPProtocolScope.ProtocolFilter = &snapshot.ProtocolFilter{Protocol: &snapshot.Name{Name: "ICMP"}}
				p.Description = "ping the printer"
			},
			want: []string{`policy "rule" (protocol ICMP), why: ping the printer`},
		},
		{
			name: "system rules that deviate get no comment",
			policy: func(p *snapshot.Policy) {
				p.Metadata.Origin = snapshot.OriginSystem
				p.Name = "Allow DNS"
				p.Destination.TrafficFilter = filter(`{"portFilter":{"items":[{"type":"PORT_NUMBER","value":53}]}}`)
			},
			want:   []string{"to: zone:Internal, ports: [tcp/53, udp/53], allow: true }"},
			absent: []string{`system rule "Allow DNS"`},
		},
		{
			name:   "IPv6 only: a line for IPv6, more specific than the zone line",
			policy: func(p *snapshot.Policy) { p.IPProtocolScope.IPVersion = "IPV6" },
			want:   []string{"{ from: zone:IoT, to: zone:Internal, allow: true, ip: 6 }"},
			absent: []string{"Not tested"},
		},
		{
			name:   "IPv4 only",
			policy: func(p *snapshot.Policy) { p.IPProtocolScope.IPVersion = "IPV4" },
			want:   []string{"{ from: zone:IoT, to: zone:Internal, allow: true, ip: 4 }"},
		},
		{name: "ICMP", policy: func(p *snapshot.Policy) {
			p.IPProtocolScope.ProtocolFilter = &snapshot.ProtocolFilter{Protocol: &snapshot.Name{Name: "ICMP"}}
		}, want: []string{"(protocol ICMP)"}},
		{name: "all protocols except", policy: func(p *snapshot.Policy) {
			p.IPProtocolScope.ProtocolFilter = &snapshot.ProtocolFilter{MatchOpposite: true}
		}, want: []string{"(all protocols except some)"}},
		{name: "empty protocol filter", policy: func(p *snapshot.Policy) { p.IPProtocolScope.ProtocolFilter = &snapshot.ProtocolFilter{} }, want: []string{"(protocol unknown)"}},
		{name: "udp", policy: func(p *snapshot.Policy) {
			p.IPProtocolScope.ProtocolFilter = &snapshot.ProtocolFilter{Protocol: &snapshot.Name{Name: "UDP"}}
			p.Destination.TrafficFilter = filter(`{"portFilter":{"items":[{"type":"PORT_NUMBER","value":5353}]}}`)
		}, want: []string{"ports: [udp/5353]"}},
		{name: "unknown source filter", policy: func(p *snapshot.Policy) { p.Source.TrafficFilter = filter(`{"regionFilter":{}}`) }, want: []string{"(source filter regionFilter)"}},
		{name: "source port", policy: func(p *snapshot.Policy) { p.Source.TrafficFilter = filter(`{"portFilter":{"items":[]}}`) }, want: []string{"(source port)"}},
		{name: "combined source filters", policy: func(p *snapshot.Policy) {
			p.Source.TrafficFilter = filter(`{"networkFilter":{},"macAddressFilter":{}}`)
		}, want: []string{"(combined source filters)"}},
		{name: "all networks except", policy: func(p *snapshot.Policy) { p.Source.TrafficFilter = filter(`{"networkFilter":{"matchOpposite":true}}`) }, want: []string{"(source all networks except some)"}},
		{name: "unknown network", policy: func(p *snapshot.Policy) {
			p.Destination.TrafficFilter = filter(`{"networkFilter":{"networkIds":["gone"]}}`)
		}, want: []string{"(destination unknown network gone)"}},
		{name: "source subnet", policy: func(p *snapshot.Policy) {
			p.Source.TrafficFilter = filter(`{"ipAddressFilter":{"items":[{"type":"IP_ADDRESS","value":"198.51.100.0/24"}]}}`)
		}, want: []string{"(source subnet 198.51.100.0/24)"}},
		{name: "a source subnet that is a network", policy: func(p *snapshot.Policy) {
			*p = user("BLOCK", filter(`{"ipAddressFilter":{"items":[{"type":"SUBNET","value":"192.168.30.0/24"}]}}`), nil, nil)
			p.Source.ZoneID, p.Destination.ZoneID = "z-int", "z-iot"
			p.Source.TrafficFilter = filter(`{"ipAddressFilter":{"items":[{"type":"SUBNET","value":"192.168.10.0/24"}]}}`)
			p.Metadata.Origin, p.Name = snapshot.OriginSystem, "Isolated Networks"
		}, want: []string{`# system rule "Isolated Networks"`, "{ from: Home, to: zone:IoT, allow: false }"}, absent: []string{"Not tested"}},
		{name: "a destination subnet that is a network", policy: func(p *snapshot.Policy) {
			p.Destination.TrafficFilter = filter(`{"ipAddressFilter":{"items":[{"type":"SUBNET","value":"192.168.10.0/24"}]}}`)
		}, want: []string{`# policy "rule"`, "{ from: zone:IoT, to: Home, allow: true }"}, absent: []string{"Not tested"}},
		{name: "a subnet that is no network", policy: func(p *snapshot.Policy) {
			p.Source.TrafficFilter = filter(`{"ipAddressFilter":{"items":[{"type":"SUBNET","value":"192.168.30.0/24"},{"type":"SUBNET","value":"198.51.100.0/24"}]}}`)
		}, want: []string{"(source subnet 192.168.30.0/24)"}},
		{name: "a subnet that is part of a network", policy: func(p *snapshot.Policy) {
			p.Destination.TrafficFilter = filter(`{"ipAddressFilter":{"items":[{"type":"SUBNET","value":"192.168.10.0/25"}]}}`)
		}, want: []string{"(destination subnet 192.168.10.0/25)"}},
		{name: "a subnet that is no prefix", policy: func(p *snapshot.Policy) {
			p.Destination.TrafficFilter = filter(`{"ipAddressFilter":{"items":[{"type":"SUBNET","value":"192.168.10.7/24"}]}}`)
		}, want: []string{"(destination subnet 192.168.10.7/24)"}},
		{name: "unknown destination filter", policy: func(p *snapshot.Policy) { p.Destination.TrafficFilter = filter(`{"appFilter":{}}`) }, want: []string{"(destination filter appFilter)"}},
		{name: "destination MAC", policy: func(p *snapshot.Policy) { p.Destination.TrafficFilter = filter(`{"macAddressFilter":{}}`) }, want: []string{"(destination MAC address)"}},
		{name: "combined destination filters", policy: func(p *snapshot.Policy) {
			p.Destination.TrafficFilter = filter(`{"networkFilter":{},"ipAddressFilter":{}}`)
		}, want: []string{"(combined destination filters)"}},
		{name: "all addresses except", policy: func(p *snapshot.Policy) {
			p.Destination.TrafficFilter = filter(`{"ipAddressFilter":{"matchOpposite":true}}`)
		}, want: []string{"(destination all addresses except some)"}},
		{name: "address range", policy: func(p *snapshot.Policy) {
			p.Destination.TrafficFilter = filter(`{"ipAddressFilter":{"items":[{"type":"IP_ADDRESS_RANGE","start":"1","stop":"2"}]}}`)
		}, want: []string{"(destination address type IP_ADDRESS_RANGE)"}},
		{name: "empty address list", policy: func(p *snapshot.Policy) {
			p.Destination.TrafficFilter = filter(`{"ipAddressFilter":{"trafficMatchingListId":"l-empty"}}`)
		}, want: []string{"(destination empty address list)"}},
		{name: "unknown list", policy: func(p *snapshot.Policy) {
			p.Destination.TrafficFilter = filter(`{"ipAddressFilter":{"trafficMatchingListId":"gone"}}`)
		}, want: []string{"(destination unknown list gone)"}},
		{name: "port range", policy: func(p *snapshot.Policy) {
			p.Destination.TrafficFilter = filter(`{"portFilter":{"trafficMatchingListId":"l-ports"}}`)
		}, want: []string{"(port type PORT_NUMBER_RANGE)"}},
		{name: "empty port list", policy: func(p *snapshot.Policy) {
			p.Destination.TrafficFilter = filter(`{"portFilter":{"trafficMatchingListId":"l-empty"}}`)
		}, want: []string{"(empty port list)"}},
		{name: "unknown port list", policy: func(p *snapshot.Policy) {
			p.Destination.TrafficFilter = filter(`{"portFilter":{"trafficMatchingListId":"gone"}}`)
		}, want: []string{"(unknown list gone)"}},
		{name: "all ports except", policy: func(p *snapshot.Policy) {
			p.Destination.TrafficFilter = filter(`{"portFilter":{"matchOpposite":true}}`)
		}, want: []string{"(all ports except some)"}},
		{name: "return traffic only is ignored", policy: func(p *snapshot.Policy) { p.ConnectionStateFilter = []string{"ESTABLISHED"} }, absent: []string{`"rule"`}},
		{name: "new connections are tested", policy: func(p *snapshot.Policy) {
			p.ConnectionStateFilter = []string{"NEW", "INVALID"}
			p.Destination.TrafficFilter = filter(nasIP)
		}, want: []string{"to: nas, allow: true"}},
		{name: "derived policies are ignored", policy: func(p *snapshot.Policy) {
			p.Metadata.Origin = snapshot.OriginDerived
			p.Destination.TrafficFilter = filter(nasIP)
		}, absent: []string{"nas"}},
		{name: "system rule without effect is ignored", policy: func(p *snapshot.Policy) {
			p.Metadata.Origin = snapshot.OriginSystem
			p.Action.Type = "BLOCK"
			p.Destination.TrafficFilter = filter(nasIP)
		}, absent: []string{"nas"}},
		{name: "user catch-all overrides the zone default", policy: func(_ *snapshot.Policy) {}, want: []string{"from: zone:IoT, to: zone:Internal, allow: true", `# policy "rule", zone default: block`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := base()
			p := user("ALLOW", nil, nil, nil)
			tt.policy(&p)
			s.Policies = append(s.Policies, p)
			got := spaces.ReplaceAllString(render(t, s), " ") // layout is checked by TestGolden
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("draft does not contain %q:\n%s", w, got)
				}
			}
			for _, a := range tt.absent {
				if strings.Contains(got, a) {
					t.Errorf("draft contains %q:\n%s", a, got)
				}
			}
		})
	}
}

var spaces = regexp.MustCompile(`\s+`) // also joins the why line of an entry

func TestPoliciesOutsideTestedPairs(t *testing.T) {
	s := base()
	s.Zones = append(s.Zones, snapshot.Zone{ID: "z-vpn", Name: "Vpn"})
	s.Networks = append(s.Networks, snapshot.Network{ID: "n-off", Name: "Off", VLANID: 9, ZoneID: "z-vpn"})
	add := func(src, dst, name, origin string) {
		s.Policies = append(s.Policies, snapshot.Policy{
			Name: name, Enabled: true, Action: snapshot.Action{Type: "BLOCK"},
			Source: snapshot.Endpoint{ZoneID: src}, Destination: snapshot.Endpoint{ZoneID: dst},
			Metadata: snapshot.Metadata{Origin: origin},
		})
	}
	add("z-ext", "z-int", "Blocklist", snapshot.OriginUser)
	s.Policies[len(s.Policies)-1].Description = "known bad addresses"
	add("z-ext", "z-int", "Block Invalid Traffic", snapshot.OriginSystem)
	add("z-gw", "z-iot", "From gateway", snapshot.OriginUser)
	add("z-vpn", "z-int", "From VPN", snapshot.OriginUser)
	add("z-int", "z-vpn", "To VPN", snapshot.OriginUser)
	add("z-iot", "z-iot", "Within IoT", snapshot.OriginUser)
	add("gone", "z-int", "Unknown zone", snapshot.OriginUser)

	got := render(t, s)
	for _, w := range []string{
		`internet → Internal: policy "Blocklist" (source is the internet), why: known bad addresses`,
		`gateway → IoT: policy "From gateway" (source is the gateway itself)`,
		`Vpn → Internal: policy "From VPN" (zone Vpn has no network the checker joins)`,
		`Internal → Vpn: policy "To VPN" (zone Vpn has no network the checker joins)`,
		`IoT → IoT: policy "Within IoT" (traffic within one network does not pass the firewall)`,
		`gone → Internal: policy "Unknown zone" (zone gone has no network the checker joins)`,
	} {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q:\n%s", w, got)
		}
	}
	if strings.Contains(got, "Block Invalid Traffic") {
		t.Errorf("system rules of untestable pairs are listed:\n%s", got)
	}
}

func TestPairWithoutCatchAll(t *testing.T) {
	s := base()
	s.Policies = s.Policies[1:] // drop Internal → IoT
	got := render(t, s)
	if !strings.Contains(got, "Internal → IoT: no rule for all traffic found, pair not tested") {
		t.Error(got)
	}
}

func TestZonesAndNetworks(t *testing.T) {
	s := base()
	s.Networks = append(s.Networks,
		snapshot.Network{ID: "n-off", Name: "Off", Enabled: false, VLANID: 5, ZoneID: "z-int"},
		snapshot.Network{ID: "n-lab", Name: "Lab", Enabled: true, VLANID: 2, ZoneID: "z-int"},
		snapshot.Network{ID: "n-lost", Name: "Lost", Enabled: true, VLANID: 3, ZoneID: "gone"},
	)
	got := spaces.ReplaceAllString(render(t, s), " ")
	for _, w := range []string{" Lab: { vlan: 2, zone: Internal }", "to: zone:Internal, allow: false"} {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q:\n%s", w, got)
		}
	}
	for _, a := range []string{"Off", "Lost"} {
		if strings.Contains(got, a) {
			t.Errorf("disabled or zoneless network %q in draft:\n%s", a, got)
		}
	}
	// Internal now has two networks, so traffic between them is expected; there is no rule for it.
	if !strings.Contains(got, "Internal → Internal: no rule for all traffic found") {
		t.Error(got)
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Living Room TV":  "living-room-tv",
		"  NAS (Keller) ": "nas-keller",
		"Küche/Licht":     "küche-licht",
		"192.0.2.10":      "192-0-2-10",
		"---":             "",
		"Pi 5 Server":     "pi-5-server",
	} {
		if got := slug(in); got != want {
			t.Errorf("slug(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestAnswers: a connection needs its answers. A rule of the other direction that blocks them
// before any rule allows them makes the draft expect block, with the rule named.
func TestAnswers(t *testing.T) {
	const restricted = `{"ipAddressFilter":{"items":[{"type":"SUBNET","value":"192.168.0.0/16"},{"type":"SUBNET","value":"10.0.0.0/8"}]}}`
	block := func(id, name string, index int64, src, dst *snapshot.TrafficFilter, states ...string) snapshot.Policy {
		return snapshot.Policy{
			ID: id, Name: name, Enabled: true, Index: index, Action: snapshot.Action{Type: "BLOCK"},
			Source: snapshot.Endpoint{ZoneID: "z-iot", TrafficFilter: src}, Destination: snapshot.Endpoint{ZoneID: "z-int", TrafficFilter: dst},
			IPProtocolScope: snapshot.Scope{IPVersion: "IPV4_AND_IPV6"}, ConnectionStateFilter: states,
			Metadata: snapshot.Metadata{Origin: snapshot.OriginSystem},
		}
	}
	tests := []struct {
		name   string
		change func(*snapshot.Snapshot)
		want   []string
		absent []string
	}{
		{
			name:   "the return traffic rule lets the answers through",
			change: func(*snapshot.Snapshot) {},
			absent: []string{"answers blocked", "matrix allows"},
		},
		{
			name: "a rule before it blocks the answers, like the guest restrictions",
			change: func(s *snapshot.Snapshot) {
				s.Policies = append(s.Policies, block("p-post", "Post-Authorization Restrictions", 30001, nil, filter(restricted)))
			},
			want: []string{
				`# answers blocked by system rule "Post-Authorization Restrictions" (IoT → Internal)`,
				"{ from: zone:Internal, to: Smart Home, allow: false, ip: 4 }",
				`Internal → IoT: UniFi's matrix allows, but system rule "Post-Authorization Restrictions" blocks the answers`,
			},
		},
		{
			name: "a rule for new connections only does not touch the answers",
			change: func(s *snapshot.Snapshot) {
				s.Policies = append(s.Policies, block("p-new", "rule", 30001, nil, filter(restricted), "NEW"))
			},
			absent: []string{"answers blocked"},
		},
		{
			name: "a rule for some ports does not touch the answers",
			change: func(s *snapshot.Snapshot) {
				s.Policies = append(s.Policies, block("p-port", "rule", 30001, nil, filter(`{"portFilter":{"items":[{"type":"PORT_NUMBER","value":53}]}}`)))
			},
			absent: []string{"answers blocked"},
		},
		{
			name: "a rule for a part of the network does not block it as a whole",
			change: func(s *snapshot.Snapshot) {
				s.Policies = append(s.Policies, block("p-part", "rule", 30001, nil, filter(`{"ipAddressFilter":{"items":[{"type":"SUBNET","value":"192.168.10.0/25"}]}}`)))
			},
			absent: []string{"answers blocked"},
		},
		{
			name: "a rule for the source network blocks the answers, like an isolated network",
			change: func(s *snapshot.Snapshot) {
				s.Policies = append(s.Policies, block("p-iso", "Isolated Networks", 30000, filter(`{"ipAddressFilter":{"items":[{"type":"SUBNET","value":"192.168.30.0/24"}]}}`), nil))
			},
			want: []string{
				`# answers blocked by system rule "Isolated Networks" (IoT → Internal)`,
				"{ from: zone:Internal, to: Smart Home, allow: false, ip: 4 }",
			},
		},
		{
			name: "a rule for another source network does not block these answers",
			change: func(s *snapshot.Snapshot) {
				s.Policies = append(s.Policies, block("p-iso", "Isolated Networks", 30000, filter(`{"networkFilter":{"networkIds":["gone"]}}`), nil))
			},
			absent: []string{"answers blocked"},
		},
		{
			name: "an IPv6 or UDP rule does not touch the answers",
			change: func(s *snapshot.Snapshot) {
				v6 := block("p-v6", "rule", 30000, nil, nil)
				v6.IPProtocolScope.IPVersion = "IPV6"
				udp := block("p-udp", "rule", 30001, nil, nil)
				udp.IPProtocolScope.ProtocolFilter = &snapshot.ProtocolFilter{Protocol: &snapshot.Name{Name: "UDP"}}
				s.Policies = append(s.Policies, v6, udp)
			},
			absent: []string{"answers blocked"},
		},
		{
			name: "without the return traffic rule the zone default blocks the answers",
			change: func(s *snapshot.Snapshot) {
				s.Policies = slices.DeleteFunc(s.Policies, func(p snapshot.Policy) bool { return p.Name == "Allow Return Traffic" })
			},
			want: []string{`# answers blocked by system rule "All Traffic" (IoT → Internal)`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := base()
			tt.change(s)
			got := render(t, s)
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("draft lacks %q:\n%s", w, got)
				}
			}
			for _, a := range tt.absent {
				if strings.Contains(got, a) {
					t.Errorf("draft has %q:\n%s", a, got)
				}
			}
		})
	}
}

// TestUnifiDevices: switches and access points become targets with the verdict of their network, so
// their management is tested even where the checker has no namespace in that network.
func TestUnifiDevices(t *testing.T) {
	s := base()
	s.Devices = []snapshot.Device{
		{ID: "d-sw", Name: "Switch Hall", Model: "USW Lite 8", IPAddress: "192.168.10.2", State: "ONLINE", Features: []string{"switching"}},
		{ID: "d-ap", Name: "AP Attic", Model: "U7 Pro", IPAddress: "192.168.10.3", State: "OFFLINE", Features: []string{"accessPoint"}},
		{ID: "d-gw", Name: "Gateway", Model: "UCG Ultra", IPAddress: "192.168.10.1", State: "ONLINE", Features: []string{"switching"}},
		{ID: "d-gw2", Name: "Gateway 2", IPAddress: "203.0.113.9", State: "ONLINE", Features: []string{"gateway"}},
		{ID: "d-far", Name: "Remote", IPAddress: "198.51.100.7", State: "ONLINE"},
		{ID: "d-new", Model: "U6 Lite", State: "ONLINE"},
	}
	// a policy naming the switch by its address: the same device, under its name
	s.Policies = append(s.Policies, user("ALLOW", nil, filter(`{"ipAddressFilter":{"items":[{"type":"IP_ADDRESS","value":"192.168.10.2"}]}}`), tcp()))
	s.Policies[len(s.Policies)-1].Destination.TrafficFilter.Port = &snapshot.ValueFilter{Items: items(`{"type":"PORT_NUMBER","value":161}`)}

	got := render(t, s)
	for _, want := range []string{
		"  switch-hall: 192.168.10.2  # UniFi USW Lite 8\n",
		// the zone line, then the same for the switch
		"  - { from: zone:IoT, to: zone:Internal, allow: false }\n  - { from: zone:IoT, to: switch-hall,   allow: false }                   # UniFi devices in Home, as above\n",
		"to: switch-hall,   ports: [tcp/161], allow: true",
		`UniFi device "AP Attic" was offline at the export, not tested`,
		`UniFi device "Remote": 198.51.100.7 is in no network of the snapshot, not tested (a gateway shows its WAN address here; it is tested as gateway)`,
		`UniFi device "U6 Lite" has no IPv4 address, not tested`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"gateway-2", "  gateway:", "ucg-ultra", "from: zone:Internal, to: switch-hall", "the snapshot has no UniFi devices"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("unexpected %q in\n%s", unwanted, got)
		}
	}
}

// A UniFi device named like a reserved target keeps a name the file accepts.
func TestUnifiDeviceReservedName(t *testing.T) {
	s := base()
	s.Devices = []snapshot.Device{{ID: "d1", Name: "Gateway", IPAddress: "192.168.10.9", State: "ONLINE"}}
	if got := render(t, s); !strings.Contains(got, "  gateway-device: 192.168.10.9") {
		t.Errorf("want gateway-device:\n%s", got)
	}
}

// TestComplement: a policy that allows ports for UDP only, where the pair blocks, leaves TCP on those
// ports blocked; the draft says so, unless another policy allows that protocol there.
func TestComplement(t *testing.T) {
	udp := &snapshot.ProtocolFilter{Protocol: &snapshot.Name{Name: "UDP"}}
	ports := func(numbers ...string) *snapshot.TrafficFilter {
		var it []string
		for _, n := range numbers {
			it = append(it, `{"type":"PORT_NUMBER","value":`+n+`}`)
		}
		return filter(`{"portFilter":{"items":[` + strings.Join(it, ",") + `]}}`)
	}
	s := base()
	services := user("ALLOW", nil, ports("53", "67", "123"), udp)
	services.Name = "Services"
	dnsTCP := user("ALLOW", nil, ports("53"), tcp())
	dnsTCP.Name = "DNS TCP"
	both := user("ALLOW", nil, ports("8080"), &snapshot.ProtocolFilter{Preset: &snapshot.Name{Name: "TCP_UDP"}})
	onlyDNS := user("ALLOW", nil, ports("853"), tcp())
	onlyDNS.Name = "DoT"
	s.Policies = append(s.Policies, services, dnsTCP, both, onlyDNS)
	// in a pair that allows anyway, nothing to add
	allowed := user("ALLOW", nil, ports("5353"), udp)
	allowed.Source.ZoneID, allowed.Destination.ZoneID = "z-int", "z-iot"
	s.Policies = append(s.Policies, allowed)

	got := render(t, s)
	for _, want := range []string{
		"to: zone:Internal, ports: [udp/53, udp/67, udp/123], allow: true }",
		// tcp/53 is allowed by "DNS TCP", so only 67 and 123 are left
		"to: zone:Internal, ports: [tcp/67, tcp/123], allow: false }         # only UDP is allowed, policy \"Services\"",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"[tcp/53, tcp/67", "udp/8080, allow: false", "tcp/5353", "only TCP is allowed, policy \"DNS TCP\"", "udp/853", "udp/161"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("unexpected %q in\n%s", unwanted, got)
		}
	}
}

func TestContentFilterNote(t *testing.T) {
	udp := &snapshot.ProtocolFilter{Protocol: &snapshot.Name{Name: "UDP"}}
	s := base()
	dns := user("ALLOW", nil, filter(`{"portFilter":{"items":[{"type":"PORT_NUMBER","value":53}]}}`), udp)
	dns.Name = "DNS"
	block := user("BLOCK", nil, filter(`{"portFilter":{"items":[{"type":"PORT_NUMBER","value":53}]}}`), udp)
	block.Name = "No DNS"
	block.Source.ZoneID, block.Destination.ZoneID = "z-int", "z-iot"
	s.Policies = append(s.Policies, dns, block)

	got := render(t, s)
	const note = "port 53 fails if content filtering is on for "
	for _, want := range []string{
		// the complement of a UDP-only policy blocks tcp/53, after its own comment
		`# only UDP is allowed, policy "DNS"; ` + note + "Smart Home: the gateway then answers DNS itself",
		// a policy that blocks port 53 itself
		`# policy "No DNS"; ` + note + "Home: the gateway then answers DNS itself",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if n := strings.Count(got, note); n != 2 {
		t.Errorf("%d notes, want 2 (not on lines that allow port 53 or block other ports):\n%s", n, got)
	}
}

func TestIPv6Networks(t *testing.T) {
	s := base()
	s.Networks[0].IPv6 = &snapshot.IPv6Config{InterfaceType: "PREFIX_DELEGATION"}
	got := render(t, s)
	for _, want := range []string{"Home:       { vlan: 10, zone: Internal, ipv6: true }", "Smart Home: { vlan: 30, zone: IoT }"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
}
