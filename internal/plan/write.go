package plan

import (
	"bufio"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/larmic/fwcheck/internal/spec"
)

// Write prints the plan: per source network one row per target with the expected result, the
// line that decides it and the ports, followed by what is not tested and why.
func Write(w io.Writer, p *Plan) error {
	bw := bufio.NewWriter(w)
	pr := func(format string, args ...any) { _, _ = fmt.Fprintf(bw, format, args...) }

	pr("%d tests%s from %d networks\n", len(p.Tests), OverIPv6(p.Tests), len(p.Sources))

	targetW := 0
	for _, t := range p.Tests {
		targetW = max(targetW, utf8.RuneCountInString(t.Target()))
	}
	for _, src := range p.Sources {
		var rows []Test
		for _, t := range p.Tests {
			if t.From == src.Name {
				rows = append(rows, t)
			}
		}
		if len(rows) == 0 {
			continue
		}
		pr("\nfrom %s (VLAN %d, zone %s)\n", src.Name, src.VLAN, src.Zone)
		// one row per target, result and deciding line, with all its ports
		type row struct {
			test  Test
			ports []string
		}
		var out []*row
		for _, t := range rows {
			i := slices.IndexFunc(out, func(r *row) bool {
				return r.test.Target() == t.Target() && r.test.Allow == t.Allow && r.test.Line == t.Line
			})
			if i < 0 {
				out = append(out, &row{test: t})
				i = len(out) - 1
			}
			out[i].ports = append(out[i].ports, t.Port)
		}
		for _, r := range out {
			pr("  → %s  %s  line %-4d %s\n", pad(r.test.Target(), targetW), verdict(r.test.Allow), r.test.Line, strings.Join(r.ports, ", "))
		}
	}

	if len(p.Untestable) > 0 {
		pr("\nNot testable, the checker cannot send as a device:\n")
		for _, e := range p.Untestable {
			pr("  line %d: %s\n", e.Line, describe(e))
		}
	}
	if len(p.Uncovered) > 0 {
		pr("\nNot covered, no line applies:\n")
		for _, c := range p.Uncovered {
			pr("  %s → %s\n", c.From, c.Target())
		}
	}
	if len(p.Unused) > 0 {
		pr("\nNever decides a test, more specific lines cover everything it applies to:\n")
		for _, e := range p.Unused {
			pr("  line %d: %s\n", e.Line, describe(e))
		}
	}
	if len(p.Conflicts) > 0 {
		pr("\nConflicts, equally specific lines disagree; make one of them more specific:\n")
		for _, c := range p.Conflicts {
			lines := make([]string, len(c.Lines))
			for i, l := range c.Lines {
				lines[i] = fmt.Sprint(l)
			}
			pr("  %s → %s %s: lines %s\n", c.From, c.Target(), c.Port, strings.Join(lines, ", "))
		}
	}
	if err := bw.Flush(); err != nil {
		return fmt.Errorf("write plan: %w", err)
	}
	return nil
}

// OverIPv6 is " (n over IPv6)" for the count of tests, or nothing without IPv6 tests: rows
// without "(IPv6)" are IPv4.
func OverIPv6(tests []Test) string {
	n := 0
	for _, t := range tests {
		if t.IP == spec.IPv6 {
			n++
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(" (%d over IPv6)", n)
}

func verdict(allow bool) string {
	if allow {
		return "allow"
	}
	return "block"
}

func describe(e spec.Expectation) string {
	s := strings.Join(e.From, ", ") + " → " + strings.Join(e.To, ", ")
	if len(e.Ports) > 0 {
		s += " (" + strings.Join(e.Ports, ", ") + ")"
	}
	if e.IP != 0 {
		s += fmt.Sprintf(" IPv%d only", e.IP)
	}
	return s + ": " + verdict(e.Allow)
}

func pad(s string, w int) string {
	if n := w - utf8.RuneCountInString(s); n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return s
}
