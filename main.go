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
	"os/signal"
	"syscall"
	"time"

	"github.com/larmic/fwcheck/internal/export"
	"github.com/larmic/fwcheck/internal/unifi"
)

// version is set at build time via -ldflags "-X main.version=...".
var version = "dev"

const usage = `fwcheck checks a UniFi firewall against a desired state.

Usage:
  fwcheck <command>

Commands:
  export   Write the UniFi firewall configuration as a dated JSON snapshot
  draft    Derive a draft of the desired state (YAML) from the newest snapshot
  validate [file]
           Check a desired state file (default fwcheck.yaml) and report problems by line
  version  Print the version
  help     Show this help

Configuration is read from environment variables, see README.md.
`

// errUsage marks errors caused by a wrong command line.
var errUsage = errors.New("usage error")

// console is the terminal fwcheck talks to. Interactive is true only when a person can answer
// questions on In; prompts and hints go to Err, results to Out.
type console struct {
	In          io.Reader
	Interactive bool
	Out, Err    io.Writer
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	con := console{In: os.Stdin, Interactive: isTerminal(os.Stdin), Out: os.Stdout, Err: os.Stderr}
	err := run(ctx, os.Args[1:], os.Getenv, con, time.Now)
	stop()
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "fwcheck:", err)
		if errors.Is(err, errUsage) {
			os.Exit(2)
		}
		os.Exit(1)
	}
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
		return usageError(con.Err, "no command given")
	}

	switch cmd, rest := args[0], args[1:]; cmd {
	case "export":
		if len(rest) > 0 {
			return usageError(con.Err, "export takes no arguments")
		}
		return runExport(ctx, getenv, con, now)
	case "draft":
		if len(rest) > 0 {
			return usageError(con.Err, "draft takes no arguments")
		}
		return runDraft(getenv, con)
	case "validate":
		if len(rest) > 1 {
			return usageError(con.Err, "validate takes at most one file")
		}
		return runValidate(rest, con)
	case "version":
		_, err := fmt.Fprintln(con.Out, version)
		return err
	case "help", "-h", "-help", "--help":
		_, err := fmt.Fprint(con.Out, usage)
		return err
	default:
		return usageError(con.Err, fmt.Sprintf("unknown command %q", cmd))
	}
}

// usageError prints the usage to stderr and returns an error wrapping errUsage.
func usageError(stderr io.Writer, msg string) error {
	if _, err := fmt.Fprint(stderr, usage); err != nil {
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
