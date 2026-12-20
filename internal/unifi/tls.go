package unifi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// CertificateError reports a server certificate that cannot be trusted without the user's
// consent: either it is not trusted by the system and no fingerprint is pinned, or it does
// not match the pinned fingerprint.
type CertificateError struct {
	Host        string   // host of the console URL
	Names       []string // names the certificate is issued for
	SelfSigned  bool
	Fingerprint [sha256.Size]byte // SHA-256 of the presented certificate
	Pinned      []byte            // the pinned fingerprint, nil if none
	Reason      error             // why the system does not trust it, nil if it does
}

func (e *CertificateError) Error() string {
	if e.Pinned != nil {
		return fmt.Sprintf("certificate of %s does not match the pinned fingerprint: got %s, pinned %s",
			e.Host, FormatFingerprint(e.Fingerprint[:]), FormatFingerprint(e.Pinned))
	}
	return fmt.Sprintf("certificate of %s is not trusted (%v), fingerprint %s",
		e.Host, e.Reason, FormatFingerprint(e.Fingerprint[:]))
}

func (e *CertificateError) Unwrap() error { return e.Reason }

// FormatFingerprint formats a fingerprint as colon separated upper case hex, like browsers and openssl.
func FormatFingerprint(fp []byte) string {
	parts := make([]string, len(fp))
	for i, b := range fp {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

// TLSConfig returns the TLS configuration for the console at consoleURL.
//
// It connects once to read the certificate the console presents; nothing is sent over this
// connection. Without a pin, a certificate the system trusts is used as usual and any other
// certificate results in a *CertificateError. With a pin (the SHA-256 fingerprint of the
// console's certificate), exactly that certificate is accepted, also when it is self-signed or
// issued for another name (a UniFi console ships with a self-signed certificate for unifi.local),
// and every later connection is fully verified against it.
func TLSConfig(ctx context.Context, consoleURL *url.URL, pin []byte) (*tls.Config, error) {
	return tlsConfig(ctx, consoleURL, pin, nil)
}

// tlsConfig is TLSConfig with the root certificates to trust (nil: the system's).
func tlsConfig(ctx context.Context, consoleURL *url.URL, pin []byte, roots *x509.CertPool) (*tls.Config, error) {
	host := consoleURL.Hostname()
	port := consoleURL.Port()
	if port == "" {
		port = "443"
	}

	cert, reason, err := presentedCertificate(ctx, net.JoinHostPort(host, port), host, roots)
	if err != nil {
		return nil, err
	}
	certErr := &CertificateError{
		Host:        host,
		Names:       certNames(cert),
		SelfSigned:  isSelfSigned(cert),
		Fingerprint: sha256.Sum256(cert.Raw),
		Reason:      reason,
	}

	if pin == nil {
		if reason != nil {
			return nil, certErr
		}
		return &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}, nil
	}
	if !bytes.Equal(certErr.Fingerprint[:], pin) {
		certErr.Pinned = bytes.Clone(pin)
		return nil, certErr
	}

	// Trust exactly the pinned certificate. Its name is checked against the console host if it
	// is issued for it, otherwise against a name it is issued for.
	serverName := host
	if cert.VerifyHostname(host) != nil {
		if len(certErr.Names) == 0 {
			return nil, fmt.Errorf("pinned certificate of %s is not issued for any name", host)
		}
		serverName = certErr.Names[0]
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool, ServerName: serverName}, nil
}

// presentedCertificate performs a TLS handshake with full verification and returns the leaf
// certificate the server presented. If the system does not trust it, the certificate is taken
// from the verification error and the error is returned as reason.
func presentedCertificate(ctx context.Context, addr, host string, roots *x509.CertPool) (*x509.Certificate, error, error) {
	d := tls.Dialer{Config: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host, RootCAs: roots}}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err == nil {
		defer func() { _ = conn.Close() }()
		state := conn.(*tls.Conn).ConnectionState()
		return state.PeerCertificates[0], nil, nil
	}
	var verr *tls.CertificateVerificationError
	if errors.As(err, &verr) && len(verr.UnverifiedCertificates) > 0 {
		return verr.UnverifiedCertificates[0], verr.Err, nil
	}
	return nil, nil, fmt.Errorf("connect to %s: %w", addr, err)
}

func certNames(cert *x509.Certificate) []string {
	names := append([]string{}, cert.DNSNames...)
	for _, ip := range cert.IPAddresses {
		names = append(names, ip.String())
	}
	return names
}

func isSelfSigned(cert *x509.Certificate) bool {
	// CheckSignatureFrom would also require the CA flag, which console certificates lack.
	return bytes.Equal(cert.RawIssuer, cert.RawSubject) &&
		cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature) == nil
}
