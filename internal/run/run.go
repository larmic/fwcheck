// Package run executes the tests of a plan: it connects from every network the checker joins to
// every target and compares what happened with what the desired state expects. An allow test that
// failed can be run once more after a delay (Options.RetryDelay); a block test that failed never is.
//
// The network access itself is behind System, so the logic here runs and is tested without
// root and without a real network; the Linux implementation enters one network namespace per
// VLAN.
package run

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/larmic/fwcheck/internal/plan"
	"github.com/larmic/fwcheck/internal/spec"
)

// Outcome is what happened to one connection attempt.
type Outcome int

// The outcomes of a connection attempt.
const (
	Connected   Outcome = iota // the connection was established (TCP) or answered (UDP)
	Refused                    // the target or a firewall answered with a reset or port unreachable
	Unreachable                // network or host unreachable, e.g. a device that is offline
	TimedOut                   // no answer at all: dropped by a firewall
)

func (o Outcome) String() string {
	return [...]string{"connected", "refused", "unreachable", "timeout"}[o]
}

// Port is a resolved test port; tcp/random has a number by now.
type Port struct {
	Proto string // "tcp" or "udp"
	Num   int
}

func (p Port) String() string { return p.Proto + "/" + strconv.Itoa(p.Num) }

// Network is a network as the checker sees it from inside its VLAN.
type Network struct {
	Name    string
	VLAN    int
	Addr    netip.Addr   // the checker's own address in the VLAN
	Prefix  netip.Prefix // the subnet of the VLAN, as the checker's address shows it
	Iface   string       // the checker's interface in the VLAN
	Gateway netip.Addr   // the default gateway of the VLAN, i.e. the UniFi gateway
	// IPv6: the checker's global addresses (from SLAAC) and the IPv6 default gateway, usually
	// link-local with the interface as zone; none in a network without IPv6
	Addrs6   []netip.Addr
	Gateway6 netip.Addr
}

// System is the access to the networks.
type System interface {
	// Network describes the network the checker joins for the VLAN.
	Network(name string, vlan int) (Network, error)
	// Listen opens a test port in the network over IP version ip (spec.IPv4 or spec.IPv6),
	// answering only connections from allowed addresses.
	Listen(n Network, p Port, ip int, allowed func(netip.Addr) bool) (func() error, error)
	// Probe connects from the network to addr on port p.
	Probe(ctx context.Context, from Network, p Port, addr netip.Addr) Outcome
	// Resolve looks up the address of a host name for IP version ip.
	Resolve(ctx context.Context, host string, ip int) (netip.Addr, error)
	// Present asks with ARP inside the network whether addr answers there, i.e. whether a device
	// with that address is on; no firewall is in between. It gives up when ctx is done.
	Present(ctx context.Context, in Network, addr netip.Addr) (bool, error)
}

// Options configure a run.
type Options struct {
	InternetHost string        // target for tests to the internet; empty skips them
	InternetAll  bool          // test every port to the internet, not only tcp/80 and tcp/443
	RandomPort   int           // the port used for tcp/random and udp/random
	Parallel     int           // tests running at the same time
	Timeout      time.Duration // per connection attempt
	OnResult     func(Result)  // called after every test of the first pass, from several goroutines; nil for none
	// RetryDelay is how long to wait before the allow tests that failed run once more; 0 for no
	// retry. See Run.
	RetryDelay time.Duration
	// OnRetry is called before that wait with the number of tests to retry; nil for none.
	OnRetry func(n int, delay time.Duration)
}

// Status of a test after the run.
type Status int

// The statuses of a test.
const (
	Passed Status = iota
	Failed
	Skipped
)

// Result is a test of the plan with what happened.
type Result struct {
	plan.Test
	Port    Port // the resolved port
	Status  Status
	Outcome Outcome
	Reason  string // why a test failed or was skipped
	// NotPresent marks a test skipped because its target device did not answer in its own network
	NotPresent bool
	// Retried marks an allow test that failed at first and ran once more after Options.RetryDelay;
	// Status, Outcome and NotPresent are those of the retry
	Retried bool
}

