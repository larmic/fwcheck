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

// Write prints the results per source network like the plan: one row per target, expected
// result and status, with the ports. Failed and skipped rows say why.
func Write(w io.Writer, p *plan.Plan, results []Result) error {
	bw := bufio.NewWriter(w)
	pr := func(format string, args ...any) { _, _ = fmt.Fprintf(bw, format, args...) }

	passed, failed, skipped := Counts(results)
	pr("%d tests: %d passed, %d failed, %d skipped\n", len(results), passed, failed, skipped)

	targetW := 0
	for _, r := range results {
		targetW = max(targetW, utf8.RuneCountInString(r.To))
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
				return x.res.To == r.To && x.res.Allow == r.Allow && x.res.Status == r.Status &&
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
		for _, x := range rows {
			line := fmt.Sprintf("  %-4s  → %s  %s  %s", status(x.res.Status), pad(x.res.To, targetW), verdict(x.res.Allow), strings.Join(x.ports, ", "))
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
