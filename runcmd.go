package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/larmic/fwcheck/internal/mqtt"
	"github.com/larmic/fwcheck/internal/plan"
	"github.com/larmic/fwcheck/internal/report"
	testrun "github.com/larmic/fwcheck/internal/run"
	"github.com/larmic/fwcheck/internal/spec"
)

// newSystem is the access to the networks; tests replace it.
var newSystem = testrun.NewSystem

// publish sends messages to an MQTT broker; tests replace it.
var publish = mqtt.Publish

// runLockDir is locked by every run, so two never use the namespaces at once: the directory of
// the named network namespaces (ip netns, fwcheck-netns.service). Tests replace it.
var runLockDir = "/run/netns"

// runLockWait is how long a run of the timer waits for another run, e.g. one by hand; a person
// at a terminal is told right away instead.
var runLockWait = 15 * time.Minute

// runRun executes every test of the desired state and prints the results; without a terminal, allow
// tests that failed run once more after FWCHECK_RUN_RETRY_DELAY. Failed tests make it fail, so a scheduler can see the
// outcome in the exit code.
func runRun(ctx context.Context, args []string, getenv func(string) string, con console) error {
	cfg, err := loadRunConfig(getenv)
	if err != nil {
		return err
	}
	file, s, err := loadSpec("run", args, con)
	if err != nil {
		return err
	}
	p := plan.Build(s)
	if len(p.Conflicts) > 0 {
		return fmt.Errorf("run: %s has %d conflict(s), see fwcheck plan", file, len(p.Conflicts))
	}
	wait := runLockWait
	if con.ErrTerminal {
		wait = 0
	}
	unlock, err := testrun.Lock(runLockDir, wait, func() {
		_, _ = fmt.Fprintln(con.Err, "waiting for another fwcheck run to finish")
	})
	if errors.Is(err, testrun.ErrBusy) {
		return errors.New("run: another fwcheck run is running, e.g. the one of the timer " +
			"(systemctl status fwcheck.service); try again when it is done")
	}
	if err != nil {
		return fmt.Errorf("run: %w", err)
	}
	defer unlock()

	sys, err := newSystem(cfg.NetnsPrefix)
	if err != nil {
		return fmt.Errorf("run: %w", err)
	}
	random, err := randomPort()
	if err != nil {
		return fmt.Errorf("run: %w", err)
	}

	// what is going on: a progress line for a person at a terminal, one line for a log
	var progress *testrun.Progress
	var onResult func(testrun.Result)
	if con.ErrTerminal {
		progress = testrun.NewProgress(con.Err, len(p.Tests), time.Now)
		onResult = progress.Done
	} else if _, err := fmt.Fprintf(con.Err, "running %d tests from %d networks\n", len(p.Tests), len(s.Networks)); err != nil {
		return fmt.Errorf("run: %w", err)
	}

	// a person at a terminal, e.g. while working on the file, gets the result now; the timer waits
	// out a short outage of the uplink before it reports
	retryDelay := cfg.RetryDelay
	if con.ErrTerminal {
		retryDelay = 0
	}

	started := time.Now()
	results, err := testrun.Run(ctx, sys, s, p, testrun.Options{
		InternetHost: cfg.InternetHost,
		InternetAll:  cfg.InternetAll,
		RandomPort:   random,
		Parallel:     cfg.Parallel,
		Timeout:      cfg.Timeout,
		OnResult:     onResult,
		RetryDelay:   retryDelay,
		OnRetry: func(n int, delay time.Duration) {
			// best effort: the line only tells why the run takes longer
			_, _ = fmt.Fprintf(con.Err, "%d allow test(s) failed, running them once more in %s (FWCHECK_RUN_RETRY_DELAY)\n", n, delay)
		},
	})
	if progress != nil {
		progress.Clear()
	}
	if err != nil {
		return fmt.Errorf("run: %w", err)
	}
	if _, err := fmt.Fprintf(con.Out, "%s: ", file); err != nil {
		return fmt.Errorf("run: %w", err)
	}
	if err := testrun.Write(con.Out, p, results); err != nil {
		return fmt.Errorf("run: %w", err)
	}
	var errs []error
	if _, failed, _ := testrun.Counts(results); failed > 0 {
		errs = append(errs, fmt.Errorf("run: %d test(s) failed", failed))
	}
	switch {
	case cfg.MQTT != nil && cfg.Report:
		if err := reportMQTT(ctx, cfg.MQTT, p, results, started, con.Err); err != nil {
			errs = append(errs, fmt.Errorf("run: report to MQTT: %w", err))
		}
	case cfg.MQTT != nil:
		// a run by hand, e.g. while the desired state is still being worked on: no alarm in Home Assistant
		if _, err := fmt.Fprintln(con.Err, "not reported to Home Assistant: only runs with FWCHECK_MQTT_REPORT=on report, as the timer does"); err != nil {
			errs = append(errs, fmt.Errorf("run: %w", err))
		}
	}
	return errors.Join(errs...)
}

