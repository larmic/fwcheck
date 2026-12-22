package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type exportConfig struct {
	ConsoleURL *url.URL
	APIKey     string
	CertPin    []byte // SHA-256 fingerprint of the console certificate, nil if not pinned
	Site       string
	Timeout    time.Duration
	OutDir     string
}

// loadExportConfig reads the configuration of `fwcheck export` from environment variables:
//
//	FWCHECK_UNIFI_URL      URL of the UniFi console, e.g. https://192.168.1.1 (required, https)
//	FWCHECK_UNIFI_API_KEY  API key of the UniFi Network Integration API (required)
//	FWCHECK_UNIFI_CERT_FINGERPRINT  SHA-256 fingerprint of the console certificate to trust (optional)
//	FWCHECK_UNIFI_SITE     site ID, internal reference or name (default "default")
//	FWCHECK_UNIFI_TIMEOUT  timeout per API request (default "30s")
//	FWCHECK_EXPORT_DIR     directory the snapshots are written to (default "export")
//
// Keep README.md in sync with this list.
func loadExportConfig(getenv func(string) string) (exportConfig, error) {
	cfg := exportConfig{
		APIKey:  getenv("FWCHECK_UNIFI_API_KEY"),
		Site:    envOr(getenv, "FWCHECK_UNIFI_SITE", "default"),
		Timeout: 30 * time.Second,
		OutDir:  envOr(getenv, "FWCHECK_EXPORT_DIR", "export"),
	}
	var errs []error

	if raw := getenv("FWCHECK_UNIFI_URL"); raw == "" {
		errs = append(errs, errors.New("FWCHECK_UNIFI_URL is required"))
	} else if u, err := url.ParseRequestURI(raw); err != nil || u.Scheme != "https" || u.Host == "" {
		errs = append(errs, fmt.Errorf("FWCHECK_UNIFI_URL %q is not an absolute https URL", raw))
	} else if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		errs = append(errs, errors.New("FWCHECK_UNIFI_URL must not contain credentials, a query or a fragment"))
	} else {
		cfg.ConsoleURL = u
	}

	if cfg.APIKey == "" {
		errs = append(errs, errors.New("FWCHECK_UNIFI_API_KEY is required"))
	}

	if raw := getenv("FWCHECK_UNIFI_CERT_FINGERPRINT"); raw != "" {
		pin, err := parseFingerprint(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("FWCHECK_UNIFI_CERT_FINGERPRINT: %w", err))
		} else {
			cfg.CertPin = pin
		}
	}

	if raw := getenv("FWCHECK_UNIFI_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("FWCHECK_UNIFI_TIMEOUT %q is not a positive duration", raw))
		} else {
			cfg.Timeout = d
		}
	}

	return cfg, errors.Join(errs...)
}

// parseFingerprint accepts a SHA-256 fingerprint as hex, with or without colons, in any case.
func parseFingerprint(raw string) ([]byte, error) {
	b, err := hex.DecodeString(strings.ReplaceAll(strings.TrimSpace(raw), ":", ""))
	if err != nil || len(b) != sha256.Size {
		return nil, fmt.Errorf("%q is not a SHA-256 fingerprint (64 hex digits)", raw)
	}
	return b, nil
}

func envOr(getenv func(string) string, key, fallback string) string {
	if v := getenv(key); v != "" {
		return v
	}
	return fallback
}

type draftConfig struct {
	ExportDir string
}

// loadDraftConfig reads the configuration of `fwcheck draft` from environment variables:
//
//	FWCHECK_EXPORT_DIR  directory with the snapshots; the newest is used (default "export")
//
// Keep README.md in sync with this list.
func loadDraftConfig(getenv func(string) string) draftConfig {
	return draftConfig{ExportDir: envOr(getenv, "FWCHECK_EXPORT_DIR", "export")}
}

type netnsConfig struct {
	ExportDir   string
	NetnsPrefix string
}

// loadNetnsConfig reads the configuration of `fwcheck netns` from environment variables:
//
//	FWCHECK_EXPORT_DIR    directory with the snapshots; the newest is used (default "export")
//	FWCHECK_NETNS_PREFIX  prefix of the network namespace per VLAN (default "fwcheck-vlan")
//
// Keep README.md in sync with this list.
func loadNetnsConfig(getenv func(string) string) netnsConfig {
	return netnsConfig{
		ExportDir:   envOr(getenv, "FWCHECK_EXPORT_DIR", "export"),
		NetnsPrefix: envOr(getenv, "FWCHECK_NETNS_PREFIX", "fwcheck-vlan"),
	}
}

type runConfig struct {
	NetnsPrefix  string
	InternetHost string
	Timeout      time.Duration
	Parallel     int
}

// loadRunConfig reads the configuration of `fwcheck run` from environment variables:
//
//	FWCHECK_NETNS_PREFIX   prefix of the network namespace per VLAN (default "fwcheck-vlan" → fwcheck-vlan5)
//	FWCHECK_INTERNET_HOST  host for tests to the internet; unset skips them (no default: nothing is sent to third parties)
//	FWCHECK_RUN_TIMEOUT    timeout per connection attempt (default "3s")
//	FWCHECK_RUN_PARALLEL   connection attempts at the same time (default 16)
//
// Keep README.md in sync with this list.
func loadRunConfig(getenv func(string) string) (runConfig, error) {
	cfg := runConfig{
		NetnsPrefix:  envOr(getenv, "FWCHECK_NETNS_PREFIX", "fwcheck-vlan"),
		InternetHost: getenv("FWCHECK_INTERNET_HOST"),
		Timeout:      3 * time.Second,
		Parallel:     16,
	}
	var errs []error
	if raw := getenv("FWCHECK_RUN_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("FWCHECK_RUN_TIMEOUT %q is not a positive duration", raw))
		} else {
			cfg.Timeout = d
		}
	}
	if raw := getenv("FWCHECK_RUN_PARALLEL"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 256 {
			errs = append(errs, fmt.Errorf("FWCHECK_RUN_PARALLEL %q is not a number between 1 and 256", raw))
		} else {
			cfg.Parallel = n
		}
	}
	return cfg, errors.Join(errs...)
}
