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

// Recovered counts the tests that failed at first and passed on the retry.
func Recovered(results []Result) int {
	n := 0
	for _, r := range results {
		if r.Retried && r.Status == Passed {
			n++
		}
	}
	return n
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
	onRetry := ""
	if n := Recovered(results); n > 0 {
		onRetry = fmt.Sprintf(" (%d on the retry)", n)
	}
	pr("%d tests%s: %d passed%s, %d failed, %d skipped\n", len(results), plan.OverIPv6(tests), passed, onRetry, failed, skipped)
	if absent := NotPresent(results); len(absent) > 0 {
		pr("not present, their tests skipped: %s\n", strings.Join(absent, ", "))
	}

	targetW := 0
	for _, r := range results {
		targetW = max(targetW, utf8.RuneCountInString(r.Target()))
	}
	for _, src := range p.Sources {
		rows := Rows(results, src.Name)
		if len(rows) == 0 {
			continue
		}
		pr("\nfrom %s (VLAN %d, zone %s)\n", src.Name, src.VLAN, src.Zone)
		if n, reason, ok := allSkippedFor(results, src.Name); ok {
			pr("  skip  all %d tests from here: %s\n", n, reason)
			continue
		}
		for _, x := range rows {
			line := fmt.Sprintf("  %-4s  → %s  %s  %s", x.Status, pad(x.Target(), targetW), verdict(x.Allow), strings.Join(x.Ports, ", "))
			if x.Reason != "" {
				line += fmt.Sprintf(": %s (line %d)", x.Reason, x.Line)
			}
			pr("%s\n", line)
		}
	}
	if err := bw.Flush(); err != nil {
		return fmt.Errorf("write results: %w", err)
	}
	return nil
}

// Row is what the output shows as one row: the results from one network to one target with the
// same expectation, status and reason, with their ports.
type Row struct {
	Result
	Ports []string
}

// Rows groups the results from a network into rows, in the order of the plan.
func Rows(results []Result, from string) []Row {
	var rows []Row
	for _, r := range results {
		if r.From != from {
			continue
		}
		i := slices.IndexFunc(rows, func(x Row) bool {
			return x.Target() == r.Target() && x.Allow == r.Allow && x.Status == r.Status &&
				x.Reason == r.Reason && x.Line == r.Line
		})
		if i < 0 {
			rows = append(rows, Row{Result: r})
			i = len(rows) - 1
		}
		rows[i].Ports = append(rows[i].Ports, r.Port.String())
	}
	return rows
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

// String is the status as the output shows it.
func (s Status) String() string {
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
