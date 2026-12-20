package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/larmic/fwcheck/internal/unifi"
)

// trustedTLSConfig returns the TLS configuration for the console. A certificate that is neither
// trusted by the system nor pinned is only accepted when a person confirms it in a terminal;
// without a terminal, or for a certificate that differs from the pinned one, fwcheck stops
// before anything is sent and explains what to do.
func trustedTLSConfig(ctx context.Context, cfg exportConfig, con console) (*tls.Config, error) {
	tlsConfig, err := probeTLS(ctx, cfg, cfg.CertPin)
	if err == nil {
		return tlsConfig, nil
	}
	certErr, ok := errors.AsType[*unifi.CertificateError](err)
	if !ok {
		return nil, fmt.Errorf("export: %w", err)
	}
	if certErr.Pinned != nil {
		// never ask here: a habitual "y" must not override a changed certificate
		return nil, errors.New(changedHint(certErr))
	}
	notTrusted := errors.New(unknownHint(certErr) +
		"To trust this certificate, add this line to your configuration (.env) and run again:\n\n" +
		pinLine(certErr))
	if !con.Interactive {
		return nil, notTrusted
	}

	trust, answered, err := confirm(con, unknownHint(certErr)+"Trust this certificate and continue? [y/N] ")
	if err != nil {
		return nil, err
	}
	if !answered {
		// nobody typed anything: explain how to trust the certificate without a terminal
		return nil, notTrusted
	}
	if !trust {
		return nil, fmt.Errorf("certificate of %s not trusted, nothing was sent", certErr.Host)
	}

	// Pin exactly the certificate the person just confirmed. Should the console present another
	// one now, this fails like any pin mismatch.
	tlsConfig, err = probeTLS(ctx, cfg, certErr.Fingerprint[:])
	if err != nil {
		if certErr, ok := errors.AsType[*unifi.CertificateError](err); ok {
			return nil, errors.New(changedHint(certErr))
		}
		return nil, fmt.Errorf("export: %w", err)
	}
	if _, err := fmt.Fprintf(con.Err, "\nTo not be asked again, add this line to your configuration (.env):\n\n%s\n\n", pinLine(certErr)); err != nil {
		return nil, fmt.Errorf("print hint: %w", err)
	}
	return tlsConfig, nil
}

func probeTLS(ctx context.Context, cfg exportConfig, pin []byte) (*tls.Config, error) {
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	return unifi.TLSConfig(ctx, cfg.ConsoleURL, pin)
}

// confirm prints question to con.Err and reports whether the answer is yes. answered is false
// when the input ended without any answer (not even an empty line).
func confirm(con console, question string) (yes, answered bool, err error) {
	if _, err := fmt.Fprint(con.Err, question); err != nil {
		return false, false, fmt.Errorf("print question: %w", err)
	}
	answer, err := bufio.NewReader(con.In).ReadString('\n')
	if errors.Is(err, io.EOF) && answer == "" {
		_, _ = fmt.Fprintln(con.Err)
		return false, false, nil
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return false, false, fmt.Errorf("read answer: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return true, true, nil
	default:
		return false, true, nil
	}
}

// unknownHint describes a certificate that is not trusted yet.
func unknownHint(e *unifi.CertificateError) string {
	kind := "not trusted by this system"
	if e.SelfSigned {
		kind = "self-signed"
	}
	return fmt.Sprintf("the certificate of %s is %s and issued for %s.\n", e.Host, kind, strings.Join(e.Names, ", ")) +
		"This is normal for a UniFi console without its own certificate.\n\n" +
		fmt.Sprintf("  fingerprint: %s\n\n", unifi.FormatFingerprint(e.Fingerprint[:])) +
		fmt.Sprintf("To be sure, compare it with the fingerprint your browser shows for https://%s.\n", e.Host)
}

// changedHint describes a certificate that differs from the pinned one.
func changedHint(e *unifi.CertificateError) string {
	return fmt.Sprintf("the certificate of %s has changed.\n\n", e.Host) +
		fmt.Sprintf("  pinned:    %s\n", unifi.FormatFingerprint(e.Pinned)) +
		fmt.Sprintf("  presented: %s (issued for %s)\n\n", unifi.FormatFingerprint(e.Fingerprint[:]), strings.Join(e.Names, ", ")) +
		"If you replaced the certificate of your console on purpose, update this line in your\n" +
		"configuration (.env). Otherwise someone may be intercepting the connection.\n\n" +
		pinLine(e)
}

// pinLine is the configuration line that trusts the presented certificate.
func pinLine(e *unifi.CertificateError) string {
	return "  FWCHECK_UNIFI_CERT_FINGERPRINT=" + strings.ToUpper(hex.EncodeToString(e.Fingerprint[:]))
}
