// Package specfile writes the desired state as YAML (fwcheck.yaml).
package specfile

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/larmic/fwcheck/internal/spec"
)

// Write writes s as YAML. Every expectation is one line in flow style, so the file reads
// like a table; comments carry the origin of each line and what is not tested.
func Write(w io.Writer, s *spec.Spec) error {
	bw := bufio.NewWriter(w)
	p := &printer{w: bw}

	for _, h := range s.Header {
		p.line("# " + h)
	}
	p.line("version: 1")
	p.line("")
	p.line("# Tested where a line names no ports: a few typical ones plus one random port.")
	p.line("ports: " + list(s.Ports))
	p.line("")

	p.networks(s.Networks)
	p.devices(s.Devices)
	p.expectations(s.Expect)
	p.comments("Not tested:", s.NotTested)
	p.comments("Notes:", s.Notes)

	if p.err != nil {
		return p.err
	}
	if err := bw.Flush(); err != nil {
		return fmt.Errorf("write spec: %w", err)
	}
	return nil
}

type printer struct {
	w   *bufio.Writer
	err error
}

func (p *printer) line(s string) {
	if p.err == nil {
		_, p.err = p.w.WriteString(strings.TrimRight(s, " ") + "\n")
	}
}

func (p *printer) networks(networks []spec.Network) {
	if len(networks) == 0 {
		p.line("networks: {}")
		p.line("")
		return
	}
	p.line("networks:                    # grouped by firewall zone")
	keyW := 0
	for _, n := range networks {
		keyW = max(keyW, width("  "+scalar(n.Name)+":"))
	}
	for i, n := range networks {
		if i == 0 || n.Zone != networks[i-1].Zone {
			p.line("  # zone " + n.Zone)
		}
		ipv6 := ""
		if n.IPv6 {
			ipv6 = ", ipv6: true"
		}
		p.line(pad("  "+scalar(n.Name)+":", keyW) + fmt.Sprintf(" { vlan: %d, zone: %s%s }", n.VLAN, scalar(n.Zone), ipv6))
	}
	p.line("")
}

func (p *printer) devices(devices []spec.Device) {
	if len(devices) == 0 {
		p.line("devices: {}")
		p.line("")
		return
	}
	p.line("devices:                     # IP or MAC addresses, resolved at run time via the UniFi client list")
	rows := make([][2]string, len(devices))
	comments := make([]string, len(devices))
	for i, d := range devices {
		value := scalar(d.Addresses[0])
		if len(d.Addresses) > 1 {
			value = list(d.Addresses)
		}
		rows[i] = [2]string{"  " + scalar(d.Name) + ":", value}
		comments[i] = d.Comment
	}
	p.aligned(rows, comments)
	p.line("")
}

func (p *printer) expectations(expect []spec.Expectation) {
	p.line("# from/to: a network or device name, zone:<name>, gateway (the UniFi gateway) or internet.")
	p.line("# The most specific line wins: device before network before zone, with ports before without.")
	if len(expect) == 0 {
		p.line("expect: []")
		return
	}
	p.line("expect:")
	for start := 0; start < len(expect); {
		end := start + 1
		for end < len(expect) && expect[end].Group == expect[start].Group {
			end++
		}
		if start > 0 {
			p.line("")
		}
		if g := expect[start].Group; g != "" {
			p.line("  # " + g)
		}
		p.group(expect[start:end])
		start = end
	}
}

// maxColumn is the widest from/to value that is still aligned with the others.
const maxColumn = 24

// maxTrailing is the widest line that still gets its comment at the end.
const maxTrailing = 130

