package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/larmic/fwcheck/internal/plan"
	"github.com/larmic/fwcheck/internal/spec"
)

// fakeSystem simulates the networks: every network has the address 10.0.<vlan>.2 and the
// gateway 10.0.<vlan>.1; outcomes decides what a probe to an address and port yields.
type fakeSystem struct {
	mu        sync.Mutex
	missing   map[int]bool
	outcomes  map[string]Outcome // "addr port" → outcome, default TimedOut
	listening []string           // "network port"
	allowed   func(netip.Addr) bool
	closed    int
	listenErr error
	resolved  netip.Addr
	probes    []string // "from → addr port"
}

func (f *fakeSystem) Network(name string, vlan int) (Network, error) {
	if f.missing[vlan] {
		return Network{}, errors.New("network namespace does not exist")
	}
	return Network{
		Name: name, VLAN: vlan,
		Addr:    netip.MustParseAddr(fmt.Sprintf("10.0.%d.2", vlan)),
		Gateway: netip.MustParseAddr(fmt.Sprintf("10.0.%d.1", vlan)),
	}, nil
}

func (f *fakeSystem) Listen(n Network, p Port, allowed func(netip.Addr) bool) (func() error, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listenErr != nil {
		return nil, f.listenErr
	}
	f.listening = append(f.listening, n.Name+" "+p.String())
	f.allowed = allowed
	return func() error { f.mu.Lock(); f.closed++; f.mu.Unlock(); return nil }, nil
}

func (f *fakeSystem) Probe(_ context.Context, from Network, p Port, addr netip.Addr) Outcome {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := addr.String() + " " + p.String()
	f.probes = append(f.probes, from.Name+" → "+key)
	if o, ok := f.outcomes[key]; ok {
		return o
	}
	return TimedOut
}

func (f *fakeSystem) Resolve(_ context.Context, host string) (netip.Addr, error) {
	if !f.resolved.IsValid() {
		return netip.Addr{}, errors.New("no such host " + host)
	}
	return f.resolved, nil
}

// desired is Home (VLAN 10) and IoT (VLAN 30) with a device nas, a MAC-only device ha and lines
// for every kind of target.
func desired() *spec.Spec {
	return &spec.Spec{
		Ports: []string{"tcp/443", "tcp/random"},
		Networks: []spec.Network{
			{Name: "Home", VLAN: 10, Zone: "Internal"},
			{Name: "IoT", VLAN: 30, Zone: "IoT"},
		},
		Devices: []spec.Device{
			{Name: "nas", Addresses: []string{"aa:bb:cc:dd:ee:ff", "10.0.10.20"}},
			{Name: "ha", Addresses: []string{"aa:bb:cc:dd:ee:01"}},
		},
		Expect: []spec.Expectation{
			{From: []string{"Home"}, To: []string{"IoT"}, Allow: true, Line: 1},
			{From: []string{"IoT"}, To: []string{"Home"}, Allow: false, Line: 2},
			{From: []string{"IoT"}, To: []string{"nas"}, Ports: []string{"tcp/445"}, Allow: false, Line: 3},
			{From: []string{"Home"}, To: []string{"nas"}, Ports: []string{"tcp/445", "udp/137"}, Allow: true, Line: 4},
			{From: []string{"IoT"}, To: []string{"gateway"}, Ports: []string{"udp/53"}, Allow: true, Line: 5},
			{From: []string{"Home"}, To: []string{"internet"}, Allow: true, Line: 6},
			{From: []string{"Home"}, To: []string{"ha"}, Ports: []string{"tcp/80"}, Allow: true, Line: 7},
		},
	}
}

func execute(t *testing.T, sys *fakeSystem, opts Options) []Result {
	t.Helper()
	s := desired()
	results, err := Run(context.Background(), sys, s, plan.Build(s), opts)
	if err != nil {
		t.Fatal(err)
	}
	return results
}

func find(t *testing.T, results []Result, from, to, port string) Result {
	t.Helper()
	i := slices.IndexFunc(results, func(r Result) bool { return r.From == from && r.To == to && r.Port.String() == port })
	if i < 0 {
		t.Fatalf("no result for %s → %s %s in %+v", from, to, port, results)
	}
	return results[i]
}

