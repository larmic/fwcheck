// Command fwcheck checks a UniFi firewall against a desired state.
//
// `fwcheck export` writes the firewall configuration of a UniFi console as a dated JSON
// snapshot; `fwcheck draft` derives a first desired state (YAML) from the newest snapshot;
// `fwcheck validate` checks a desired state file.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/larmic/fwcheck/internal/configfile"
	"github.com/larmic/fwcheck/internal/export"
	"github.com/larmic/fwcheck/internal/unifi"
)

// version is set at build time via -ldflags "-X main.version=...".
var version = "dev"

// errUsage marks errors caused by a wrong command line.
var errUsage = errors.New("usage error")

// console is the terminal fwcheck talks to. Interactive is true only when a person can answer
// questions on In; prompts and hints go to Err, results to Out. ErrTerminal is true when a person
// watches Err, so a progress line may rewrite itself there; under cron or systemd it is a log.
type console struct {
	In          io.Reader
	Interactive bool
	ErrTerminal bool
	Out, Err    io.Writer
	Echo        func(on bool) error // turns the echo of typed characters off and on, for a password; nil if it cannot
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	con := console{In: os.Stdin, Interactive: isTerminal(os.Stdin), ErrTerminal: isTerminal(os.Stderr), Out: os.Stdout, Err: os.Stderr}
	if con.Interactive {
		con.Echo = echo
	}
	err := run(ctx, os.Args[1:], envWithFile(os.Getenv, configfile.Read, os.Stderr), con, time.Now)
	stop()
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "fwcheck:", err)
		if errors.Is(err, errUsage) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

// echo turns the echo of the terminal on stdin on or off, with stty, which every Linux and macOS has.
func echo(on bool) error {
	cmd := exec.CommandContext(context.Background(), "stty", "-echo")
	if on {
		cmd = exec.CommandContext(context.Background(), "stty", "echo")
	}
	cmd.Stdin = os.Stdin
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("stty: %w", err)
	}
	return nil
}

// isTerminal reports whether a person can type into f: a character device other than
// os.DevNull. Under cron or systemd stdin is a pipe or os.DevNull, both are not terminals.
func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err != nil || !os.SameFile(fi, null)
}

func run(ctx context.Context, args []string, getenv func(string) string, con console, now func() time.Time) error {
	if len(args) == 0 {
		return usageError(con.Err, usage(), "no command given")
	}
	name, rest := args[0], args[1:]
	if isHelpFlag(name) {
		return printHelp(con.Out, usage())
	}
	cmd, ok := findCommand(name)
	if !ok {
		return usageError(con.Err, usage(), fmt.Sprintf("unknown command %q", name))
	}
	arg, hasArg := firstArg(rest)
	if hasArg && isHelpFlag(arg) {
		return printHelp(con.Out, cmd.usage())
	}
	if len(rest) > cmd.maxArgs {
		return usageError(con.Err, cmd.usage(), fmt.Sprintf("too many arguments for %s", name))
	}
	if cmd.name == "help" {
		if !hasArg {
			return printHelp(con.Out, usage())
		}
		topic, ok := findCommand(arg)
		if !ok {
			return usageError(con.Err, usage(), fmt.Sprintf("unknown command %q", arg))
		}
		return printHelp(con.Out, topic.usage())
	}
	return cmd.run(ctx, rest, getenv, con, now)
}

func firstArg(args []string) (string, bool) {
	for _, a := range args {
		return a, true
	}
	return "", false
}

// usageError prints the usage text to stderr and returns an error wrapping errUsage.
func usageError(stderr io.Writer, text, msg string) error {
	if _, err := fmt.Fprint(stderr, text); err != nil {
		return fmt.Errorf("%w: %s (print usage: %w)", errUsage, msg, err)
	}
	return fmt.Errorf("%w: %s", errUsage, msg)
}

func runExport(ctx context.Context, getenv func(string) string, con console, now func() time.Time) error {
	cfg, err := loadExportConfig(getenv)
	if err != nil {
		return err
	}

	tlsConfig, err := trustedTLSConfig(ctx, cfg, con)
	if err != nil {
		return err
	}

	client := unifi.New(unifi.NewHTTPClient(cfg.Timeout, tlsConfig), cfg.ConsoleURL, cfg.APIKey)
	dir, err := export.Run(ctx, client, export.Options{
		Site:       cfg.Site,
		OutDir:     cfg.OutDir,
		Console:    cfg.ConsoleURL.String(),
		Version:    version,
		ExportedAt: now(),
	})
	if err != nil {
		return fmt.Errorf("export: %w", err)
	}
	_, err = fmt.Fprintln(con.Out, dir)
	return err
}
