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
	resolved6 netip.Addr
	ipv6      map[int]bool    // VLANs where the checker has IPv6
	probes    []string        // "from → addr port"
	absent    map[string]bool // addresses that do not answer ARP
	presentEr error           // the error of every presence check
	asked     []string        // "network addr" of every presence check
	prefix6   string          // of the checker's IPv6 addresses, default 2001:db8
}

func (f *fakeSystem) Network(name string, vlan int) (Network, error) {
	if f.missing[vlan] {
		return Network{}, errors.New("network namespace does not exist")
	}
	n := Network{
		Name: name, VLAN: vlan,
		Addr:    netip.MustParseAddr(fmt.Sprintf("10.0.%d.2", vlan)),
		Prefix:  netip.MustParsePrefix(fmt.Sprintf("10.0.%d.0/24", vlan)),
		Gateway: netip.MustParseAddr(fmt.Sprintf("10.0.%d.1", vlan)),
	}
	if f.ipv6[vlan] {
		prefix := f.prefix6
		if prefix == "" {
			prefix = "2001:db8"
		}
		n.Addrs6 = []netip.Addr{netip.MustParseAddr(fmt.Sprintf("%s:%d::2", prefix, vlan))}
		n.Gateway6 = netip.MustParseAddr(fmt.Sprintf("fe80::1%%fwc%d", vlan))
	}
	return n, nil
}

func (f *fakeSystem) Listen(n Network, p Port, ip int, allowed func(netip.Addr) bool) (func() error, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listenErr != nil {
		return nil, f.listenErr
	}
	key := n.Name + " " + p.String()
	if ip == spec.IPv6 {
		key += " IPv6"
	}
	f.listening = append(f.listening, key)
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

func (f *fakeSystem) Present(_ context.Context, in Network, addr netip.Addr) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, in.Name+" "+addr.String())
	return !f.absent[addr.String()], f.presentEr
}

