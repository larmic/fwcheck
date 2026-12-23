package spec

import (
	"cmp"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Problem is something wrong in a desired state, with the line it was found on (0 if unknown).
type Problem struct {
	Line int
	Msg  string
}

func (p Problem) String() string {
	if p.Line == 0 {
		return p.Msg
	}
	return fmt.Sprintf("line %d: %s", p.Line, p.Msg)
}

var portPattern = regexp.MustCompile(`^(tcp|udp)/(random|[0-9]+)$`)

// Validate checks that the desired state is consistent: every name in from and to refers to a
// network, device or zone, ports and addresses are valid, and no two lines contradict each other.
// It returns the problems sorted by line.
func Validate(s *Spec) []Problem {
	v := &validator{
		networks: make(map[string]Network),
		devices:  make(map[string]Device),
		zones:    make(map[string]bool),
	}
	v.checkPorts(s.Ports, 0, "ports")
	for _, n := range s.Networks {
		v.network(n)
	}
	for _, d := range s.Devices {
		v.device(d)
	}
	seen := make(map[string]Expectation)
	for _, e := range s.Expect {
		v.expectation(e, seen)
	}
	slices.SortStableFunc(v.problems, func(a, b Problem) int { return cmp.Compare(a.Line, b.Line) })
	return v.problems
}

type validator struct {
	networks map[string]Network
	devices  map[string]Device
	zones    map[string]bool
	problems []Problem
}

func (v *validator) fail(line int, format string, args ...any) {
	v.problems = append(v.problems, Problem{Line: line, Msg: fmt.Sprintf(format, args...)})
}

func (v *validator) network(n Network) {
	switch {
	case reservedName(n.Name):
		v.fail(n.Line, "network name %q is reserved", n.Name)
	case n.VLAN < 1 || n.VLAN > 4094:
		v.fail(n.Line, "network %q: VLAN %d is not between 1 and 4094", n.Name, n.VLAN)
	case n.Zone == "":
		v.fail(n.Line, "network %q has no zone", n.Name)
	}
	if other, dup := v.networks[n.Name]; dup {
		v.fail(n.Line, "network %q is defined twice, first on line %d", n.Name, other.Line)
	}
	v.networks[n.Name] = n
	if n.Zone != "" {
		v.zones[n.Zone] = true
	}
}

func (v *validator) device(d Device) {
	switch {
	case reservedName(d.Name):
		v.fail(d.Line, "device name %q is reserved", d.Name)
	case v.networks[d.Name].Name != "":
		v.fail(d.Line, "device %q has the name of a network (line %d)", d.Name, v.networks[d.Name].Line)
	}
	if other, dup := v.devices[d.Name]; dup {
		v.fail(d.Line, "device %q is defined twice, first on line %d", d.Name, other.Line)
	}
	for _, a := range d.Addresses {
		if !validAddress(a) {
			v.fail(d.Line, "device %q: %q is neither an IP address nor a MAC address", d.Name, a)
		}
	}
	v.devices[d.Name] = d
}

func (v *validator) expectation(e Expectation, seen map[string]Expectation) {
	if len(e.From) == 0 {
		v.fail(e.Line, "from names nothing")
	}
	if len(e.To) == 0 {
		v.fail(e.Line, "to names nothing")
	}
	for _, name := range e.From {
		switch name {
		case Gateway, Internet:
			v.fail(e.Line, "from: %q cannot be a source; the checker only sends from the networks it joins", name)
		default:
			v.ref(e.Line, "from", name)
		}
	}
	for _, name := range e.To {
		if name != Gateway && name != Internet {
			v.ref(e.Line, "to", name)
		}
	}
	v.checkPorts(e.Ports, e.Line, "ports")

	// Two lines about the same traffic must agree, otherwise neither "most specific wins" decides.
	// A line about one IP version is more specific than one about both, so it may differ.
	ports := slices.Clone(e.Ports)
	slices.Sort(ports)
	for _, from := range e.From {
		for _, to := range e.To {
			key := from + "\x00" + to + "\x00" + strings.Join(ports, ",") + "\x00" + strconv.Itoa(e.IP)
			if first, dup := seen[key]; dup {
				if first.Allow != e.Allow {
					v.fail(e.Line, "%s → %s contradicts line %d", from, to, first.Line)
				} else {
					v.fail(e.Line, "%s → %s is already on line %d", from, to, first.Line)
				}
				continue
			}
			seen[key] = e
		}
	}
}

// ref checks that a name in from or to refers to a zone, network or device.
func (v *validator) ref(line int, field, name string) {
	if zone, ok := strings.CutPrefix(name, ZonePrefix); ok {
		if !v.zones[zone] {
			v.fail(line, "%s: zone %q has no network", field, zone)
		}
		return
	}
	if v.networks[name].Name == "" && v.devices[name].Name == "" {
		v.fail(line, "%s: %q is no network or device%s", field, name, v.suggest(name))
	}
}

// suggest names a known name that differs only in case, a common typo.
func (v *validator) suggest(name string) string {
	for known := range v.networks {
		if strings.EqualFold(known, name) {
			return fmt.Sprintf(" (did you mean %q?)", known)
		}
	}
	for known := range v.devices {
		if strings.EqualFold(known, name) {
			return fmt.Sprintf(" (did you mean %q?)", known)
		}
	}
	return ""
}

func (v *validator) checkPorts(ports []string, line int, field string) {
	for _, p := range ports {
		m := portPattern.FindStringSubmatch(p)
		if m == nil {
			v.fail(line, "%s: %q is not like tcp/443, udp/53 or tcp/random", field, p)
			continue
		}
		if m[2] != "random" {
			if n, err := strconv.Atoi(m[2]); err != nil || n < 1 || n > 65535 {
				v.fail(line, "%s: port %s is not between 1 and 65535", field, m[2])
			}
		}
	}
}

func reservedName(name string) bool {
	return name == Gateway || name == Internet || strings.HasPrefix(name, ZonePrefix) || name == ""
}

func validAddress(a string) bool {
	if _, err := netip.ParseAddr(a); err == nil {
		return true
	}
	_, err := net.ParseMAC(a)
	return err == nil
}