// reportMQTT sends the result to the MQTT broker, for Home Assistant. A broker that cannot be
// reached is an error: otherwise nobody would notice that Home Assistant gets no results.
//
// Which networks it reported is remembered in reportStateDir, so the next report removes the entity
// of a network that left the file. Failing to read or write that only warns on stderr: the report
// itself arrived, and a unit without StateDirectory must not fail every run for it.
func reportMQTT(ctx context.Context, cfg *mqttConfig, p *plan.Plan, results []testrun.Result, started time.Time, warn io.Writer) error {
	passed, failed, skipped := testrun.Counts(results)
	summary := report.Summary{
		Passed: passed, Failed: failed, Skipped: skipped,
		Finished: time.Now(), Duration: time.Since(started), Version: version,
		NotPresent: testrun.NotPresent(results),
	}
	for _, r := range results {
		line := fmt.Sprintf("%s → %s %s: %s (line %d)", r.From, r.Target(), r.Port, r.Reason, r.Line)
		switch {
		case r.Status == testrun.Failed:
			summary.Failures = append(summary.Failures, line)
		case r.Status == testrun.Passed && r.Retried:
			summary.Recovered = append(summary.Recovered, line)
		}
	}
	msgs, err := report.Messages(cfg.Topic, summary)
	if err != nil {
		return err
	}
	networks := reportNetworks(p, results)
	vlans := make([]int, len(networks))
	for i, n := range networks {
		vlans[i] = n.VLAN
	}
	// the networks an earlier run reported: those no longer in the file lose their entity
	earlier, err := readReported(reportStateDir)
	if err != nil {
		_, _ = fmt.Fprintf(warn, "warning: %v; entities of networks no longer in the file stay in Home Assistant\n", err)
	}
	perNetwork, err := report.NetworkMessages(cfg.Topic, version, networks, earlier)
	if err != nil {
		return err
	}
	if err := publish(ctx, cfg.options(15*time.Second), append(msgs, perNetwork...)); err != nil {
		return err
	}
	if err := writeReported(reportStateDir, vlans); err != nil {
		_, _ = fmt.Fprintf(warn, "warning: %v (is StateDirectory=fwcheck in fwcheck.service?); the next report cannot remove networks that leave the file\n", err)
	}
	return nil
}

// reportNetworks is the result per source network, with the rows of the output.
func reportNetworks(p *plan.Plan, results []testrun.Result) []report.Network {
	networks := make([]report.Network, 0, len(p.Sources))
	for _, src := range p.Sources {
		n := report.Network{Name: src.Name, VLAN: src.VLAN, Zone: src.Zone, Status: "ok"}
		for _, r := range testrun.Rows(results, src.Name) {
			expect := "block"
			if r.Allow {
				expect = "allow"
			}
			n.Rows = append(n.Rows, report.Row{
				To: r.To, IP: ipVersion(r.IP), Expect: expect, Status: r.Status.String(),
				Ports: r.Ports, Reason: r.Reason, Line: r.Line,
			})
			switch r.Status {
			case testrun.Passed:
				n.Passed += len(r.Ports)
				if r.Retried {
					n.Recovered += len(r.Ports)
				}
			case testrun.Failed:
				n.Failed += len(r.Ports)
			case testrun.Skipped:
				n.Skipped += len(r.Ports)
			}
		}
		switch {
		case n.Failed > 0:
			n.Status = "failed"
		case n.Passed == 0:
			n.Status = "skipped" // e.g. a network the checker does not join
		}
		networks = append(networks, n)
	}
	return networks
}

func ipVersion(ip int) int {
	if ip == spec.IPv6 {
		return spec.IPv6
	}
	return spec.IPv4
}

// reportStateDir keeps what the last report sent, so the next one can remove what is gone:
// the StateDirectory of fwcheck.service. Tests replace it.
var reportStateDir = "/var/lib/fwcheck"

// reportedFile lists the VLANs whose networks the last report to Home Assistant had an entity for.
const reportedFile = "mqtt-networks.json"

// readReported returns the VLANs of the last report; none if there was none yet.
func readReported(dir string) ([]int, error) {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", dir, err)
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(reportedFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the networks of the last report: %w", err)
	}
	var vlans []int
	if err := json.Unmarshal(data, &vlans); err != nil {
		return nil, fmt.Errorf("read the networks of the last report: %s: %w", filepath.Join(dir, reportedFile), err)
	}
	return vlans, nil
}

// writeReported remembers the VLANs of this report for the next one.
func writeReported(dir string, vlans []int) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("remember the reported networks: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("remember the reported networks: %w", err)
	}
	defer func() { _ = root.Close() }()
	data, err := json.Marshal(vlans)
	if err != nil {
		return fmt.Errorf("remember the reported networks: %w", err)
	}
	if err := root.WriteFile(reportedFile, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("remember the reported networks: %w", err)
	}
	return nil
}

// options are the connection options of the broker.
func (cfg *mqttConfig) options(timeout time.Duration) mqtt.Options {
	opts := mqtt.Options{
		Addr: cfg.Addr, Username: cfg.Username, Password: cfg.Password,
		ClientID: "fwcheck-" + report.NodeID(cfg.Topic), Timeout: timeout,
	}
	if cfg.TLS {
		host, _, _ := net.SplitHostPort(cfg.Addr)
		opts.TLS = &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	}
	return opts
}

// randomPort picks the port for tcp/random and udp/random, once per run, from 20000-59999:
// above the well-known and registered ports most services use, below the ephemeral range.
func randomPort() (int, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(40000))
	if err != nil {
		return 0, fmt.Errorf("pick random port: %w", err)
	}
	return 20000 + int(n.Int64()), nil
}