// Run executes every test of p and returns the results in the order of the plan.
//
// A network the checker cannot join (no namespace, e.g. one fwcheck netns left out) does not stop
// the run: every test from it and to it is skipped, with the reason. Only when no network can be
// joined at all, Run fails before sending anything: then the setup is broken.
//
// With opts.RetryDelay, the allow tests that failed run once more after that delay, in a second pass
// that joins the networks, resolves the internet host and asks the devices anew: a short outage of
// the uplink, or a new IPv6 prefix after the provider's nightly reconnect, does not fail them, while a
// rule that really drops stays failed. A block test that failed is never retried: a packet that got
// through where it must not is a leak, whatever happens next. What the retry says is the result; a
// test that passed only on the retry is marked Retried and says so in its reason.
func Run(ctx context.Context, sys System, s *spec.Spec, p *plan.Plan, opts Options) ([]Result, error) {
	results, err := runOnce(ctx, sys, s, p.Tests, opts)
	if err != nil || opts.RetryDelay <= 0 {
		return results, err
	}
	var again []int
	for i, r := range results {
		if r.Status == Failed && r.Allow {
			again = append(again, i)
		}
	}
	if len(again) == 0 {
		return results, nil
	}
	if opts.OnRetry != nil {
		opts.OnRetry(len(again), opts.RetryDelay)
	}
	wait := time.NewTimer(opts.RetryDelay)
	defer wait.Stop()
	select {
	case <-ctx.Done():
		return results, nil // stopped while waiting: the first pass stands
	case <-wait.C:
	}

	tests := make([]plan.Test, len(again))
	for j, i := range again {
		tests[j] = results[i].Test
	}
	retryOpts := opts
	retryOpts.OnResult = nil // the progress counts the tests of the plan once
	second, err := runOnce(ctx, sys, s, tests, retryOpts)
	for j, i := range again {
		first := results[i].Reason
		if err != nil {
			why, _, _ := strings.Cut(err.Error(), "\n")
			results[i].Retried = true
			results[i].Reason = first + ", and the retry could not run: " + why
			continue
		}
		results[i] = second[j]
		results[i].Retried = true
		switch results[i].Status {
		case Passed:
			results[i].Reason = "passed on the retry, at first " + first
		case Failed:
			results[i].Reason += ", also on the retry"
		case Skipped: // e.g. the device went off in between: the reason of the retry says why
		}
	}
	return results, nil
}

// runOnce executes tests once and returns their results in the same order.
func runOnce(ctx context.Context, sys System, s *spec.Spec, tests []plan.Test, opts Options) ([]Result, error) {
	networks := make(map[string]Network, len(s.Networks))
	notJoined := make(map[string]string)
	var missing []string
	for _, n := range s.Networks {
		net, err := sys.Network(n.Name, n.VLAN)
		if err != nil {
			notJoined[n.Name] = fmt.Sprintf("%s is not joined: %v", n.Name, err)
			missing = append(missing, fmt.Sprintf("%s (VLAN %d): %v", n.Name, n.VLAN, err))
			continue
		}
		networks[n.Name] = net
	}
	if len(networks) == 0 && len(missing) > 0 {
		return nil, fmt.Errorf("cannot join any network, is fwcheck-netns.service running?\n  %s", strings.Join(missing, "\n  "))
	}

	r := &runner{
		sys: sys, opts: opts, networks: networks, notJoined: notJoined,
		devices: make(map[string]spec.Device), absent: make(map[string]string),
	}
	for _, d := range s.Devices {
		r.devices[d.Name] = d
	}
	r.resolveInternet(ctx, tests)
	r.checkPresence(ctx, tests)

	results := make([]Result, len(tests))
	for i, t := range tests {
		results[i] = Result{Test: t, Port: r.port(t.Port)}
	}
	closers, err := r.listen(results)
	defer func() {
		for _, c := range closers {
			_ = c() // best effort: the listeners only live for this run
		}
	}()
	if err != nil {
		return nil, err
	}

	sem := make(chan struct{}, max(1, opts.Parallel))
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			r.test(ctx, &results[i])
			if opts.OnResult != nil {
				opts.OnResult(results[i])
			}
		}()
	}
	wg.Wait()
	return results, nil
}

type runner struct {
	sys         System
	opts        Options
	networks    map[string]Network
	notJoined   map[string]string // network → why the checker could not join it
	devices     map[string]spec.Device
	absent      map[string]string  // device → why its tests are skipped: it did not answer in its network
	internet    map[int]netip.Addr // by IP version
	internetErr map[int]string
}