// group writes expectations with aligned columns.
func (p *printer) group(expect []spec.Expectation) {
	fromW, toW := 0, 0
	for _, e := range expect {
		// overlong names do not widen the column, they just stick out
		if w := width(names(e.From)); w <= maxColumn {
			fromW = max(fromW, w)
		}
		if w := width(names(e.To)); w <= maxColumn {
			toW = max(toW, w)
		}
	}
	lines := make([]string, len(expect))
	whys := make([]string, len(expect))
	comments := make([]string, len(expect))
	lineW := 0
	for i, e := range expect {
		var b strings.Builder
		fmt.Fprintf(&b, "  - { from: %s to: %s ",
			pad(names(e.From)+",", fromW+1), pad(names(e.To)+",", toW+1))
		if len(e.Ports) > 0 {
			fmt.Fprintf(&b, "ports: %s, ", list(e.Ports))
		}
		fmt.Fprintf(&b, "allow: %t", e.Allow)
		if e.IP != 0 {
			fmt.Fprintf(&b, ", ip: %d", e.IP)
		}
		if e.Why != "" {
			// The reason goes on a line of its own inside the same entry, so it can be as long
			// as it needs without pushing the other columns apart.
			whys[i] = "      why: " + scalar(e.Why) + " }"
			b.WriteString(",")
		} else {
			b.WriteString(" }")
		}
		lines[i] = b.String()
		comments[i] = e.Comment
		if e.Comment != "" && whys[i] == "" && width(lines[i])+4+width(oneLine(e.Comment)) <= maxTrailing {
			lineW = max(lineW, width(lines[i])) // only lines whose comment can trail set the column
		}
	}
	for i, l := range lines {
		c := oneLine(comments[i])
		switch {
		case c == "":
		case whys[i] == "" && max(lineW, width(l))+4+width(c) <= maxTrailing:
			l = pad(l, lineW) + "  # " + c
		default:
			p.line("  # " + c) // above the entry: too long to trail, or the entry spans two lines
		}
		p.line(l)
		if whys[i] != "" {
			p.line(whys[i])
		}
	}
}

func (p *printer) comments(title string, entries []string) {
	if len(entries) == 0 {
		return
	}
	p.line("")
	p.line("# " + title)
	for _, e := range entries {
		p.line("#   " + oneLine(e))
	}
}

// aligned writes "key value  # comment" rows with the values and comments in one column.
func (p *printer) aligned(rows [][2]string, comments []string) {
	keyW, lineW := 0, 0
	for _, r := range rows {
		keyW = max(keyW, width(r[0]))
	}
	for _, r := range rows {
		lineW = max(lineW, keyW+1+width(r[1]))
	}
	for i, r := range rows {
		l := pad(r[0], keyW) + " " + r[1]
		if comments != nil && comments[i] != "" {
			l = pad(l, lineW) + "  # " + oneLine(comments[i])
		}
		p.line(l)
	}
}

// names writes one name as is and several as a flow sequence.
func names(n []string) string {
	if len(n) == 1 {
		return scalar(n[0])
	}
	return list(n)
}

func list(items []string) string {
	quoted := make([]string, len(items))
	for i, it := range items {
		quoted[i] = scalar(it)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// plain matches strings that are safe as unquoted YAML scalars, also inside flow collections.
var plain = regexp.MustCompile(`^[\p{L}\p{N}_][\p{L}\p{N}_ ./:()@-]*$`)

var reserved = map[string]bool{
	"true": true, "false": true, "yes": true, "no": true, "on": true, "off": true,
	"y": true, "n": true, "null": true, "~": true,
}

// scalar returns s as a YAML scalar, quoted only where YAML needs it.
func scalar(s string) string {
	if plain.MatchString(s) && !strings.HasSuffix(s, " ") && !strings.HasSuffix(s, ":") &&
		!strings.Contains(s, ": ") && !reserved[strings.ToLower(s)] && !numeric(s) {
		return s
	}
	if !strings.ContainsFunc(s, unicode.IsControl) {
		// single quotes keep double quotes readable: 'policy "Home → IoT"'
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return strconv.Quote(s) // unreachable for strings
	}
	return strings.TrimSuffix(b.String(), "\n") // a JSON string is a valid YAML double-quoted scalar
}

func numeric(s string) bool {
	_, err := strconv.ParseFloat(strings.ReplaceAll(s, "_", ""), 64)
	return err == nil
}

func width(s string) int { return utf8.RuneCountInString(s) }

func pad(s string, w int) string {
	if n := w - width(s); n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return s
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