func TestRun(t *testing.T) {
	sys := &fakeSystem{
		resolved: netip.MustParseAddr("203.0.113.7"),
		outcomes: map[string]Outcome{
			"10.0.30.2 tcp/443":   Connected, // Home → IoT allowed and open
			"10.0.30.2 tcp/30000": TimedOut,  // Home → IoT random port dropped: fails
			"10.0.10.2 tcp/443":   Refused,   // IoT → Home rejected by the firewall: blocked
			"10.0.10.20 tcp/445":  Refused,   // nas answers a closed port: it was reached
			"10.0.30.1 udp/53":    Connected,
			"203.0.113.7 tcp/443": Connected,
		},
	}
	results := execute(t, sys, Options{RandomPort: 30000, Parallel: 4, Timeout: time.Second, InternetHost: "example.org"})

	tests := []struct {
		from, to, port string
		want           Status
		reason         string
	}{
		{"Home", "IoT", "tcp/443", Passed, ""},
		{"Home", "IoT", "tcp/30000", Failed, "expected allow, got timeout"},
		{"IoT", "Home", "tcp/443", Passed, ""}, // refused by the firewall before our test port
		{"IoT", "Home", "tcp/30000", Passed, ""},
		{"IoT", "nas", "tcp/445", Failed, "expected block, got refused"}, // a refusal from a device means it was reached
		{"Home", "nas", "tcp/445", Passed, ""},
		{"Home", "nas", "udp/137", Skipped, "UDP to a real target is only tested on port 53"},
		{"IoT", "gateway", "udp/53", Passed, ""},
		{"Home", "internet", "tcp/443", Passed, ""},
		{"Home", "internet", "tcp/30000", Skipped, "only tested on tcp/80 and tcp/443"},
		{"Home", "ha", "tcp/80", Skipped, "device has no IPv4 address"},
	}
	for _, tt := range tests {
		got := find(t, results, tt.from, tt.to, tt.port)
		if got.Status != tt.want || !strings.Contains(got.Reason, tt.reason) {
			t.Errorf("%s → %s %s = %v %q, want %v %q", tt.from, tt.to, tt.port, got.Status, got.Reason, tt.want, tt.reason)
		}
	}

	// results keep the order of the plan
	p := plan.Build(desired())
	for i, r := range results {
		if r.Test != p.Tests[i] {
			t.Fatalf("result %d is %+v, plan has %+v", i, r.Test, p.Tests[i])
		}
	}

	// one test port per target network and port, answering only the checker's own addresses
	slices.Sort(sys.listening)
	if want := []string{"Home tcp/30000", "Home tcp/443", "IoT tcp/30000", "IoT tcp/443"}; !slices.Equal(sys.listening, want) {
		t.Errorf("listening = %v, want %v", sys.listening, want)
	}
	if !sys.allowed(netip.MustParseAddr("10.0.30.2")) || !sys.allowed(netip.MustParseAddr("::ffff:10.0.10.2")) || sys.allowed(netip.MustParseAddr("10.0.30.99")) {
		t.Error("test ports must answer exactly the checker's own addresses")
	}
	if sys.closed != len(sys.listening) {
		t.Errorf("closed %d of %d test ports", sys.closed, len(sys.listening))
	}
}

func TestRunInternet(t *testing.T) {
	t.Run("every port", func(t *testing.T) {
		sys := &fakeSystem{resolved: netip.MustParseAddr("203.0.113.7"), outcomes: map[string]Outcome{"203.0.113.7 tcp/443": Connected}}
		results := execute(t, sys, Options{InternetHost: "example.org", InternetAll: true, RandomPort: 30000, Timeout: time.Second})
		if got := find(t, results, "Home", "internet", "tcp/30000"); got.Status != Failed || got.Reason != "expected allow, got timeout" {
			t.Errorf("%+v", got)
		}
		if got := find(t, results, "Home", "internet", "tcp/443"); got.Status != Passed {
			t.Errorf("%+v", got)
		}
	})
	t.Run("not configured", func(t *testing.T) {
		got := find(t, execute(t, &fakeSystem{}, Options{RandomPort: 30000, Timeout: time.Second}), "Home", "internet", "tcp/443")
		if got.Status != Skipped || !strings.Contains(got.Reason, "FWCHECK_INTERNET_HOST") {
			t.Errorf("%+v", got)
		}
	})
	t.Run("not resolvable", func(t *testing.T) {
		got := find(t, execute(t, &fakeSystem{}, Options{InternetHost: "nowhere.invalid", RandomPort: 30000, Timeout: time.Second}), "Home", "internet", "tcp/443")
		if got.Status != Skipped || !strings.Contains(got.Reason, "cannot resolve nowhere.invalid") {
			t.Errorf("%+v", got)
		}
	})
}

