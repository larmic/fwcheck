package run

import (
	"bufio"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/larmic/fwcheck/internal/plan"
)

// Counts sums up the results.
func Counts(results []Result) (passed, failed, skipped int) {
	for _, r := range results {
		switch r.Status {
		case Passed:
			passed++
		case Failed:
			failed++
		case Skipped:
			skipped++
		}
	}
	return passed, failed, skipped
}

// NotPresent lists the devices whose tests were skipped because they did not answer in their own
// network (off or asleep), sorted.
func NotPresent(results []Result) []string {
	var names []string
	for _, r := range results {
		if r.NotPresent && !slices.Contains(names, r.To) {
			names = append(names, r.To)
		}
	}
	slices.Sort(names)
	return names
}

// Write prints the results per source network like the plan: one row per target, expected
// result and status, with the ports. Failed and skipped rows say why.
func Write(w io.Writer, p *plan.Plan, results []Result) error {
	bw := bufio.NewWriter(w)
	pr := func(format string, args ...any) { _, _ = fmt.Fprintf(bw, format, args...) }

	passed, failed, skipped := Counts(results)
	tests := make([]plan.Test, len(results))
	for i, r := range results {
		tests[i] = r.Test
	}
	pr("%d tests%s: %d passed, %d failed, %d skipped\n", len(results), plan.OverIPv6(tests), passed, failed, skipped)
	if absent := NotPresent(results); len(absent) > 0 {
		pr("not present, their tests skipped: %s\n", strings.Join(absent, ", "))
	}

	targetW := 0
	for _, r := range results {
		targetW = max(targetW, utf8.RuneCountInString(r.Target()))
	}
	type row struct {
		res   Result
		ports []string
	}
	for _, src := range p.Sources {
		var rows []*row
		for _, r := range results {
			if r.From != src.Name {
				continue
			}
			i := slices.IndexFunc(rows, func(x *row) bool {
				return x.res.Target() == r.Target() && x.res.Allow == r.Allow && x.res.Status == r.Status &&
					x.res.Reason == r.Reason && x.res.Line == r.Line
			})
			if i < 0 {
				rows = append(rows, &row{res: r})
				i = len(rows) - 1
			}
			rows[i].ports = append(rows[i].ports, r.Port.String())
		}
		if len(rows) == 0 {
			continue
		}
		pr("\nfrom %s (VLAN %d, zone %s)\n", src.Name, src.VLAN, src.Zone)
		if n, reason, ok := allSkippedFor(results, src.Name); ok {
			pr("  skip  all %d tests from here: %s\n", n, reason)
			continue
		}
		for _, x := range rows {
			line := fmt.Sprintf("  %-4s  → %s  %s  %s", status(x.res.Status), pad(x.res.Target(), targetW), verdict(x.res.Allow), strings.Join(x.ports, ", "))
			if x.res.Reason != "" {
				line += fmt.Sprintf(": %s (line %d)", x.res.Reason, x.res.Line)
			}
			pr("%s\n", line)
		}
	}
	if err := bw.Flush(); err != nil {
		return fmt.Errorf("write results: %w", err)
	}
	return nil
}

// allSkippedFor reports whether every test from a source was skipped for the same reason, as for
// a network the checker could not join; one line then says so instead of a row per target.
func allSkippedFor(results []Result, from string) (n int, reason string, ok bool) {
	for _, r := range results {
		if r.From != from {
			continue
		}
		if r.Status != Skipped || (n > 0 && r.Reason != reason) {
			return 0, "", false
		}
		n, reason = n+1, r.Reason
	}
	return n, reason, n > 1
}

func status(s Status) string {
	return [...]string{"ok", "FAIL", "skip"}[s]
}

func verdict(allow bool) string {
	if allow {
		return "allow"
	}
	return "block"
}

func pad(s string, w int) string {
	if n := w - utf8.RuneCountInString(s); n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return s
}
