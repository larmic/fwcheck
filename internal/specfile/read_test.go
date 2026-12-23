package specfile

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/larmic/fwcheck/internal/spec"
)

func TestReadRoundTrip(t *testing.T) {
	in := &spec.Spec{
		Ports: []string{"tcp/22", "tcp/random"},
		Networks: []spec.Network{
			{Name: "Home", VLAN: 10, Zone: "Internal"},
			{Name: "Smart Home", VLAN: 30, Zone: "IoT", IPv6: true},
		},
		Devices: []spec.Device{
			{Name: "nas", Addresses: []string{"192.0.2.5"}},
			{Name: "speakers", Addresses: []string{"192.0.2.21", "aa:bb:cc:dd:ee:ff"}},
		},
		Expect: []spec.Expectation{
			{From: []string{"zone:Internal"}, To: []string{"zone:IoT"}, Allow: true, Why: `policy "a": it's fine`},
			{From: []string{"Home", "Smart Home"}, To: []string{"nas", "internet"}, Ports: []string{"tcp/445"}, Allow: false, IP: spec.IPv4},
		},
	}
	var buf bytes.Buffer
	if err := Write(&buf, in); err != nil {
		t.Fatal(err)
	}
	out, problems := Read(buf.Bytes())
	if problems != nil {
		t.Fatalf("problems: %v\n%s", problems, buf.String())
	}
	if !slices.Equal(out.Ports, in.Ports) || len(out.Networks) != 2 || len(out.Devices) != 2 || len(out.Expect) != 2 {
		t.Fatalf("unexpected %+v", out)
	}
	if n := out.Networks[0]; n.IPv6 {
		t.Errorf("network = %+v, want without IPv6", n)
	}
	if n := out.Networks[1]; n.Name != "Smart Home" || n.VLAN != 30 || n.Zone != "IoT" || !n.IPv6 || n.Line == 0 {
		t.Errorf("network = %+v", n)
	}
	if d := out.Devices[1]; !slices.Equal(d.Addresses, in.Devices[1].Addresses) || d.Line == 0 {
		t.Errorf("device = %+v", d)
	}
	e := out.Expect[1]
	if !slices.Equal(e.From, in.Expect[1].From) || !slices.Equal(e.To, in.Expect[1].To) ||
		!slices.Equal(e.Ports, []string{"tcp/445"}) || e.Allow || e.IP != spec.IPv4 || e.Line == 0 {
		t.Errorf("expectation = %+v", e)
	}
	if out.Expect[0].Why != in.Expect[0].Why || !out.Expect[0].Allow || out.Expect[0].IP != 0 {
		t.Errorf("why/allow = %q/%v", out.Expect[0].Why, out.Expect[0].Allow)
	}
}

func TestReadDefaultsPorts(t *testing.T) {
	s, problems := Read([]byte("version: 1\nexpect: []\n"))
	if problems != nil {
		t.Fatal(problems)
	}
	if !slices.Equal(s.Ports, spec.DefaultPorts) {
		t.Errorf("Ports = %v", s.Ports)
	}
}

