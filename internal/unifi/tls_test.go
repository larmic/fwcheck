package unifi

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// newTLSServer starts a TLS server with httptest's self-signed certificate, which is issued
// for example.com, 127.0.0.1 and ::1.
func newTLSServer(t *testing.T) (*httptest.Server, [sha256.Size]byte) {
	t.Helper()
	ts := httptest.NewTLSServer(&fakeAPI{})
	t.Cleanup(ts.Close)
	return ts, sha256.Sum256(ts.Certificate().Raw)
}

// consoleURL returns the server URL with the given host instead of 127.0.0.1.
func consoleURL(t *testing.T, ts *httptest.Server, host string) *url.URL {
	t.Helper()
	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	u.Host = host + ":" + u.Port()
	return u
}

func TestTLSConfig(t *testing.T) {
	ts, fp := newTLSServer(t)
	wrong := make([]byte, sha256.Size)
	trusted := x509.NewCertPool()
	trusted.AddCert(ts.Certificate())

	tests := []struct {
		name       string
		host       string
		pin        []byte
		roots      *x509.CertPool
		wantPinned bool // CertificateError because of a pin mismatch
		wantUntrus bool // CertificateError because the certificate is not trusted
	}{
		{name: "untrusted without pin", host: "127.0.0.1", wantUntrus: true},
		{name: "untrusted, issued for another name, without pin", host: "localhost", wantUntrus: true},
		{name: "pinned", host: "127.0.0.1", pin: fp[:]},
		{name: "pinned, issued for another name", host: "localhost", pin: fp[:]},
		{name: "wrong pin", host: "127.0.0.1", pin: wrong, wantPinned: true},
		{name: "trusted by the system", host: "127.0.0.1", roots: trusted},
		{name: "trusted by the system, but pin does not match", host: "127.0.0.1", roots: trusted, pin: wrong, wantPinned: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := consoleURL(t, ts, tt.host)
			cfg, err := tlsConfig(context.Background(), u, tt.pin, tt.roots)

			if tt.wantPinned || tt.wantUntrus {
				certErr, ok := errors.AsType[*CertificateError](err)
				if !ok {
					t.Fatalf("err = %v, want *CertificateError", err)
				}
				if certErr.Fingerprint != fp || certErr.Host != tt.host {
					t.Errorf("unexpected error details %+v", certErr)
				}
				if got := certErr.Pinned != nil; got != tt.wantPinned {
					t.Errorf("Pinned set = %v, want %v", got, tt.wantPinned)
				}
				if tt.wantUntrus && certErr.Reason == nil {
					t.Error("Reason is nil for an untrusted certificate")
				}
				if !strings.Contains(certErr.Error(), FormatFingerprint(fp[:])) {
					t.Errorf("message %q lacks the fingerprint", certErr.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("tlsConfig: %v", err)
			}

			// the returned configuration must verify real requests, nothing is skipped
			c := New(NewHTTPClient(5*time.Second, cfg), u, testKey)
			info, err := c.Info(context.Background())
			if err != nil {
				t.Fatalf("Info over the pinned connection: %v", err)
			}
			if info.ApplicationVersion == "" {
				t.Error("empty info")
			}
		})
	}
}

func TestTLSConfigDetectsSelfSigned(t *testing.T) {
	ts, _ := newTLSServer(t)
	_, err := tlsConfig(context.Background(), consoleURL(t, ts, "127.0.0.1"), nil, nil)
	certErr, ok := errors.AsType[*CertificateError](err)
	if !ok {
		t.Fatalf("err = %v", err)
	}
	if !certErr.SelfSigned {
		t.Error("SelfSigned = false for httptest's self-signed certificate")
	}
	// DNS names first, then IP addresses
	if names := strings.Join(certErr.Names, ","); !strings.HasPrefix(names, "example.com,") || !strings.HasSuffix(names, ",127.0.0.1,::1") {
		t.Errorf("Names = %v", certErr.Names)
	}
}

func TestPinnedConnectionRejectsOtherCertificate(t *testing.T) {
	ts, fp := newTLSServer(t)
	cfg, err := tlsConfig(context.Background(), consoleURL(t, ts, "127.0.0.1"), fp[:], nil)
	if err != nil {
		t.Fatal(err)
	}

	// another server on the same address with another self-signed certificate for the same names
	other := httptest.NewUnstartedServer(&fakeAPI{})
	other.TLS = &tls.Config{Certificates: []tls.Certificate{selfSigned(t, "example.com", "127.0.0.1")}}
	other.StartTLS()
	t.Cleanup(other.Close)

	_, err = New(NewHTTPClient(5*time.Second, cfg), consoleURL(t, other, "127.0.0.1"), testKey).Info(context.Background())
	if err == nil {
		t.Fatal("request to a server with another certificate succeeded")
	}

	// and asking again reports the new certificate as not matching the pin
	_, err = tlsConfig(context.Background(), consoleURL(t, other, "127.0.0.1"), fp[:], nil)
	if certErr, ok := errors.AsType[*CertificateError](err); !ok || certErr.Pinned == nil {
		t.Fatalf("err = %v, want pin mismatch", err)
	}
}

// selfSigned creates a self-signed certificate without the CA flag, like a UniFi console's.
func selfSigned(t *testing.T, dnsName, ip string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: dnsName},
		DNSNames:     []string{dnsName},
		IPAddresses:  []net.IP{net.ParseIP(ip)},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func TestTLSConfigWithConsoleLikeCertificate(t *testing.T) {
	ts := httptest.NewUnstartedServer(&fakeAPI{})
	cert := selfSigned(t, "unifi.local", "127.0.0.1")
	ts.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	fp := sha256.Sum256(cert.Certificate[0])

	_, err := tlsConfig(context.Background(), consoleURL(t, ts, "localhost"), nil, nil)
	certErr, ok := errors.AsType[*CertificateError](err)
	if !ok || !certErr.SelfSigned {
		t.Fatalf("err = %v, want self-signed certificate error", err)
	}

	u := consoleURL(t, ts, "localhost")
	cfg, err := tlsConfig(context.Background(), u, fp[:], nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ServerName != "unifi.local" {
		t.Errorf("ServerName = %q, want the name the certificate is issued for", cfg.ServerName)
	}
	if _, err := New(NewHTTPClient(5*time.Second, cfg), u, testKey).Info(context.Background()); err != nil {
		t.Fatalf("Info: %v", err)
	}
}

func TestTLSConfigConnectionErrors(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler()) // plain HTTP, no TLS
	t.Cleanup(ts.Close)
	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = TLSConfig(context.Background(), u, nil)
	if err == nil || !strings.Contains(err.Error(), "connect to "+u.Host) {
		t.Fatalf("err = %v", err)
	}
	if _, ok := errors.AsType[*CertificateError](err); ok {
		t.Error("connection error reported as certificate error")
	}

	u.Host = "127.0.0.1:1"
	if _, err := TLSConfig(context.Background(), u, nil); err == nil {
		t.Error("want error for closed port")
	}
}

func TestDefaultPort(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := TLSConfig(ctx, &url.URL{Scheme: "https", Host: "127.0.0.1"}, nil)
	if err == nil || !strings.Contains(err.Error(), "127.0.0.1:443") {
		t.Fatalf("err = %v, want it to name port 443", err)
	}
}