func (r *runner) resolveInternet(ctx context.Context, tests []plan.Test) {
	r.internet, r.internetErr = make(map[int]netip.Addr), make(map[int]string)
	for _, ip := range []int{spec.IPv4, spec.IPv6} {
		if !slices.ContainsFunc(tests, func(t plan.Test) bool { return t.To == spec.Internet && t.IP == ip }) {
			continue
		}
		if r.opts.InternetHost == "" {
			r.internetErr[ip] = "no internet target configured (FWCHECK_INTERNET_HOST)"
			continue
		}
		addr, err := r.sys.Resolve(ctx, r.opts.InternetHost, ip)
		if err != nil {
			r.internetErr[ip] = fmt.Sprintf("cannot resolve %s for IPv%d: %v", r.opts.InternetHost, ip, err)
			continue
		}
		r.internet[ip] = addr
	}
}

// checkPresence asks once per run, before any test, whether every device that is a target answers
// in its own network: with ARP from the checker's namespace in that network, so without the firewall
// in between. A device that does not answer is off or asleep; a test to it would time out whatever
// the firewall does, so it says nothing: its tests are skipped. A device in a network the checker
// does not join, or a check that fails, is tested as before.
func (r *runner) checkPresence(ctx context.Context, tests []plan.Test) {
	type check struct {
		device string
		addr   netip.Addr
		in     Network
	}
	var checks []check
	seen := make(map[string]bool)
	for _, t := range tests {
		if seen[t.To] {
			continue
		}
		seen[t.To] = true
		addr, ok := r.deviceAddr(t.To)
		if !ok {
			continue
		}
		for _, n := range r.networks {
			if n.Prefix.IsValid() && n.Prefix.Contains(addr) {
				checks = append(checks, check{t.To, addr, n})
				break
			}
		}
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, max(1, r.opts.Parallel))
	for _, c := range checks {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			checkCtx, cancel := context.WithTimeout(ctx, r.opts.Timeout)
			defer cancel()
			present, err := r.sys.Present(checkCtx, c.in, c.addr)
			if err != nil || present {
				return // tested as before: a failed check proves nothing
			}
			mu.Lock()
			r.absent[c.device] = fmt.Sprintf("%s does not answer in %s (ARP): off or asleep", c.device, c.in.Name)
			mu.Unlock()
		}()
	}
	wg.Wait()
}

// deviceAddr is the address a device is tested at: its first IPv4 address.
func (r *runner) deviceAddr(name string) (netip.Addr, bool) { return r.deviceAddrFor(name, spec.IPv4) }

// deviceAddrFor is the first address of a device for IP version ip.
func (r *runner) deviceAddrFor(name string, version int) (netip.Addr, bool) {
	d, ok := r.devices[name]
	if !ok {
		return netip.Addr{}, false
	}
	for _, a := range d.Addresses {
		if ip, err := netip.ParseAddr(a); err == nil && ip.Is4() == (version == spec.IPv4) && !ip.Is4In6() {
			return ip, true
		}
	}
	return netip.Addr{}, false
}

func (r *runner) port(s string) Port {
	proto, num, _ := strings.Cut(s, "/")
	n, err := strconv.Atoi(num)
	if err != nil { // random
		n = r.opts.RandomPort
	}
	return Port{Proto: proto, Num: n}
}

// listen opens a test port in every target network for every port tested there. Only the
// checker's own addresses are answered.
func (r *runner) listen(results []Result) ([]func() error, error) {
	own := make([]netip.Addr, 0, len(r.networks))
	for _, n := range r.networks {
		own = append(own, n.Addr)
		own = append(own, n.Addrs6...)
	}
	allowed := func(a netip.Addr) bool { return slices.Contains(own, a.Unmap().WithZone("")) }

	var closers []func() error
	opened := make(map[string]bool)
	for _, res := range results {
		target, ok := r.networks[res.To]
		key := res.Target() + " " + res.Port.String()
		if !ok || opened[key] || (res.IP == spec.IPv6 && len(target.Addrs6) == 0) {
			continue
		}
		opened[key] = true
		closeFn, err := r.sys.Listen(target, res.Port, ip(res.IP), allowed)
		if err != nil {
			return closers, fmt.Errorf("open test port %s in %s: %w", res.Port, res.Target(), err)
		}
		closers = append(closers, closeFn)
	}
	return closers, nil
}