func TestReadProblems(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want string // "line N: message" or just a message for line 0
	}{
		{name: "syntax", yaml: "version: [1\n", want: "invalid YAML"},
		{name: "empty", yaml: "", want: "file is empty"},
		{name: "not a mapping", yaml: "- a\n", want: "line 1: the file must be a mapping"},
		{name: "unknown key", yaml: "version: 1\nexpect: []\nnetwork: {}\n", want: `line 3: unknown key "network"`},
		{name: "missing version", yaml: "expect: []\n", want: `line 1: missing "version"`},
		{name: "wrong version", yaml: "version: 2\nexpect: []\n", want: "line 1: version 2 is not supported"},
		{name: "version not a number", yaml: "version: one\nexpect: []\n", want: `version must be a number, not "one"`},
		{name: "version not a value", yaml: "version: [1]\nexpect: []\n", want: "version must be a single value"},
		{name: "duplicate key", yaml: "version: 1\nversion: 1\nexpect: []\n", want: `line 2: duplicate key "version", first on line 1`},
		{name: "complex key", yaml: "version: 1\nexpect: []\n? [a]\n: b\n", want: "keys must be single values"},
		{name: "ports not a list", yaml: "version: 1\nexpect: []\nports: {a: b}\n", want: "ports must be a list"},
		{name: "ports entry not a value", yaml: "version: 1\nexpect: []\nports: [[a]]\n", want: "ports entries must be a single value"},
		{name: "networks not a mapping", yaml: "version: 1\nexpect: []\nnetworks: []\n", want: "networks must be a mapping"},
		{name: "network not a mapping", yaml: "version: 1\nexpect: []\nnetworks:\n  Home: 10\n", want: `line 4: network "Home" must be a mapping`},
		{name: "network unknown key", yaml: "version: 1\nexpect: []\nnetworks:\n  Home: { vlan: 10, zone: A, vlna: 1 }\n", want: `network "Home": unknown key "vlna"`},
		{name: "network missing zone", yaml: "version: 1\nexpect: []\nnetworks:\n  Home: { vlan: 10 }\n", want: `network "Home": missing "zone"`},
		{name: "network vlan text", yaml: "version: 1\nexpect: []\nnetworks:\n  Home: { vlan: ten, zone: A }\n", want: `vlan must be a number, not "ten"`},
		{name: "devices not a mapping", yaml: "version: 1\nexpect: []\ndevices: [a]\n", want: "devices must be a mapping"},
		{name: "device without address", yaml: "version: 1\nexpect: []\ndevices:\n  nas: []\n", want: `line 4: device "nas" has no address`},
		{name: "device mapping", yaml: "version: 1\nexpect: []\ndevices:\n  nas: {ip: 1}\n", want: `device "nas" must be a list`},
		{name: "expect not a list", yaml: "version: 1\nexpect: {}\n", want: "expect must be a list"},
		{name: "expectation not a mapping", yaml: "version: 1\nexpect: [a]\n", want: "an expectation must be a mapping"},
		{name: "expectation unknown key", yaml: "version: 1\nexpect:\n  - { from: a, to: b, alow: true }\n", want: `line 3: unknown key "alow" (allowed: from, to, ports, allow, ip, why)`},
		{name: "expectation missing allow", yaml: "version: 1\nexpect:\n  - { from: a, to: b }\n", want: `line 3: missing "allow"`},
		{name: "allow not boolean", yaml: "version: 1\nexpect:\n  - { from: a, to: b, allow: yes }\n", want: `allow must be true or false, not "yes"`},
		{name: "allow quoted", yaml: "version: 1\nexpect:\n  - { from: a, to: b, allow: 'true' }\n", want: `allow must be true or false, not "true"`},
		{name: "allow list", yaml: "version: 1\nexpect:\n  - { from: a, to: b, allow: [true] }\n", want: "allow must be a single value"},
		{name: "expectation ports single", yaml: "version: 1\nexpect:\n  - { from: a, to: b, ports: tcp/22, allow: true }\n", want: "ports must be a list"},
		{name: "ip 5", yaml: "version: 1\nexpect:\n  - { from: a, to: b, allow: true, ip: 5 }\n", want: "line 3: ip must be 4 or 6, not 5"},
		{name: "ip text", yaml: "version: 1\nexpect:\n  - { from: a, to: b, allow: true, ip: v6 }\n", want: `ip must be a number, not "v6"`},
		{name: "network ipv6 not boolean", yaml: "version: 1\nexpect: []\nnetworks:\n  Home: { vlan: 10, zone: A, ipv6: on }\n", want: `ipv6 must be true or false, not "on"`},
		{name: "why list", yaml: "version: 1\nexpect:\n  - { from: a, to: b, allow: true, why: [x] }\n", want: "why must be a single value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, problems := Read([]byte(tt.yaml))
			if s != nil {
				t.Errorf("spec returned despite problems")
			}
			var got []string
			for _, p := range problems {
				got = append(got, p.String())
			}
			if !slices.ContainsFunc(got, func(g string) bool { return strings.Contains(g, tt.want) }) {
				t.Errorf("problems %q do not contain %q", got, tt.want)
			}
		})
	}
}
