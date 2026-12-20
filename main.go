// Command fwcheck checks a UniFi firewall against a desired state.
//
// For now it implements `fwcheck export`, which writes the firewall configuration of a
// UniFi console as a dated JSON snapshot.
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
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
  version  Print the version
  help     Show this help

Configuration is read from environment variables, see README.md.
`

// errUsage marks errors caused by a wrong command line.
var errUsage = errors.New("usage error")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr, time.Now)
	stop()
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "fwcheck:", err)
		if errors.Is(err, errUsage) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer, now func() time.Time) error {
	if len(args) == 0 {
		return usageError(stderr, "no command given")
	}

	switch cmd, rest := args[0], args[1:]; cmd {
	case "export":
		if len(rest) > 0 {
			return usageError(stderr, "export takes no arguments")
		}
		return runExport(ctx, getenv, stdout, now)
	case "version":
		_, err := fmt.Fprintln(stdout, version)
		return err
	case "help", "-h", "-help", "--help":
		_, err := fmt.Fprint(stdout, usage)
		return err
	default:
		return usageError(stderr, fmt.Sprintf("unknown command %q", cmd))
	}
}

// usageError prints the usage to stderr and returns an error wrapping errUsage.
func usageError(stderr io.Writer, msg string) error {
	if _, err := fmt.Fprint(stderr, usage); err != nil {
		return fmt.Errorf("%w: %s (print usage: %w)", errUsage, msg, err)
	}
	return fmt.Errorf("%w: %s", errUsage, msg)
}

func runExport(ctx context.Context, getenv func(string) string, stdout io.Writer, now func() time.Time) error {
	cfg, err := loadExportConfig(getenv)
	if err != nil {
		return err
	}

	tlsCtx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	tlsConfig, err := unifi.TLSConfig(tlsCtx, cfg.ConsoleURL, cfg.CertPin)
	cancel()
	if err != nil {
		if certErr, ok := errors.AsType[*unifi.CertificateError](err); ok {
			return errors.New(certificateHint(certErr))
		}
		return fmt.Errorf("export: %w", err)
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
	_, err = fmt.Fprintln(stdout, dir)
	return err
}

// certificateHint explains a certificate that is not trusted yet and gives the configuration
// line that trusts it. fwcheck never trusts a certificate without that line.
func certificateHint(e *unifi.CertificateError) string {
	var b strings.Builder
	issued := strings.Join(e.Names, ", ")
	if e.Pinned != nil {
		fmt.Fprintf(&b, "the certificate of %s has changed.\n\n", e.Host)
		fmt.Fprintf(&b, "  pinned:    %s\n", unifi.FormatFingerprint(e.Pinned))
		fmt.Fprintf(&b, "  presented: %s (issued for %s)\n\n", unifi.FormatFingerprint(e.Fingerprint[:]), issued)
		b.WriteString("If you replaced the certificate of your console on purpose, update this line in your\n" +
			"configuration (.env). Otherwise someone may be intercepting the connection.\n\n")
	} else {
		kind := "not trusted by this system"
		if e.SelfSigned {
			kind = "self-signed"
		}
		fmt.Fprintf(&b, "the certificate of %s is %s and issued for %s.\n", e.Host, kind, issued)
		b.WriteString("This is normal for a UniFi console without its own certificate.\n\n")
		fmt.Fprintf(&b, "  fingerprint: %s\n\n", unifi.FormatFingerprint(e.Fingerprint[:]))
		fmt.Fprintf(&b, "To be sure, compare it with the fingerprint your browser shows for https://%s.\n", e.Host)
		b.WriteString("To trust this certificate, add this line to your configuration (.env) and run again:\n\n")
	}
	fmt.Fprintf(&b, "  FWCHECK_UNIFI_CERT_FINGERPRINT=%s", strings.ToUpper(hex.EncodeToString(e.Fingerprint[:])))
	return b.String()
}
