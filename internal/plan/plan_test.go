package plan

import (
	"bytes"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/larmic/fwcheck/internal/spec"
	"github.com/larmic/fwcheck/internal/specfile"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// TestGolden plans the draft of the example network (see internal/draft/testdata) and compares
// the output with testdata/example.plan.txt. Run with -update after an intended change.
func TestGolden(t *testing.T) {
	data, err := fs.ReadFile(os.DirFS(filepath.Join("..", "draft", "testdata")), "example.draft.yaml")
	if err != nil {
		t.Fatal(err)
	}
	s, problems := specfile.Read(data)
	if problems != nil {
		t.Fatal(problems)
	}
	var buf bytes.Buffer
	if err := Write(&buf, Build(s)); err != nil {
		t.Fatal(err)
	}

	golden := filepath.Join("testdata", "example.plan.txt")
	if *update {
		if err := os.MkdirAll("testdata", 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := fs.ReadFile(os.DirFS("testdata"), "example.plan.txt")
	if err != nil {
		t.Fatal(err)
	}
	if buf.String() != string(want) {
		t.Errorf("plan differs from %s (run go test ./internal/plan -update and review the diff):\n%s", golden, buf.String())
	}
}

// network builds a spec with three networks in two zones and the given lines.
func build(lines ...spec.Expectation) *Plan {
	for i := range lines {
		lines[i].Line = 10 + i
	}
	return Build(&spec.Spec{
		Ports: []string{"tcp/22", "tcp/random"},
		Networks: []spec.Network{
			{Name: "Home", VLAN: 10, Zone: "Internal"},
			{Name: "Lab", VLAN: 11, Zone: "Internal"},
			{Name: "IoT", VLAN: 30, Zone: "IoT"},
		},
		Devices: []spec.Device{{Name: "nas", Addresses: []string{"192.0.2.5"}}, {Name: "tv", Addresses: []string{"192.0.2.6"}}},
		Expect:  lines,
	})
}

func line(from, to string, allow bool, ports ...string) spec.Expectation {
	return spec.Expectation{From: strings.Split(from, ","), To: strings.Split(to, ","), Allow: allow, Ports: ports}
}

// testsOf renders the tests as "from→to port allow@line" for easy comparison.
func testsOf(p *Plan, from, to string) []string {
	var out []string
	for _, t := range p.Tests {
		if t.From == from && t.To == to {
			out = append(out, fmt.Sprintf("%s %t@%d", t.Port, t.Allow, t.Line))
		}
	}
	return out
}

func TestSpecificity(t *testing.T) {
	tests := []struct {
		name     string
		lines    []spec.Expectation
		from, to string
		want     []string
	}{
		{
			name:  "zone line applies to every network of the zone",
			lines: []spec.Expectation{line("zone:Internal", "zone:IoT", false)},
			from:  "Lab", to: "IoT",
			want: []string{"tcp/22 false@10", "tcp/random false@10"},
		},
		{
			name:  "network source beats zone source",
			lines: []spec.Expectation{line("zone:Internal", "zone:IoT", false), line("Home", "zone:IoT", true)},
			from:  "Home", to: "IoT",
			want: []string{"tcp/22 true@11", "tcp/random true@11"},
		},
		{
			name:  "network target beats zone target, even from a zone",
			lines: []spec.Expectation{line("Home", "zone:IoT", true), line("zone:Internal", "IoT", false)},
			from:  "Home", to: "IoT",
			want: []string{"tcp/22 false@11", "tcp/random false@11"},
		},
		{
			name:  "ports beat no ports and are tested in addition",
			lines: []spec.Expectation{line("zone:IoT", "zone:Internal", false), line("zone:IoT", "zone:Internal", true, "tcp/53", "udp/53")},
			from:  "IoT", to: "Home",
			want: []string{"tcp/22 false@10", "tcp/53 true@11", "udp/53 true@11", "tcp/random false@10"},
		},
		{
			name:  "devices only on the ports their lines name",
			lines: []spec.Expectation{line("zone:IoT", "zone:Internal", false), line("zone:IoT", "nas", false, "tcp/445"), line("IoT", "nas", true, "tcp/32400")},
			from:  "IoT", to: "nas",
			want: []string{"tcp/445 false@11", "tcp/32400 true@12"},
		},
		{
			name:  "gateway and internet",
			lines: []spec.Expectation{line("zone:Internal", "gateway,internet", true)},
			from:  "Lab", to: "internet",
			want: []string{"tcp/22 true@10", "tcp/random true@10"},
		},
		{
			name:  "traffic within one network is not tested",
			lines: []spec.Expectation{line("zone:Internal", "zone:Internal", true)},
			from:  "Home", to: "Home",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := build(tt.lines...)
			if got := testsOf(p, tt.from, tt.to); !slices.Equal(got, tt.want) {
				t.Errorf("tests %s → %s = %v, want %v", tt.from, tt.to, got, tt.want)
			}
		})
	}
}

func TestDevicesAreOnlyTestedWhereNamed(t *testing.T) {
	p := build(line("zone:Internal", "zone:IoT", true), line("Home", "nas", true, "tcp/445"))
	if got := testsOf(p, "Lab", "nas"); got != nil {
		t.Errorf("Lab → nas tested although no line names it from Lab: %v", got)
	}
	if got := testsOf(p, "Home", "tv"); got != nil {
		t.Errorf("tv tested although no line names it: %v", got)
	}
	if slices.ContainsFunc(p.Uncovered, func(c Pair) bool { return c.To == "nas" || c.To == "tv" }) {
		t.Errorf("devices reported as uncovered: %v", p.Uncovered)
	}
}

func TestUntestableUnusedUncoveredConflicts(t *testing.T) {
	p := build(
		line("zone:Internal", "zone:IoT", false),            // 10: overridden for every network → unused
		line("Home,Lab", "zone:IoT", true),                  // 11
		line("tv", "nas", true, "tcp/445"),                  // 12: device source → untestable
		line("tv,IoT", "nas", false, "tcp/445"),             // 13: mixed → untestable and testable
		line("IoT", "Home", true),                           // 14
		line("IoT", "Home", false, "tcp/22"),                // 15
		line("zone:IoT", "Home", true, "tcp/22"),            // 16: less specific source than 15 → unused
		line("Home", "Lab", true),                           // 17
		line("Home", "zone:Internal", false, "tcp/22"),      // 18: zone target with ports vs 17: 17 wins on target
		line("Lab", "internet", true, "tcp/443"),            // 19
		line("zone:Internal", "internet", false, "tcp/443"), // 20: decides Home → internet
	)
	if got := lines(p.Untestable); !slices.Equal(got, []int{12, 13}) {
		t.Errorf("Untestable = %v", got)
	}
	if got := lines(p.Unused); !slices.Equal(got, []int{10, 16, 18}) {
		t.Errorf("Unused = %v", got)
	}
	if !slices.Contains(p.Uncovered, Pair{From: "Lab", To: "Home", IP: spec.IPv4}) || !slices.Contains(p.Uncovered, Pair{From: "IoT", To: "Lab", IP: spec.IPv4}) {
		t.Errorf("Uncovered = %v", p.Uncovered)
	}
	if got := testsOf(p, "IoT", "nas"); !slices.Equal(got, []string{"tcp/445 false@13"}) {
		t.Errorf("IoT → nas = %v", got)
	}
	if len(p.Conflicts) != 0 {
		t.Errorf("Conflicts = %v", p.Conflicts)
	}

	conflicting := build(line("Home,Lab", "zone:IoT", true), line("Lab", "zone:IoT", false))
	want := []Conflict{
		{From: "Lab", To: "IoT", Port: "tcp/22", Lines: []int{10, 11}},
		{From: "Lab", To: "IoT", Port: "tcp/random", Lines: []int{10, 11}},
	}
	if !slices.EqualFunc(conflicting.Conflicts, want, func(a, b Conflict) bool {
		return a.From == b.From && a.To == b.To && a.Port == b.Port && slices.Equal(a.Lines, b.Lines)
	}) {
		t.Errorf("Conflicts = %v", conflicting.Conflicts)
	}
}

func lines(es []spec.Expectation) []int {
	out := make([]int, len(es))
	for i, e := range es {
		out[i] = e.Line
	}
	return out
}

func TestWriteSections(t *testing.T) {
	p := build(
		line("zone:Internal", "zone:IoT", false),
		line("Home,Lab", "zone:IoT", true),
		line("tv", "nas", true, "tcp/445"),
		line("Lab", "zone:IoT", false),
	)
	var buf bytes.Buffer
	if err := Write(&buf, p); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		"tests from 3 networks\n",
		"from Home (VLAN 10, zone Internal)\n  → IoT  allow  line 11   tcp/22, tcp/random\n",
		"Not testable, the checker cannot send as a device:\n  line 12: tv → nas (tcp/445): allow\n",
		"Not covered, no line applies:\n  Home → Lab\n",
		"Never decides a test, more specific lines cover everything it applies to:\n  line 10: zone:Internal → zone:IoT: block\n",
		"Conflicts, equally specific lines disagree; make one of them more specific:\n  Lab → IoT tcp/22: lines 11, 13\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "from IoT") {
		t.Errorf("source without tests is listed:\n%s", out)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, fmt.Errorf("disk full") }

func TestWriteError(t *testing.T) {
	if err := Write(failingWriter{}, build(line("Home", "Lab", true))); err == nil {
		t.Fatal("want error")
	}
}

func TestIPv6(t *testing.T) {
	v4 := line("zone:Internal", "nas", true, "tcp/445")
	v4.IP = spec.IPv4
	v6 := line("Home", "gateway", true, "tcp/8443")
	v6.IP = spec.IPv6
	p := Build(&spec.Spec{
		Ports: []string{"tcp/22"},
		Networks: []spec.Network{
			{Name: "Home", VLAN: 10, Zone: "Internal", IPv6: true},
			{Name: "Lab", VLAN: 11, Zone: "Internal", IPv6: true},
			{Name: "Old", VLAN: 12, Zone: "Internal"},
		},
		Devices: []spec.Device{
			{Name: "nas", Addresses: []string{"192.0.2.5"}},
			{Name: "printer", Addresses: []string{"192.0.2.6", "2001:db8::6"}},
		},
		Expect: []spec.Expectation{
			{From: []string{"zone:Internal"}, To: []string{"zone:Internal", "gateway", "printer"}, Allow: true, Line: 10},
			{From: []string{"zone:Internal"}, To: []string{"gateway"}, Ports: []string{"tcp/8443"}, Allow: false, Line: 11},
			withLine(v4, 12), withLine(v6, 13),
		},
	})
	var got []string
	for _, tt := range p.Tests {
		if tt.From == "Home" {
			got = append(got, fmt.Sprintf("%s %s %t@%d", tt.Target(), tt.Port, tt.Allow, tt.Line))
		}
	}
	want := []string{
		"Lab tcp/22 true@10", "Lab (IPv6) tcp/22 true@10",
		"Old tcp/22 true@10",  // Old has no IPv6
		"nas tcp/445 true@12", // a device without an IPv6 address, and an IPv4 line
		"printer tcp/22 true@10", "printer (IPv6) tcp/22 true@10",
		"gateway tcp/22 true@10", "gateway tcp/8443 false@11",
		"gateway (IPv6) tcp/22 true@10", "gateway (IPv6) tcp/8443 true@13", // the IPv6 line is more specific
	}
	if !slices.Equal(got, want) {
		t.Errorf("tests from Home:\n got %q\nwant %q", got, want)
	}
	for _, tt := range p.Tests {
		if tt.From == "Old" && tt.IP == spec.IPv6 {
			t.Errorf("IPv6 test from a network without IPv6: %+v", tt)
		}
	}
	var buf bytes.Buffer
	if err := Write(&buf, p); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"26 tests (8 over IPv6) from 3 networks\n", "→ gateway (IPv6)  allow  line 13   tcp/8443"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("missing %q in\n%s", want, buf.String())
		}
	}
	if got, want := describe(v4), "zone:Internal → nas (tcp/445) IPv4 only: allow"; got != want {
		t.Errorf("describe = %q, want %q", got, want)
	}
}

func withLine(e spec.Expectation, n int) spec.Expectation {
	e.Line = n
	return e
}