func TestRunWithoutGateway(t *testing.T) {
	sys := &noGateway{fakeSystem{}}
	s := desired()
	results, err := Run(context.Background(), sys, s, plan.Build(s), Options{RandomPort: 30000, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if got := find(t, results, "IoT", "gateway", "udp/53"); got.Status != Skipped || got.Reason != "no default gateway in this network" {
		t.Errorf("%+v", got)
	}
}

type noGateway struct{ fakeSystem }

func (n *noGateway) Network(name string, vlan int) (Network, error) {
	net, err := n.fakeSystem.Network(name, vlan)
	net.Gateway = netip.Addr{}
	return net, err
}

func TestRunErrors(t *testing.T) {
	s := desired()
	p := plan.Build(s)

	_, err := Run(context.Background(), &fakeSystem{missing: map[int]bool{10: true, 30: true}}, s, p, Options{})
	if err == nil || !strings.Contains(err.Error(), "cannot join any network, is fwcheck-netns.service running?") ||
		!strings.Contains(err.Error(), "Home (VLAN 10): network namespace does not exist") ||
		!strings.Contains(err.Error(), "IoT (VLAN 30)") {
		t.Errorf("no network joined: err = %v", err)
	}

	sys := &fakeSystem{listenErr: errors.New("address in use")}
	_, err = Run(context.Background(), sys, s, p, Options{RandomPort: 30000})
	if err == nil || !strings.Contains(err.Error(), "open test port") || len(sys.probes) != 0 {
		t.Errorf("listen error: err = %v, probes = %v", err, sys.probes)
	}
}

// TestRunSkipsNetworksNotJoined: a network without namespace (fwcheck netns leaves UniFi's default
// network out) is skipped, from it and to it, and everything else is still tested.
func TestRunSkipsNetworksNotJoined(t *testing.T) {
	sys := &fakeSystem{missing: map[int]bool{30: true}, outcomes: map[string]Outcome{"10.0.10.20 tcp/445": Refused}}
	s := desired()
	p := plan.Build(s)
	results, err := Run(context.Background(), sys, s, p, Options{RandomPort: 30000, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	const why = "IoT is not joined: network namespace does not exist"
	for _, r := range results {
		switch {
		case r.From == "IoT":
			if r.Status != Skipped || r.Reason != why {
				t.Errorf("IoT → %s %s: %v %q, want skipped: %s", r.To, r.Port, r.Status, r.Reason, why)
			}
		case r.To == "IoT":
			if r.Status != Skipped || r.Reason != why+" (no test port to connect to)" {
				t.Errorf("Home → IoT %s: %v %q, want skipped", r.Port, r.Status, r.Reason)
			}
		}
	}
	if got := find(t, results, "Home", "nas", "tcp/445"); got.Status != Passed {
		t.Errorf("Home → nas = %+v, want the other tests to run", got)
	}
	if slices.ContainsFunc(sys.listening, func(l string) bool { return strings.HasPrefix(l, "IoT ") }) {
		t.Errorf("a test port was opened in IoT: %v", sys.listening)
	}

	var buf bytes.Buffer
	if err := Write(&buf, p, results); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "\nfrom IoT (VLAN 30, zone IoT)\n  skip  all ") ||
		!strings.Contains(buf.String(), " tests from here: "+why+"\n") {
		t.Errorf("want one line for the tests from IoT:\n%s", buf.String())
	}
}

func TestWrite(t *testing.T) {
	sys := &fakeSystem{outcomes: map[string]Outcome{"10.0.30.2 tcp/443": Connected, "10.0.30.2 tcp/30000": Connected}}
	s := desired()
	p := plan.Build(s)
	results, err := Run(context.Background(), sys, s, p, Options{RandomPort: 30000, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := Write(&buf, p, results); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		"tests: ",
		"\nfrom Home (VLAN 10, zone Internal)\n",
		"  ok    → IoT       allow  tcp/443, tcp/30000\n",
		"  FAIL  → nas       allow  tcp/445: expected allow, got timeout (line 4)\n",
		"  skip  → internet  allow  tcp/443, tcp/30000: no internet target configured (FWCHECK_INTERNET_HOST) (line 6)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	passed, failed, skipped := Counts(results)
	if passed+failed+skipped != len(results) || failed == 0 || skipped == 0 {
		t.Errorf("Counts = %d %d %d", passed, failed, skipped)
	}
	if err := Write(failingWriter{}, p, results); err == nil {
		t.Error("want write error")
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestOutcomeString(t *testing.T) {
	for o, want := range map[Outcome]string{Connected: "connected", Refused: "refused", Unreachable: "unreachable", TimedOut: "timeout"} {
		if o.String() != want {
			t.Errorf("%d = %q", o, o.String())
		}
	}
}
