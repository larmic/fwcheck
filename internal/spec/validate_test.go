package spec

import (
	"slices"
	"strings"
	"testing"
)

func valid() *Spec {
	return &Spec{
		Ports: DefaultPorts,
		Networks: []Network{
			{Name: "Home", VLAN: 10, Zone: "Internal", Line: 3},
			{Name: "Smart Home", VLAN: 30, Zone: "IoT", Line: 4},
		},
		Devices: []Device{
			{Name: "nas", Addresses: []string{"192.0.2.5"}, Line: 6},
			{Name: "ha", Addresses: []string{"aa:bb:cc:dd:ee:ff", "2001:db8::1"}, Line: 7},
		},
		Expect: []Expectation{
			{From: []string{"zone:Internal"}, To: []string{"zone:IoT"}, Allow: true, Line: 9},
			{From: []string{"Smart Home"}, To: []string{"nas", "gateway", "internet"}, Ports: []string{"tcp/445", "udp/53", "tcp/random"}, Allow: false, Line: 10},
			{From: []string{"ha"}, To: []string{"nas"}, Ports: []string{"tcp/445"}, Allow: true, Line: 11},
			{From: []string{"Smart Home"}, To: []string{"nas"}, Allow: false, Line: 12},
		},
	}
}

func TestValidateAcceptsValid(t *testing.T) {
	if problems := Validate(valid()); len(problems) != 0 {
		t.Fatalf("problems: %v", problems)
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Spec)
		want   string
	}{
		{name: "unknown name", change: func(s *Spec) { s.Expect[0].From = []string{"Intern"} }, want: `line 9: from: "Intern" is no network or device`},
		{name: "case typo", change: func(s *Spec) { s.Expect[2].To = []string{"NAS"} }, want: `line 11: to: "NAS" is no network or device (did you mean "nas"?)`},
		{name: "case typo network", change: func(s *Spec) { s.Expect[1].From = []string{"smart home"} }, want: `(did you mean "Smart Home"?)`},
		{name: "unknown zone", change: func(s *Spec) { s.Expect[0].To = []string{"zone:Guest"} }, want: `line 9: to: zone "Guest" has no network`},
		{name: "internet as source", change: func(s *Spec) { s.Expect[0].From = []string{"internet"} }, want: `from: "internet" cannot be a source`},
		{name: "empty from", change: func(s *Spec) { s.Expect[0].From = nil }, want: "line 9: from names nothing"},
		{name: "empty to", change: func(s *Spec) { s.Expect[0].To = nil }, want: "line 9: to names nothing"},
		{name: "bad port", change: func(s *Spec) { s.Expect[1].Ports = []string{"445"} }, want: `line 10: ports: "445" is not like tcp/443`},
		{name: "port range", change: func(s *Spec) { s.Expect[1].Ports = []string{"tcp/70000"} }, want: "port 70000 is not between 1 and 65535"},
		{name: "port zero", change: func(s *Spec) { s.Ports = []string{"udp/0"} }, want: "ports: port 0 is not between"},
		{name: "contradiction", change: func(s *Spec) {
			s.Expect = append(s.Expect, Expectation{From: []string{"zone:Internal"}, To: []string{"zone:IoT"}, Allow: false, Line: 13})
		}, want: "line 13: zone:Internal → zone:IoT contradicts line 9"},
		{name: "contradiction for one IP version", change: func(s *Spec) {
			s.Expect = append(s.Expect,
				Expectation{From: []string{"zone:Internal"}, To: []string{"zone:IoT"}, Allow: false, IP: IPv6, Line: 13},
				Expectation{From: []string{"zone:Internal"}, To: []string{"zone:IoT"}, Allow: true, IP: IPv6, Line: 14})
		}, want: "line 14: zone:Internal → zone:IoT contradicts line 13"},
		{name: "duplicate line", change: func(s *Spec) {
			s.Expect = append(s.Expect, Expectation{From: []string{"ha"}, To: []string{"nas"}, Ports: []string{"tcp/445"}, Allow: true, Line: 13})
		}, want: "line 13: ha → nas is already on line 11"},
		{name: "vlan", change: func(s *Spec) { s.Networks[0].VLAN = 0 }, want: `line 3: network "Home": VLAN 0 is not between 1 and 4094`},
		{name: "no zone", change: func(s *Spec) { s.Networks[0].Zone = "" }, want: `network "Home" has no zone`},
		{name: "reserved network", change: func(s *Spec) { s.Networks[0].Name = "gateway" }, want: `network name "gateway" is reserved`},
		{name: "duplicate network", change: func(s *Spec) { s.Networks[1].Name = "Home" }, want: `line 4: network "Home" is defined twice, first on line 3`},
		{name: "reserved device", change: func(s *Spec) { s.Devices[0].Name = "zone:x" }, want: `device name "zone:x" is reserved`},
		{name: "device named like network", change: func(s *Spec) { s.Devices[0].Name = "Home" }, want: `device "Home" has the name of a network (line 3)`},
		{name: "duplicate device", change: func(s *Spec) { s.Devices[1].Name = "nas" }, want: `line 7: device "nas" is defined twice, first on line 6`},
		{name: "bad address", change: func(s *Spec) { s.Devices[0].Addresses = []string{"192.0.2.300"} }, want: `device "nas": "192.0.2.300" is neither an IP address nor a MAC address`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := valid()
			tt.change(s)
			var got []string
			for _, p := range Validate(s) {
				got = append(got, p.String())
			}
			if !slices.ContainsFunc(got, func(g string) bool { return strings.Contains(g, tt.want) }) {
				t.Errorf("problems %q do not contain %q", got, tt.want)
			}
		})
	}
}

func TestLineForOneIPVersion(t *testing.T) {
	s := valid()
	for _, ip := range []int{IPv4, IPv6} {
		s.Expect = append(s.Expect, Expectation{From: []string{"zone:Internal"}, To: []string{"zone:IoT"}, Allow: false, IP: ip, Line: 20 + ip})
	}
	if problems := Validate(s); problems != nil {
		t.Errorf("a line for one IP version may differ from the line for both: %v", problems)
	}
}

func TestProblemsSortedByLine(t *testing.T) {
	s := valid()
	s.Expect[1].From = []string{"x"}
	s.Expect[0].From = []string{"y"}
	s.Ports = []string{"bad"}
	got := Validate(s)
	if len(got) != 3 || got[0].Line != 0 || got[1].Line != 9 || got[2].Line != 10 {
		t.Errorf("problems = %v", got)
	}
	if got[0].String() != `ports: "bad" is not like tcp/443, udp/53 or tcp/random` {
		t.Errorf("line 0 problem = %q", got[0].String())
	}
}
