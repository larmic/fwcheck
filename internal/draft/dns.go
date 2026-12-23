package draft

import (
	"fmt"
	"slices"
	"strings"

	"github.com/larmic/fwcheck/internal/plan"
)

// dnsPorts are the ports a gateway with content filtering answers itself, whatever the policies say.
var dnsPorts = []string{"tcp/53", "udp/53"}

// contentFilterNotes marks the lines that block port 53. UniFi's content filtering redirects DNS
// of a network to the gateway before any policy applies, so such a line fails where it is on.
// The snapshot does not say where it is on: the note names the networks the line is tested from.
func (b *builder) contentFilterNotes() {
	// the plan identifies lines by their line number; a draft has none yet
	for i := range b.spec.Expect {
		b.spec.Expect[i].Line = i + 1
	}
	defer func() {
		for i := range b.spec.Expect {
			b.spec.Expect[i].Line = 0
		}
	}()

	sources := make(map[int][]string)
	for _, t := range plan.Build(b.spec).Tests {
		if !t.Allow && slices.Contains(dnsPorts, t.Port) && !slices.Contains(sources[t.Line], t.From) {
			sources[t.Line] = append(sources[t.Line], t.From)
		}
	}
	for line, from := range sources {
		e := &b.spec.Expect[line-1]
		note := fmt.Sprintf("port 53 fails if content filtering is on for %s: the gateway then answers DNS itself",
			strings.Join(from, ", "))
		if e.Comment == "" {
			e.Comment = note
		} else {
			e.Comment += "; " + note
		}
	}
}
