package specfile

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	"go.yaml.in/yaml/v3"

	"github.com/larmic/fwcheck/internal/spec"
)

// Read parses a desired state written in the format of Write. It checks the shape of the file
// (known keys, types, required fields) and reports every problem with its line; whether names
// refer to something is checked by spec.Validate.
func Read(data []byte) (*spec.Spec, []spec.Problem) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, []spec.Problem{{Msg: syntaxError(err)}}
	}
	r := &reader{s: &spec.Spec{}}
	if len(doc.Content) == 0 {
		r.fail(&doc, "file is empty")
		return nil, r.problems
	}
	root := doc.Content[0]
	if !r.is(root, yaml.MappingNode, "the file") {
		return nil, r.problems
	}

	seen := map[string]bool{}
	r.fields(root, func(key string, value *yaml.Node) {
		seen[key] = true
		switch key {
		case "version":
			if v, ok := r.int(value, "version"); ok && v != 1 {
				r.fail(value, "version %d is not supported, only 1", v)
			}
		case "ports":
			r.s.Ports = r.strings(value, "ports")
		case "networks":
			r.networks(value)
		case "devices":
			r.devices(value)
		case "expect":
			r.expectations(value)
		default:
			r.fail(value, "unknown key %q", key)
		}
	})
	for _, key := range []string{"version", "expect"} {
		if !seen[key] {
			r.fail(root, "missing %q", key)
		}
	}
	if !seen["ports"] {
		r.s.Ports = spec.DefaultPorts
	}
	if len(r.problems) > 0 {
		return nil, r.problems
	}
	return r.s, nil
}

type reader struct {
	s        *spec.Spec
	problems []spec.Problem
}

func (r *reader) fail(n *yaml.Node, format string, args ...any) {
	r.problems = append(r.problems, spec.Problem{Line: n.Line, Msg: fmt.Sprintf(format, args...)})
}

func (r *reader) is(n *yaml.Node, kind yaml.Kind, what string) bool {
	if n.Kind == kind {
		return true
	}
	want := map[yaml.Kind]string{yaml.MappingNode: "a mapping", yaml.SequenceNode: "a list", yaml.ScalarNode: "a single value"}[kind]
	r.fail(n, "%s must be %s", what, want)
	return false
}

// fields calls fn for every key of a mapping in order and reports duplicate keys.
func (r *reader) fields(m *yaml.Node, fn func(key string, value *yaml.Node)) {
	seen := map[string]int{}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		if k.Kind != yaml.ScalarNode {
			r.fail(k, "keys must be single values")
			continue
		}
		if line, dup := seen[k.Value]; dup {
			r.fail(k, "duplicate key %q, first on line %d", k.Value, line)
			continue
		}
		seen[k.Value] = k.Line
		fn(k.Value, v)
	}
}

func (r *reader) string(n *yaml.Node, what string) (string, bool) {
	if !r.is(n, yaml.ScalarNode, what) {
		return "", false
	}
	return n.Value, true
}

func (r *reader) int(n *yaml.Node, what string) (int, bool) {
	if !r.is(n, yaml.ScalarNode, what) {
		return 0, false
	}
	v, err := strconv.Atoi(n.Value)
	if err != nil || n.Tag != "!!int" {
		r.fail(n, "%s must be a number, not %q", what, n.Value)
		return 0, false
	}
	return v, true
}

func (r *reader) bool(n *yaml.Node, what string) (bool, bool) {
	if !r.is(n, yaml.ScalarNode, what) {
		return false, false
	}
	if n.Tag != "!!bool" || !slices.Contains([]string{"true", "false"}, n.Value) {
		r.fail(n, "%s must be true or false, not %q", what, n.Value)
		return false, false
	}
	return n.Value == "true", true
}

// strings reads a single value or a list of values.
func (r *reader) strings(n *yaml.Node, what string) []string {
	if n.Kind == yaml.ScalarNode {
		return []string{n.Value}
	}
	if !r.is(n, yaml.SequenceNode, what) {
		return nil
	}
	out := make([]string, 0, len(n.Content))
	for _, item := range n.Content {
		if v, ok := r.string(item, what+" entries"); ok {
			out = append(out, v)
		}
	}
	return out
}

func (r *reader) networks(n *yaml.Node) {
	if !r.is(n, yaml.MappingNode, "networks") {
		return
	}
	r.fields(n, func(name string, v *yaml.Node) {
		net := spec.Network{Name: name, Line: v.Line}
		if !r.is(v, yaml.MappingNode, fmt.Sprintf("network %q", name)) {
			return
		}
		seen := map[string]bool{}
		r.fields(v, func(key string, value *yaml.Node) {
			seen[key] = true
			switch key {
			case "vlan":
				net.VLAN, _ = r.int(value, "vlan")
			case "zone":
				net.Zone, _ = r.string(value, "zone")
			case "ipv6":
				net.IPv6, _ = r.bool(value, "ipv6")
			default:
				r.fail(value, "network %q: unknown key %q", name, key)
			}
		})
		for _, key := range []string{"vlan", "zone"} {
			if !seen[key] {
				r.fail(v, "network %q: missing %q", name, key)
			}
		}
		r.s.Networks = append(r.s.Networks, net)
	})
}

func (r *reader) devices(n *yaml.Node) {
	if !r.is(n, yaml.MappingNode, "devices") {
		return
	}
	r.fields(n, func(name string, v *yaml.Node) {
		addrs := r.strings(v, fmt.Sprintf("device %q", name))
		if len(addrs) == 0 && v.Kind == yaml.SequenceNode {
			r.fail(v, "device %q has no address", name)
		}
		r.s.Devices = append(r.s.Devices, spec.Device{Name: name, Addresses: addrs, Line: v.Line})
	})
}

func (r *reader) expectations(n *yaml.Node) {
	if !r.is(n, yaml.SequenceNode, "expect") {
		return
	}
	for _, item := range n.Content {
		if !r.is(item, yaml.MappingNode, "an expectation") {
			continue
		}
		e := spec.Expectation{Line: item.Line}
		seen := map[string]bool{}
		r.fields(item, func(key string, value *yaml.Node) {
			seen[key] = true
			switch key {
			case "from":
				e.From = r.strings(value, "from")
			case "to":
				e.To = r.strings(value, "to")
			case "ports":
				if r.is(value, yaml.SequenceNode, "ports") {
					e.Ports = r.strings(value, "ports")
				}
			case "allow":
				e.Allow, _ = r.bool(value, "allow")
			case "ip":
				if v, ok := r.int(value, "ip"); ok {
					if v != spec.IPv4 && v != spec.IPv6 {
						r.fail(value, "ip must be 4 or 6, not %d (without ip the line is about both)", v)
					}
					e.IP = v
				}
			case "why":
				e.Why, _ = r.string(value, "why")
			default:
				r.fail(value, "unknown key %q (allowed: from, to, ports, allow, ip, why)", key)
			}
		})
		for _, key := range []string{"from", "to", "allow"} {
			if !seen[key] {
				r.fail(item, "missing %q", key)
			}
		}
		r.s.Expect = append(r.s.Expect, e)
	}
}

// syntaxError turns a YAML parser error into a message; the parser puts the line into the text.
func syntaxError(err error) string {
	var te *yaml.TypeError
	if errors.As(err, &te) {
		return "invalid YAML: " + fmt.Sprint(te.Errors)
	}
	return "invalid YAML: " + err.Error()
}