// test runs one test and decides whether it passed.
func (r *runner) test(ctx context.Context, res *Result) {
	if reason, ok := r.notJoined[res.From]; ok {
		res.Status, res.Reason = Skipped, reason
		return
	}
	from := r.networks[res.From]
	if res.IP == spec.IPv6 && len(from.Addrs6) == 0 {
		res.Status, res.Reason = Skipped, fmt.Sprintf("the checker has no IPv6 address in %s (yet): is IPv6 on there, and did fwcheck netns run since?", res.From)
		return
	}
	addr, own, reason := r.target(from, res.To, res.Port, ip(res.IP))
	if reason != "" {
		res.Status, res.Reason = Skipped, reason
		return
	}
	if reason, ok := r.absent[res.To]; ok {
		res.Status, res.Reason, res.NotPresent = Skipped, reason, true
		return
	}

	probeCtx, cancel := context.WithTimeout(ctx, r.opts.Timeout)
	defer cancel()
	res.Outcome = r.sys.Probe(probeCtx, from, res.Port, addr)

	// To our own test port a refusal can only come from the firewall. A real target answers
	// a closed port with a refusal itself, so there it means the firewall let the packet pass.
	reached := res.Outcome == Connected || (!own && res.Outcome == Refused)
	switch {
	case reached == res.Allow:
		res.Status = Passed
	case res.Allow:
		res.Status, res.Reason = Failed, "expected allow, got "+res.Outcome.String()
	default:
		res.Status, res.Reason = Failed, "expected block, got "+res.Outcome.String()
	}
}

// ip is the IP version of a test; a test from before IPv6 is IPv4.
func ip(version int) int {
	if version == spec.IPv6 {
		return spec.IPv6
	}
	return spec.IPv4
}

// target resolves the address of a test target for IP version ip. own is true for networks,
// where the checker answers itself.
func (r *runner) target(from Network, to string, p Port, version int) (addr netip.Addr, own bool, skip string) {
	if version == spec.IPv6 {
		return r.target6(from, to, p)
	}
	if n, ok := r.networks[to]; ok {
		return n.Addr, true, ""
	}
	if reason, ok := r.notJoined[to]; ok {
		return netip.Addr{}, false, reason + " (no test port to connect to)"
	}
	if p.Proto == "udp" && p.Num != 53 {
		return netip.Addr{}, false, "UDP to a real target is only tested on port 53 (DNS), nothing else answers reliably"
	}
	switch to {
	case spec.Gateway:
		if !from.Gateway.IsValid() {
			return netip.Addr{}, false, "no default gateway in this network"
		}
		return from.Gateway, false, ""
	case spec.Internet:
		return r.internetAddr(p, spec.IPv4)
	}
	if ip, ok := r.deviceAddr(to); ok {
		return ip, false, ""
	}
	return netip.Addr{}, false, "device has no IPv4 address; resolving MAC addresses via UniFi is not supported yet"
}

// target6 is target over IPv6.
func (r *runner) target6(from Network, to string, p Port) (addr netip.Addr, own bool, skip string) {
	if n, ok := r.networks[to]; ok {
		if len(n.Addrs6) == 0 {
			return netip.Addr{}, false, fmt.Sprintf("the checker has no IPv6 address in %s (yet) (no test port to connect to)", to)
		}
		return n.Addrs6[0], true, ""
	}
	if reason, ok := r.notJoined[to]; ok {
		return netip.Addr{}, false, reason + " (no test port to connect to)"
	}
	if p.Proto == "udp" && p.Num != 53 {
		return netip.Addr{}, false, "UDP to a real target is only tested on port 53 (DNS), nothing else answers reliably"
	}
	switch to {
	case spec.Gateway:
		if !from.Gateway6.IsValid() {
			return netip.Addr{}, false, "no IPv6 default gateway in this network"
		}
		return from.Gateway6, false, ""
	case spec.Internet:
		return r.internetAddr(p, spec.IPv6)
	}
	if ip, ok := r.deviceAddrFor(to, spec.IPv6); ok {
		return ip, false, ""
	}
	return netip.Addr{}, false, "device has no IPv6 address"
}

func (r *runner) internetAddr(p Port, version int) (netip.Addr, bool, string) {
	if reason := r.internetErr[version]; reason != "" {
		return netip.Addr{}, false, reason
	}
	// a web server answers on these two and drops the rest, which would look like the firewall
	if !r.opts.InternetAll && (p.Proto != "tcp" || (p.Num != 80 && p.Num != 443)) {
		return netip.Addr{}, false, "the internet host is only tested on tcp/80 and tcp/443 (FWCHECK_INTERNET_PORTS)"
	}
	return r.internet[version], false, ""
}
