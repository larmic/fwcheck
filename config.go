package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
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
	DraftFile string
}

// loadDraftConfig reads the configuration of `fwcheck draft` from environment variables:
//
//	FWCHECK_EXPORT_DIR  directory with the snapshots; the newest is used (default "export")
//	FWCHECK_DRAFT_FILE  file the draft is written to; never overwritten (default "fwcheck.draft.yaml")
//
// Keep README.md in sync with this list.
func loadDraftConfig(getenv func(string) string) draftConfig {
	return draftConfig{
		ExportDir: envOr(getenv, "FWCHECK_EXPORT_DIR", "export"),
		DraftFile: envOr(getenv, "FWCHECK_DRAFT_FILE", "fwcheck.draft.yaml"),
	}
}
