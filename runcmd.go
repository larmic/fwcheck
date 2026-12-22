package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"time"

	"github.com/larmic/fwcheck/internal/plan"
	testrun "github.com/larmic/fwcheck/internal/run"
)

// newSystem is the access to the networks; tests replace it.
var newSystem = testrun.NewSystem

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

	results, err := testrun.Run(ctx, sys, s, p, testrun.Options{
		InternetHost: cfg.InternetHost,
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
	if _, failed, _ := testrun.Counts(results); failed > 0 {
		return fmt.Errorf("run: %d test(s) failed", failed)
	}
	return nil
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
