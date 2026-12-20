// Package plan turns a desired state into the concrete tests the checker runs: for every
// network it can send from, every target and port, whether the connection must succeed.
package plan

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/larmic/fwcheck/internal/spec"
)

// Test is one connection attempt: from a network to a target on a port.
type Test struct {
	From  string // network the checker sends from
	To    string // network, device, spec.Gateway or spec.Internet
	Port  string // e.g. "tcp/445" or "tcp/random"
	Allow bool
	Line  int // line of the expectation that decides the test
}

// Conflict is a connection for which equally specific lines disagree.
type Conflict struct {
	From, To, Port string
	Lines          []int
}

// Pair is a source network and a target no expectation applies to.
type Pair struct {
	From, To string
}

// Plan is the result of Build.
type Plan struct {
	Sources    []spec.Network     // networks the checker sends from, in file order
	Tests      []Test             // grouped by source, then target, then port
	Untestable []spec.Expectation // lines with a device as source: the checker cannot send as it
	Unused     []spec.Expectation // testable lines that decide no test
	Conflicts  []Conflict
	Uncovered  []Pair
}

// Build derives the tests from a valid desired state (see spec.Validate).
func Build(s *spec.Spec) *Plan {
	b := &builder{s: s, zoneOf: make(map[string]string), isDevice: make(map[string]bool), used: make(map[int]bool)}
	for _, n := range s.Networks {
		b.zoneOf[n.Name] = n.Zone
	}
	for _, d := range s.Devices {
		b.isDevice[d.Name] = true
	}
	p := &Plan{Sources: s.Networks}
	b.plan = p

	var testable []spec.Expectation
	for _, e := range s.Expect {
		if slices.ContainsFunc(e.From, func(name string) bool { return b.isDevice[name] }) {
			p.Untestable = append(p.Untestable, e)
		}
		if slices.ContainsFunc(e.From, func(name string) bool { return !b.isDevice[name] }) {
			testable = append(testable, e)
		}
	}
	b.expect = testable

	for _, src := range s.Networks {
		for _, dst := range b.targets() {
			if dst != src.Name {
				b.pair(src.Name, dst)
			}
		}
	}
	for _, e := range testable {
		if !b.used[e.Line] {
			p.Unused = append(p.Unused, e)
		}
	}
	return p
}

type builder struct {
	s        *spec.Spec
	plan     *Plan
	expect   []spec.Expectation // lines the checker can test
	zoneOf   map[string]string  // network → zone
	isDevice map[string]bool
	used     map[int]bool // lines that decide at least one test
}

// targets are all networks, then the devices, the gateway and the internet that a line names.
func (b *builder) targets() []string {
	named := func(name string) bool {
		return slices.ContainsFunc(b.expect, func(e spec.Expectation) bool { return slices.Contains(e.To, name) })
	}
	var out []string
	for _, n := range b.s.Networks {
		out = append(out, n.Name)
	}
	for _, d := range b.s.Devices {
		if named(d.Name) {
			out = append(out, d.Name)
		}
	}
	for _, special := range []string{spec.Gateway, spec.Internet} {
		if named(special) {
			out = append(out, special)
		}
	}
	return out
}

// pair adds the tests from network src to target dst.
func (b *builder) pair(src, dst string) {
	var candidates []spec.Expectation
	for _, e := range b.expect {
		if b.matchesFrom(e, src) && b.matchesTo(e, dst) {
			candidates = append(candidates, e)
		}
	}
	if len(candidates) == 0 {
		// Devices are only tested where a line names them; a network without any line is a gap.
		if _, isNetwork := b.zoneOf[dst]; isNetwork || dst == spec.Gateway || dst == spec.Internet {
			b.plan.Uncovered = append(b.plan.Uncovered, Pair{From: src, To: dst})
		}
		return
	}

	for _, port := range b.ports(candidates) {
		var best []spec.Expectation
		bestScore := -1
		for _, e := range candidates {
			if len(e.Ports) > 0 && !slices.Contains(e.Ports, port) {
				continue
			}
			switch score := b.score(e, src, dst); {
			case score > bestScore:
				best, bestScore = []spec.Expectation{e}, score
			case score == bestScore:
				best = append(best, e)
			}
		}
		if disagree(best) {
			lines := make([]int, len(best))
			for i, e := range best {
				lines[i] = e.Line
			}
			b.plan.Conflicts = append(b.plan.Conflicts, Conflict{From: src, To: dst, Port: port, Lines: lines})
			continue
		}
		b.used[best[0].Line] = true
		b.plan.Tests = append(b.plan.Tests, Test{From: src, To: dst, Port: port, Allow: best[0].Allow, Line: best[0].Line})
	}
}

func (b *builder) matchesFrom(e spec.Expectation, network string) bool {
	return slices.Contains(e.From, network) || slices.Contains(e.From, spec.Zone(b.zoneOf[network]))
}

func (b *builder) matchesTo(e spec.Expectation, target string) bool {
	if slices.Contains(e.To, target) {
		return true
	}
	zone, isNetwork := b.zoneOf[target]
	return isNetwork && slices.Contains(e.To, spec.Zone(zone))
}

// score ranks how specifically a line describes the connection src → dst. The target counts
// first (device, gateway or internet before network before zone), then the source (network
// before zone), then ports (with before without). The highest score decides.
func (b *builder) score(e spec.Expectation, src, dst string) int {
	score := 0
	switch {
	case b.isDevice[dst] || dst == spec.Gateway || dst == spec.Internet:
		score += 300 // only lines naming the target match it at all
	case slices.Contains(e.To, dst):
		score += 200
	default:
		score += 100 // to a zone
	}
	if slices.Contains(e.From, src) {
		score += 20
	} else {
		score += 10 // from a zone
	}
	if len(e.Ports) > 0 {
		score++
	}
	return score
}

// ports are the explicit ports of the candidates, plus the default ports if one of them names
// none, sorted by number with tcp/random last.
func (b *builder) ports(candidates []spec.Expectation) []string {
	var ports []string
	for _, e := range candidates {
		if len(e.Ports) == 0 {
			ports = append(ports, b.s.Ports...)
		}
		ports = append(ports, e.Ports...)
	}
	slices.SortFunc(ports, comparePorts)
	return slices.Compact(ports)
}

func comparePorts(a, c string) int {
	protoA, numA, _ := strings.Cut(a, "/")
	protoC, numC, _ := strings.Cut(c, "/")
	n := func(s string) int {
		if v, err := strconv.Atoi(s); err == nil {
			return v
		}
		return 1 << 20 // random last
	}
	return cmp.Or(cmp.Compare(n(numA), n(numC)), cmp.Compare(protoA, protoC))
}

func disagree(lines []spec.Expectation) bool {
	return slices.ContainsFunc(lines, func(e spec.Expectation) bool { return e.Allow != lines[0].Allow })
}
