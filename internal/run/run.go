// Package run executes the tests of a plan once: it connects from every network the checker
// joins to every target and compares what happened with what the desired state expects.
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
	Addr    netip.Addr // the checker's own address in the VLAN
	Gateway netip.Addr // the default gateway of the VLAN, i.e. the UniFi gateway
}

// System is the access to the networks.
type System interface {
	// Network describes the network the checker joins for the VLAN.
	Network(name string, vlan int) (Network, error)
	// Listen opens a test port in the network, answering only connections from allowed addresses.
	Listen(n Network, p Port, allowed func(netip.Addr) bool) (func() error, error)
	// Probe connects from the network to addr on port p.
	Probe(ctx context.Context, from Network, p Port, addr netip.Addr) Outcome
	// Resolve looks up a host name.
	Resolve(ctx context.Context, host string) (netip.Addr, error)
}

// Options configure a run.
type Options struct {
	InternetHost string        // target for tests to the internet; empty skips them
	InternetAll  bool          // test every port to the internet, not only tcp/80 and tcp/443
	RandomPort   int           // the port used for tcp/random and udp/random
	Parallel     int           // tests running at the same time
	Timeout      time.Duration // per connection attempt
	OnResult     func(Result)  // called after every test, from several goroutines; nil for none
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
}

// Run executes every test of p once and returns the results in the order of the plan.
//
// A network the checker cannot join (no namespace, e.g. one fwcheck netns left out) does not stop
// the run: every test from it and to it is skipped, with the reason. Only when no network can be
// joined at all, Run fails before sending anything: then the setup is broken.
func Run(ctx context.Context, sys System, s *spec.Spec, p *plan.Plan, opts Options) ([]Result, error) {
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

	r := &runner{sys: sys, opts: opts, networks: networks, notJoined: notJoined, devices: make(map[string]spec.Device)}
	for _, d := range s.Devices {
		r.devices[d.Name] = d
	}
	r.resolveInternet(ctx)

	results := make([]Result, len(p.Tests))
	for i, t := range p.Tests {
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
	internet    netip.Addr
	internetErr string
}

func (r *runner) resolveInternet(ctx context.Context) {
	if r.opts.InternetHost == "" {
		r.internetErr = "no internet target configured (FWCHECK_INTERNET_HOST)"
		return
	}
	addr, err := r.sys.Resolve(ctx, r.opts.InternetHost)
	if err != nil {
		r.internetErr = fmt.Sprintf("cannot resolve %s: %v", r.opts.InternetHost, err)
		return
	}
	r.internet = addr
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
	}
	allowed := func(a netip.Addr) bool { return slices.Contains(own, a.Unmap()) }

	var closers []func() error
	opened := make(map[string]bool)
	for _, res := range results {
		target, ok := r.networks[res.To]
		key := res.To + " " + res.Port.String()
		if !ok || opened[key] {
			continue
		}
		opened[key] = true
		closeFn, err := r.sys.Listen(target, res.Port, allowed)
		if err != nil {
			return closers, fmt.Errorf("open test port %s in %s: %w", res.Port, res.To, err)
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
	addr, own, reason := r.target(from, res.To, res.Port)
	if reason != "" {
		res.Status, res.Reason = Skipped, reason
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

// target resolves the address of a test target. own is true for networks, where the checker
// answers itself.
func (r *runner) target(from Network, to string, p Port) (addr netip.Addr, own bool, skip string) {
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
		if r.internetErr != "" {
			return netip.Addr{}, false, r.internetErr
		}
		// a web server answers on these two and drops the rest, which would look like the firewall
		if !r.opts.InternetAll && (p.Proto != "tcp" || (p.Num != 80 && p.Num != 443)) {
			return netip.Addr{}, false, "the internet host is only tested on tcp/80 and tcp/443 (FWCHECK_INTERNET_PORTS)"
		}
		return r.internet, false, ""
	}
	for _, a := range r.devices[to].Addresses {
		if ip, err := netip.ParseAddr(a); err == nil && ip.Is4() {
			return ip, false, ""
		}
	}
	return netip.Addr{}, false, "device has no IPv4 address; resolving MAC addresses via UniFi is not supported yet"
}