func (f *fakeSystem) Resolve(_ context.Context, host string, ip int) (netip.Addr, error) {
	addr := f.resolved
	if ip == spec.IPv6 {
		addr = f.resolved6
	}
	if !addr.IsValid() {
		return netip.Addr{}, errors.New("no such host " + host)
	}
	return addr, nil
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

// TestRunPresence: a device that does not answer ARP in its own network is off or asleep; its tests are
// skipped, block ones included, since a timeout would say nothing about the firewall.
func TestRunPresence(t *testing.T) {
	s := desired()
	s.Devices = append(s.Devices, spec.Device{Name: "printer", Addresses: []string{"10.0.30.40"}}, spec.Device{Name: "far", Addresses: []string{"192.0.2.9"}})
	s.Expect = append(s.Expect,
		spec.Expectation{From: []string{"Home"}, To: []string{"printer"}, Ports: []string{"tcp/631"}, Allow: true, Line: 8},
		spec.Expectation{From: []string{"Home"}, To: []string{"printer"}, Ports: []string{"tcp/80"}, Allow: false, Line: 9},
		spec.Expectation{From: []string{"Home"}, To: []string{"far"}, Ports: []string{"tcp/22"}, Allow: false, Line: 10},
	)
	p := plan.Build(s)

	t.Run("off", func(t *testing.T) {
		sys := &fakeSystem{absent: map[string]bool{"10.0.30.40": true}, outcomes: map[string]Outcome{"10.0.10.20 tcp/445": Refused}}
		results, err := Run(context.Background(), sys, s, p, Options{RandomPort: 30000, Parallel: 2, Timeout: time.Second})
		if err != nil {
			t.Fatal(err)
		}
		const why = "printer does not answer in IoT (ARP): off or asleep"
		for _, port := range []string{"tcp/631", "tcp/80"} {
			if got := find(t, results, "Home", "printer", port); got.Status != Skipped || got.Reason != why || !got.NotPresent {
				t.Errorf("Home → printer %s = %+v, want skipped: %s", port, got, why)
			}
		}
		if got := find(t, results, "Home", "nas", "tcp/445"); got.Status != Passed || got.NotPresent {
			t.Errorf("Home → nas = %+v, want tested: it answers", got)
		}
		if got := find(t, results, "Home", "far", "tcp/22"); got.Status != Passed {
			t.Errorf("Home → far = %+v, want tested as before: no network of the checker holds it", got)
		}
		if slices.ContainsFunc(sys.probes, func(p string) bool { return strings.Contains(p, "10.0.30.40") }) {
			t.Errorf("probed a device that is not there: %v", sys.probes)
		}
		// asked once per device, in its own network; never for networks, the gateway or the internet
		slices.Sort(sys.asked)
		if want := []string{"Home 10.0.10.20", "IoT 10.0.30.40"}; !slices.Equal(sys.asked, want) {
			t.Errorf("asked = %v, want %v", sys.asked, want)
		}
		if got := NotPresent(results); !slices.Equal(got, []string{"printer"}) {
			t.Errorf("NotPresent = %v", got)
		}
		var buf bytes.Buffer
		if err := Write(&buf, p, results); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(buf.String(), " skipped\nnot present, their tests skipped: printer\n") {
			t.Errorf("want the devices not present below the counts:\n%s", buf.String())
		}
	})
	t.Run("check fails", func(t *testing.T) {
		sys := &fakeSystem{absent: map[string]bool{"10.0.30.40": true}, presentEr: errors.New("arp socket: operation not permitted")}
		results, err := Run(context.Background(), sys, s, p, Options{RandomPort: 30000, Timeout: time.Second})
		if err != nil {
			t.Fatal(err)
		}
		if got := find(t, results, "Home", "printer", "tcp/631"); got.Status != Failed || got.NotPresent {
			t.Errorf("Home → printer = %+v, want tested as before: a failed check proves nothing", got)
		}
		if len(NotPresent(results)) != 0 {
			t.Errorf("NotPresent = %v", NotPresent(results))
		}
	})
}

func TestRunIPv6(t *testing.T) {
	s := &spec.Spec{
		Ports: []string{"tcp/443"},
		Networks: []spec.Network{
			{Name: "Home", VLAN: 10, Zone: "Internal", IPv6: true},
			{Name: "IoT", VLAN: 30, Zone: "IoT", IPv6: true},
			{Name: "Lab", VLAN: 40, Zone: "Lab", IPv6: true}, // IPv6 in the file, but not in the namespace
		},
		Devices: []spec.Device{{Name: "printer", Addresses: []string{"10.0.10.30", "2001:db8:10::30"}}},
		Expect: []spec.Expectation{
			{From: []string{"Home"}, To: []string{"IoT", "Lab", "gateway", "internet", "printer"}, Allow: true, Line: 1},
			{From: []string{"IoT", "Lab"}, To: []string{"Home"}, Allow: false, Line: 2},
		},
	}
	sys := &fakeSystem{
		ipv6:      map[int]bool{10: true, 30: true},
		resolved:  netip.MustParseAddr("203.0.113.7"),
		resolved6: netip.MustParseAddr("2001:db8:ff::7"),
		outcomes: map[string]Outcome{
			"10.0.30.2 tcp/443":       Connected,
			"2001:db8:30::2 tcp/443":  TimedOut, // IPv6 is dropped where IPv4 passes: fails
			"fe80::1%fwc10 tcp/443":   Connected,
			"2001:db8:ff::7 tcp/443":  Connected,
			"2001:db8:10::30 tcp/443": Connected,
			"10.0.10.1 tcp/443":       Connected,
			"203.0.113.7 tcp/443":     Connected,
			"10.0.10.30 tcp/443":      Connected,
			"2001:db8:10::2 tcp/443":  Connected, // IoT → Home over IPv6 passes: fails
		},
	}
	results, err := Run(context.Background(), sys, s, plan.Build(s), Options{Parallel: 2, Timeout: time.Second, InternetHost: "example.org"})
	if err != nil {
		t.Fatal(err)
	}
	get := func(from, target string) Result {
		t.Helper()
		i := slices.IndexFunc(results, func(r Result) bool { return r.From == from && r.Target() == target })
		if i < 0 {
			t.Fatalf("no result for %s → %s", from, target)
		}
		return results[i]
	}
	for _, tt := range []struct {
		from, target string
		want         Status
		reason       string
	}{
		{"Home", "IoT", Passed, ""},
		{"Home", "IoT (IPv6)", Failed, "expected allow, got timeout"},
		{"Home", "Lab (IPv6)", Skipped, "no IPv6 address in Lab"},
		{"Home", "gateway (IPv6)", Passed, ""},
		{"Home", "internet (IPv6)", Passed, ""},
		{"Home", "printer (IPv6)", Passed, ""},
		{"IoT", "Home (IPv6)", Failed, "expected block, got connected"},
		{"Lab", "Home", Passed, ""},
		{"Lab", "Home (IPv6)", Skipped, "the checker has no IPv6 address in Lab"},
	} {
		got := get(tt.from, tt.target)
		if got.Status != tt.want || !strings.Contains(got.Reason, tt.reason) {
			t.Errorf("%s → %s = %v %q, want %v %q", tt.from, tt.target, got.Status, got.Reason, tt.want, tt.reason)
		}
	}
	var out bytes.Buffer
	if err := Write(&out, plan.Build(s), results); err != nil {
		t.Fatal(err)
	}
	if head, _, _ := strings.Cut(out.String(), "\n"); head != "14 tests (7 over IPv6): 9 passed, 3 failed, 2 skipped" {
		t.Errorf("first line = %q", head)
	}
	slices.Sort(sys.listening)
	want := []string{"Home tcp/443", "Home tcp/443 IPv6", "IoT tcp/443", "IoT tcp/443 IPv6", "Lab tcp/443"}
	if !slices.Equal(sys.listening, want) {
		t.Errorf("listening = %v, want %v", sys.listening, want)
	}
	if !sys.allowed(netip.MustParseAddr("2001:db8:30::2")) || sys.allowed(netip.MustParseAddr("2001:db8:30::99")) {
		t.Error("test ports must answer exactly the checker's own addresses, IPv6 included")
	}

	// a host without an IPv6 address skips only the IPv6 tests to the internet
	sys.resolved6 = netip.Addr{}
	results, err = Run(context.Background(), sys, s, plan.Build(s), Options{Parallel: 2, Timeout: time.Second, InternetHost: "example.org"})
	if err != nil {
		t.Fatal(err)
	}
	if got := get("Home", "internet (IPv6)"); got.Status != Skipped || !strings.Contains(got.Reason, "cannot resolve example.org for IPv6") {
		t.Errorf("internet (IPv6) = %v %q", got.Status, got.Reason)
	}
	if got := get("Home", "internet"); got.Status != Passed {
		t.Errorf("internet = %v %q", got.Status, got.Reason)
	}
}

// TestRunRetry: with a retry delay the allow tests that failed run once more, in a second pass that
// joins the networks anew; a block test that failed is a leak and never runs again.
func TestRunRetry(t *testing.T) {
	// the first pass: Home → IoT tcp/443 passes; Home → IoT tcp/30000, Home → nas tcp/445 and IoT →
	// gateway udp/53 fail as allow; IoT → Home tcp/443 fails as block (it connects: a leak)
	first := func() *fakeSystem {
		return &fakeSystem{outcomes: map[string]Outcome{"10.0.30.2 tcp/443": Connected, "10.0.10.2 tcp/443": Connected}}
	}
	type want struct {
		from, to, port string
		status         Status
		retried        bool
		reason         string // exact
	}
	tests := []struct {
		name    string
		delay   time.Duration
		cancel  bool              // the run is stopped while it waits
		between func(*fakeSystem) // what changes before the retry
		retries int               // tests announced to OnRetry
		want    []want
	}{
		{
			name: "no retry without a delay", retries: 0,
			want: []want{
				{"Home", "IoT", "tcp/30000", Failed, false, "expected allow, got timeout"},
				{"IoT", "gateway", "udp/53", Failed, false, "expected allow, got timeout"},
			},
		},
		{
			name: "allow tests run once more, block tests never", delay: time.Millisecond, retries: 3,
			between: func(f *fakeSystem) {
				f.outcomes["10.0.30.2 tcp/30000"] = Connected
				f.outcomes["10.0.10.20 tcp/445"] = Refused // nas answers a closed port: reached
				f.outcomes["10.0.10.2 tcp/443"] = Refused  // the leak is closed again, too late
			},
			want: []want{
				{"Home", "IoT", "tcp/443", Passed, false, ""},
				{"Home", "IoT", "tcp/30000", Passed, true, "passed on the retry, at first expected allow, got timeout"},
				{"Home", "nas", "tcp/445", Passed, true, "passed on the retry, at first expected allow, got timeout"},
				{"IoT", "gateway", "udp/53", Failed, true, "expected allow, got timeout, also on the retry"},
				{"IoT", "Home", "tcp/443", Failed, false, "expected block, got connected"},
			},
		},
		{
			name: "a device that went off is skipped", delay: time.Millisecond, retries: 3,
			between: func(f *fakeSystem) { f.absent = map[string]bool{"10.0.10.20": true} },
			want: []want{
				{"Home", "nas", "tcp/445", Skipped, true, "nas does not answer in Home (ARP): off or asleep"},
			},
		},
		{
			name: "the retry cannot join any network", delay: time.Millisecond, retries: 3,
			between: func(f *fakeSystem) { f.missing = map[int]bool{10: true, 30: true} },
			want: []want{
				{"Home", "IoT", "tcp/30000", Failed, true, "expected allow, got timeout, and the retry could not run: cannot join any network, is fwcheck-netns.service running?"},
			},
		},
		{
			name: "stopped while waiting: the first pass stands", delay: time.Hour, cancel: true, retries: 3,
			want: []want{
				{"Home", "IoT", "tcp/30000", Failed, false, "expected allow, got timeout"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sys := first()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			announced := 0
			var progress int
			s := desired()
			results, err := Run(ctx, sys, s, plan.Build(s), Options{
				RandomPort: 30000, Timeout: time.Second, RetryDelay: tt.delay,
				OnResult: func(Result) { sys.mu.Lock(); progress++; sys.mu.Unlock() },
				OnRetry: func(n int, delay time.Duration) {
					announced = n
					if delay != tt.delay {
						t.Errorf("OnRetry delay = %v, want %v", delay, tt.delay)
					}
					if tt.between != nil {
						tt.between(sys)
					}
					if tt.cancel {
						cancel()
					}
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if announced != tt.retries {
				t.Errorf("OnRetry announced %d tests, want %d", announced, tt.retries)
			}
			if progress != len(results) {
				t.Errorf("OnResult called %d times, want once per test of the plan (%d)", progress, len(results))
			}
			for _, w := range tt.want {
				got := find(t, results, w.from, w.to, w.port)
				if got.Status != w.status || got.Retried != w.retried || got.Reason != w.reason {
					t.Errorf("%s → %s %s = %v retried %v %q, want %v retried %v %q",
						w.from, w.to, w.port, got.Status, got.Retried, got.Reason, w.status, w.retried, w.reason)
				}
			}
			if n := Recovered(results); tt.name == "allow tests run once more, block tests never" && n != 2 {
				t.Errorf("Recovered = %d, want 2", n)
			}
			// a block test that failed is probed once, however the run goes on
			leak := 0
			for _, p := range sys.probes {
				if p == "IoT → 10.0.10.2 tcp/443" {
					leak++
				}
			}
			if leak != 1 {
				t.Errorf("IoT → Home tcp/443 probed %d times, want once", leak)
			}
		})
	}
}

// TestRunRetryNewPrefix: the provider's nightly reconnect brings a new IPv6 prefix; the retry joins
// the networks anew, so it tests from and to the new addresses instead of the old ones.
func TestRunRetryNewPrefix(t *testing.T) {
	s := &spec.Spec{
		Ports:    []string{"tcp/443"},
		Networks: []spec.Network{{Name: "Home", VLAN: 10, Zone: "Internal", IPv6: true}, {Name: "IoT", VLAN: 30, Zone: "IoT", IPv6: true}},
		Expect:   []spec.Expectation{{From: []string{"Home"}, To: []string{"IoT"}, Allow: true, Line: 1}},
	}
	sys := &fakeSystem{
		ipv6:     map[int]bool{10: true, 30: true},
		outcomes: map[string]Outcome{"10.0.30.2 tcp/443": Connected, "2001:db8:30::2 tcp/443": TimedOut},
	}
	p := plan.Build(s)
	results, err := Run(context.Background(), sys, s, p, Options{
		Timeout: time.Second, RetryDelay: time.Millisecond,
		OnRetry: func(int, time.Duration) {
			sys.prefix6 = "2001:db9"
			sys.outcomes["2001:db9:30::2 tcp/443"] = Connected
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Write(&out, p, results); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"2 tests (1 over IPv6): 2 passed (1 on the retry), 0 failed, 0 skipped\n",
		"  ok    → IoT (IPv6)  allow  tcp/443: passed on the retry, at first expected allow, got timeout (line 1)\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in\n%s", want, out.String())
		}
	}
	if !slices.Contains(sys.probes, "Home → 2001:db9:30::2 tcp/443") {
		t.Errorf("probes = %v, want the retry to the new address", sys.probes)
	}
}
