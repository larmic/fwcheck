package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"math/big"
	"net"
	"time"

	"github.com/larmic/fwcheck/internal/mqtt"
	"github.com/larmic/fwcheck/internal/plan"
	"github.com/larmic/fwcheck/internal/report"
	testrun "github.com/larmic/fwcheck/internal/run"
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

// runRun executes every test of the desired state once and prints the results. Failed tests
// make it fail, so a scheduler can see the outcome in the exit code.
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

	started := time.Now()
	results, err := testrun.Run(ctx, sys, s, p, testrun.Options{
		InternetHost: cfg.InternetHost,
		InternetAll:  cfg.InternetAll,
		RandomPort:   random,
		Parallel:     cfg.Parallel,
		Timeout:      cfg.Timeout,
		OnResult:     onResult,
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
		if err := reportMQTT(ctx, cfg.MQTT, results, started); err != nil {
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
func reportMQTT(ctx context.Context, cfg *mqttConfig, results []testrun.Result, started time.Time) error {
	passed, failed, skipped := testrun.Counts(results)
	summary := report.Summary{
		Passed: passed, Failed: failed, Skipped: skipped,
		Finished: time.Now(), Duration: time.Since(started), Version: version,
		NotPresent: testrun.NotPresent(results),
	}
	for _, r := range results {
		if r.Status == testrun.Failed {
			summary.Failures = append(summary.Failures, fmt.Sprintf("%s → %s %s: %s (line %d)", r.From, r.Target(), r.Port, r.Reason, r.Line))
		}
	}
	msgs, err := report.Messages(cfg.Topic, summary)
	if err != nil {
		return err
	}
	return publish(ctx, cfg.options(15*time.Second), msgs)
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
