package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/larmic/fwcheck/internal/configfile"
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

// envWithFile looks a variable up in the environment first and then in the configuration file,
// read once on the first lookup:
//
//	FWCHECK_CONFIG  the configuration file, one FWCHECK_NAME=value per line (default "/etc/fwcheck/fwcheck.env")
//
// A file that cannot be read is reported once on warn; then the environment alone counts.
func envWithFile(getenv func(string) string, read func(string) (map[string]string, error), warn io.Writer) func(string) string {
	var once sync.Once
	var file map[string]string
	return func(key string) string {
		if v := getenv(key); v != "" {
			return v
		}
		once.Do(func() {
			path := envOr(getenv, "FWCHECK_CONFIG", configfile.DefaultPath)
			values, err := read(path)
			if err != nil {
				_, _ = fmt.Fprintf(warn, "fwcheck: %v; its settings are not used\n", err) // a hint only
				values = map[string]string{}
			}
			file = values
		})
		return file[key]
	}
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
	InternetAll  bool
	Timeout      time.Duration
	Parallel     int
	RetryDelay   time.Duration // 0: no retry
	MQTT         *mqttConfig   // nil: no broker configured
	Report       bool          // FWCHECK_MQTT_REPORT=on: report this run to the broker
}

// mqttConfig is where run reports its result.
type mqttConfig struct {
	Addr     string // host:port
	TLS      bool
	Username string
	Password string
	Topic    string
}

// loadRunConfig reads the configuration of `fwcheck run` from environment variables:
//
//	FWCHECK_NETNS_PREFIX   prefix of the network namespace per VLAN (default "fwcheck-vlan" → fwcheck-vlan5)
//	FWCHECK_INTERNET_HOST  host for tests to the internet; unset or "off" skips them (no default: nothing is sent to third parties)
//	FWCHECK_INTERNET_PORTS ports of the tests to the internet: "web" for tcp/80 and tcp/443 only, "all" for every port (default "web")
//	FWCHECK_RUN_TIMEOUT    timeout per connection attempt (default "3s")
//	FWCHECK_RUN_PARALLEL   connection attempts at the same time (default 16)
//	FWCHECK_RUN_RETRY_DELAY wait before the allow tests that failed run once more, up to 30m; "0" or "off" for no retry (default "10m")
//	FWCHECK_MQTT_URL       MQTT broker for Home Assistant, mqtt://host[:1883] or mqtts://host[:8883]; unset reports nothing
//	FWCHECK_MQTT_REPORT    "on" reports the run to the broker; the systemd unit sets it, so a run by hand does not report
//	FWCHECK_MQTT_USERNAME  user name at the broker
//	FWCHECK_MQTT_PASSWORD  password at the broker
//	FWCHECK_MQTT_TOPIC     base topic of the state; also names the device in Home Assistant (default "fwcheck")
//
// Keep README.md in sync with this list.
func loadRunConfig(getenv func(string) string) (runConfig, error) {
	cfg := runConfig{
		NetnsPrefix:  envOr(getenv, "FWCHECK_NETNS_PREFIX", "fwcheck-vlan"),
		InternetHost: internetHost(getenv("FWCHECK_INTERNET_HOST")),
		Timeout:      3 * time.Second,
		Parallel:     16,
		RetryDelay:   defaultRetryDelay,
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
	switch raw := getenv("FWCHECK_RUN_RETRY_DELAY"); raw {
	case "":
	case "off", "0":
		cfg.RetryDelay = 0
	default:
		d, err := time.ParseDuration(raw)
		if err != nil || d < 0 || d > maxRetryDelay {
			errs = append(errs, fmt.Errorf("FWCHECK_RUN_RETRY_DELAY %q is not a duration up to %s, or off", raw, maxRetryDelay))
		} else {
			cfg.RetryDelay = d
		}
	}
	switch raw := getenv("FWCHECK_INTERNET_PORTS"); raw {
	case "", "web":
	case "all":
		cfg.InternetAll = true
	default:
		errs = append(errs, fmt.Errorf("FWCHECK_INTERNET_PORTS %q is neither web nor all", raw))
	}
	if raw := getenv("FWCHECK_MQTT_URL"); raw != "" {
		m, err := parseMQTT(raw, getenv)
		if err != nil {
			errs = append(errs, err)
		} else {
			cfg.MQTT = m
		}
	}
	switch raw := getenv("FWCHECK_MQTT_REPORT"); raw {
	case "", "off":
	case "on":
		if cfg.MQTT == nil && getenv("FWCHECK_MQTT_URL") == "" {
			errs = append(errs, errors.New("FWCHECK_MQTT_REPORT is on, but FWCHECK_MQTT_URL is not set; see fwcheck config mqtt"))
		}
		cfg.Report = true
	default:
		errs = append(errs, fmt.Errorf("FWCHECK_MQTT_REPORT %q is neither on nor off", raw))
	}
	return cfg, errors.Join(errs...)
}

// defaultRetryDelay is long enough for the provider's nightly reconnect: IPv6 came back more than five
// minutes after it on the checker that showed it.
const defaultRetryDelay = 10 * time.Minute

// maxRetryDelay keeps a run with retry well inside the hourly timer of the guide, which waits 15
// minutes for a run still going (runLockWait) before it gives up.
const maxRetryDelay = 30 * time.Minute

// internetHost is the host for tests to the internet; "off" is the same as unset.
func internetHost(raw string) string {
	if raw == "off" {
		return ""
	}
	return raw
}

// parseMQTT reads the MQTT configuration; the URL has no credentials, they have their own variables.
func parseMQTT(raw string, getenv func(string) string) (*mqttConfig, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "mqtt" && u.Scheme != "mqtts") || u.Hostname() == "" {
		return nil, fmt.Errorf("FWCHECK_MQTT_URL %q is not an mqtt:// or mqtts:// URL with a host", raw)
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("FWCHECK_MQTT_URL must be only scheme, host and port; user name and password have their own variables")
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"mqtt": "1883", "mqtts": "8883"}[u.Scheme]
	}
	m := &mqttConfig{
		Addr:     net.JoinHostPort(u.Hostname(), port),
		TLS:      u.Scheme == "mqtts",
		Username: getenv("FWCHECK_MQTT_USERNAME"),
		Password: getenv("FWCHECK_MQTT_PASSWORD"),
		Topic:    envOr(getenv, "FWCHECK_MQTT_TOPIC", "fwcheck"),
	}
	if m.Password != "" && m.Username == "" {
		return nil, errors.New("FWCHECK_MQTT_PASSWORD needs FWCHECK_MQTT_USERNAME")
	}
	if strings.ContainsAny(m.Topic, "+#") || strings.HasPrefix(m.Topic, "/") || strings.HasSuffix(m.Topic, "/") {
		return nil, fmt.Errorf("FWCHECK_MQTT_TOPIC %q must not contain + or # or start or end with /", m.Topic)
	}
	return m, nil
}
