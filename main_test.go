package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/larmic/fwcheck/internal/mqtt"
	"github.com/larmic/fwcheck/internal/netns"
	testrun "github.com/larmic/fwcheck/internal/run"
)

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestLoadExportConfig(t *testing.T) {
	valid := map[string]string{
		"FWCHECK_UNIFI_URL":     "https://192.168.1.1",
		"FWCHECK_UNIFI_API_KEY": "key",
	}
	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for key, val := range valid {
			m[key] = val
		}
		m[k] = v
		return m
	}

	tests := []struct {
		name    string
		env     map[string]string
		wantErr []string
		check   func(t *testing.T, cfg exportConfig)
	}{
		{
			name: "defaults",
			env:  valid,
			check: func(t *testing.T, cfg exportConfig) {
				if cfg.ConsoleURL.String() != "https://192.168.1.1" || cfg.APIKey != "key" ||
					cfg.Site != "default" || cfg.Timeout != 30*time.Second || cfg.OutDir != "export" {
					t.Errorf("unexpected config %+v", cfg)
				}
			},
		},
		{
			name: "all set",
			env: map[string]string{
				"FWCHECK_UNIFI_URL":     "https://unifi.example:8443",
				"FWCHECK_UNIFI_API_KEY": "key",
				"FWCHECK_UNIFI_SITE":    "home",
				"FWCHECK_UNIFI_TIMEOUT": "5s",
				"FWCHECK_EXPORT_DIR":    "/var/lib/fwcheck",
			},
			check: func(t *testing.T, cfg exportConfig) {
				if cfg.ConsoleURL.Host != "unifi.example:8443" || cfg.Site != "home" ||
					cfg.Timeout != 5*time.Second || cfg.OutDir != "/var/lib/fwcheck" {
					t.Errorf("unexpected config %+v", cfg)
				}
			},
		},
		{
			name:    "nothing set reports every missing variable",
			env:     map[string]string{},
			wantErr: []string{"FWCHECK_UNIFI_URL is required", "FWCHECK_UNIFI_API_KEY is required"},
		},
		{name: "http is refused", env: with("FWCHECK_UNIFI_URL", "http://192.168.1.1"), wantErr: []string{"not an absolute https URL"}},
		{name: "relative url", env: with("FWCHECK_UNIFI_URL", "192.168.1.1"), wantErr: []string{"not an absolute https URL"}},
		{name: "url without host", env: with("FWCHECK_UNIFI_URL", "https:///x"), wantErr: []string{"not an absolute https URL"}},
		{name: "credentials in url", env: with("FWCHECK_UNIFI_URL", "https://user:pw@192.168.1.1"), wantErr: []string{"must not contain credentials"}},
		{name: "query in url", env: with("FWCHECK_UNIFI_URL", "https://192.168.1.1/?a=b"), wantErr: []string{"must not contain credentials, a query"}},
		{name: "fingerprint with colons", env: with("FWCHECK_UNIFI_CERT_FINGERPRINT", "01:23:45:67:89:ab:cd:ef:01:23:45:67:89:ab:cd:ef:01:23:45:67:89:ab:cd:ef:01:23:45:67:89:ab:cd:ef"), check: func(t *testing.T, cfg exportConfig) {
			if len(cfg.CertPin) != 32 || cfg.CertPin[0] != 0x01 {
				t.Errorf("CertPin = %x", cfg.CertPin)
			}
		}},
		{name: "fingerprint too short", env: with("FWCHECK_UNIFI_CERT_FINGERPRINT", "ABCDEF"), wantErr: []string{"is not a SHA-256 fingerprint"}},
		{name: "fingerprint not hex", env: with("FWCHECK_UNIFI_CERT_FINGERPRINT", strings.Repeat("ZZ", 32)), wantErr: []string{"is not a SHA-256 fingerprint"}},
		{name: "invalid timeout", env: with("FWCHECK_UNIFI_TIMEOUT", "soon"), wantErr: []string{`FWCHECK_UNIFI_TIMEOUT "soon"`}},
		{name: "negative timeout", env: with("FWCHECK_UNIFI_TIMEOUT", "-1s"), wantErr: []string{"not a positive duration"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadExportConfig(env(tt.env))
			if len(tt.wantErr) == 0 {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				tt.check(t, cfg)
				return
			}
			if err == nil {
				t.Fatal("want error, got nil")
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
		})
	}
}

func TestRun(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		env        map[string]string
		wantUsage  bool
		wantErr    string
		wantStdout string
	}{
		{name: "no command", args: nil, wantUsage: true, wantErr: "no command given"},
		{name: "unknown command", args: []string{"frobnicate"}, wantUsage: true, wantErr: `unknown command "frobnicate"`},
		{name: "version", args: []string{"version"}, wantStdout: "dev\n"},
		{name: "help", args: []string{"help"}, wantStdout: usage()},
		{name: "--help", args: []string{"--help"}, wantStdout: usage()},
		{name: "-h", args: []string{"-h"}, wantStdout: usage()},
		{name: "help of a command", args: []string{"help", "draft"}, wantStdout: mustCommand("draft").usage()},
		{name: "--help of a command", args: []string{"validate", "--help"}, wantStdout: mustCommand("validate").usage()},
		{name: "-h of a command", args: []string{"export", "-h"}, wantStdout: mustCommand("export").usage()},
		{name: "help of an unknown command", args: []string{"help", "frobnicate"}, wantUsage: true, wantErr: `unknown command "frobnicate"`},
		{name: "help with two topics", args: []string{"help", "a", "b"}, wantUsage: true, wantErr: "too many arguments for help"},
		{name: "export with arguments", args: []string{"export", "x"}, wantUsage: true, wantErr: "too many arguments for export"},
		{name: "export without configuration", args: []string{"export"}, wantErr: "FWCHECK_UNIFI_URL is required"},
		{
			name: "export with unreachable console",
			args: []string{"export"},
			env: map[string]string{
				"FWCHECK_UNIFI_URL":     "https://127.0.0.1:1",
				"FWCHECK_UNIFI_API_KEY": "key",
				"FWCHECK_UNIFI_TIMEOUT": "2s",
			},
			wantErr: "export: connect to 127.0.0.1:1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			con := console{In: strings.NewReader(""), Out: &stdout, Err: &stderr}
			err := run(context.Background(), tt.args, env(tt.env), con, time.Now)

			if tt.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
			}
			if got := errors.Is(err, errUsage); got != tt.wantUsage {
				t.Errorf("errors.Is(err, errUsage) = %v, want %v", got, tt.wantUsage)
			}
			if tt.wantUsage && !strings.Contains(stderr.String(), "Usage:") {
				t.Errorf("stderr does not contain the usage: %q", stderr.String())
			}
			if stdout.String() != tt.wantStdout {
				t.Errorf("stdout = %q, want %q", stdout.String(), tt.wantStdout)
			}
		})
	}
}

// newConsole starts a fake UniFi console with httptest's self-signed certificate and returns
// its URL and the certificate fingerprint as hex.
func newConsole(t *testing.T) (string, string) {
	t.Helper()
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/proxy/network/integration/v1/") {
		case "info":
			_, _ = fmt.Fprint(w, `{"applicationVersion":"10.1.85"}`)
		case "sites":
			_, _ = fmt.Fprint(w, `{"offset":0,"limit":200,"count":1,"totalCount":1,"data":[{"id":"s1","internalReference":"default","name":"Default"}]}`)
		default:
			_, _ = fmt.Fprint(w, `{"offset":0,"limit":200,"count":0,"totalCount":0,"data":[]}`)
		}
	}))
	t.Cleanup(ts.Close)
	fp := sha256.Sum256(ts.Certificate().Raw)
	return ts.URL, strings.ToUpper(hex.EncodeToString(fp[:]))
}

func TestExportCertificateTrust(t *testing.T) {
	url, fingerprint := newConsole(t)
	wrong := strings.Repeat("00", 32)
	line := "FWCHECK_UNIFI_CERT_FINGERPRINT=" + fingerprint

	tests := []struct {
		name        string
		fingerprint string
		interactive bool
		input       string
		wantExport  bool
		wantErr     []string // in the returned error
		wantStderr  []string // printed while running
		notStderr   string   // must not be printed
	}{
		{
			name:    "unknown certificate without terminal: hint with the line to add",
			wantErr: []string{"is self-signed and issued for example.com", "To trust this certificate, add this line", line},
		},
		{
			name:        "unknown certificate, confirmed in terminal: export runs and shows the line",
			interactive: true, input: "y\n", wantExport: true,
			wantStderr: []string{"is self-signed", "Trust this certificate and continue? [y/N]", "To not be asked again", line},
		},
		{
			name: "confirmed with yes", interactive: true, input: "YES\n", wantExport: true,
		},
		{
			name: "declined in terminal", interactive: true, input: "n\n",
			wantErr: []string{"not trusted, nothing was sent"}, notStderr: "To not be asked again",
		},
		{
			name: "empty answer means no", interactive: true, input: "\n",
			wantErr: []string{"not trusted, nothing was sent"},
		},
		{
			name: "end of input without answer: hint with the line to add", interactive: true, input: "",
			wantErr: []string{"To trust this certificate, add this line", line},
		},
		{
			name: "changed certificate: never asks, even in a terminal", fingerprint: wrong, interactive: true, input: "y\n",
			wantErr:   []string{"has changed", "pinned:    00:00:", "Otherwise someone may be intercepting the connection", line},
			notStderr: "Trust this certificate",
		},
		{name: "pinned certificate: export runs without asking", fingerprint: fingerprint, interactive: true, wantExport: true, notStderr: "Trust this"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "export")
			var stdout, stderr bytes.Buffer
			con := console{In: strings.NewReader(tt.input), Interactive: tt.interactive, Out: &stdout, Err: &stderr}
			now := func() time.Time { return time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC) }
			err := run(context.Background(), []string{"export"}, env(map[string]string{
				"FWCHECK_UNIFI_URL":              url,
				"FWCHECK_UNIFI_API_KEY":          "key",
				"FWCHECK_UNIFI_CERT_FINGERPRINT": tt.fingerprint,
				"FWCHECK_EXPORT_DIR":             out,
			}), con, now)

			for _, w := range tt.wantStderr {
				if !strings.Contains(stderr.String(), w) {
					t.Errorf("stderr does not contain %q:\n%s", w, stderr.String())
				}
			}
			if tt.notStderr != "" && strings.Contains(stderr.String(), tt.notStderr) {
				t.Errorf("stderr contains %q:\n%s", tt.notStderr, stderr.String())
			}

			if tt.wantExport {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				want := filepath.Join(out, "2026-12-20T150000Z")
				if strings.TrimSpace(stdout.String()) != want {
					t.Errorf("stdout = %q, want only the snapshot path %q", stdout.String(), want)
				}
				if _, err := os.Stat(filepath.Join(want, "snapshot.json")); err != nil {
					t.Error(err)
				}
				return
			}
			if err == nil {
				t.Fatal("want error")
			}
			for _, w := range tt.wantErr {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error does not contain %q:\n%s", w, err)
				}
			}
			if _, statErr := os.Stat(out); !errors.Is(statErr, os.ErrNotExist) {
				t.Error("export directory created although the certificate was not trusted")
			}
		})
	}
}

func TestIsTerminal(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if isTerminal(f) {
		t.Error("a regular file is not a terminal")
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if isTerminal(f) {
		t.Error("a closed file is not a terminal")
	}

	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = null.Close() }()
	if isTerminal(null) {
		t.Error("os.DevNull is not a terminal (stdin under cron and systemd)")
	}
}

// exampleExport copies the example snapshot of internal/draft/testdata into a new export
// directory and returns that directory.
func exampleExport(t *testing.T) string {
	t.Helper()
	exportDir := t.TempDir()
	src := filepath.Join("internal", "draft", "testdata", "example")
	dst := filepath.Join(exportDir, "2026-12-20T140405Z")
	if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	return exportDir
}

func TestDraft(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		exportDir func(t *testing.T) string
		existing  bool // a draft exists already
		wantErr   string
		wantUsage bool
	}{
		{name: "writes the draft into the snapshot", exportDir: exampleExport},
		{name: "replaces an existing draft", exportDir: exampleExport, existing: true},
		{name: "no snapshot", exportDir: func(t *testing.T) string { return t.TempDir() }, wantErr: "run fwcheck export first"},
		{
			name: "broken snapshot",
			exportDir: func(t *testing.T) string {
				dir := t.TempDir()
				if err := os.Mkdir(filepath.Join(dir, "2026-12-20T140405Z"), 0o750); err != nil {
					t.Fatal(err)
				}
				return dir
			},
			wantErr: "draft: read snapshot",
		},
		{name: "arguments", args: []string{"x"}, exportDir: exampleExport, wantErr: "too many arguments for draft", wantUsage: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exportDir := tt.exportDir(t)
			snapDir := filepath.Join(exportDir, "2026-12-20T140405Z")
			draftFile := filepath.Join(snapDir, "fwcheck.draft.yaml")
			if tt.existing {
				if err := os.WriteFile(draftFile, []byte("old draft"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var stdout, stderr bytes.Buffer
			con := console{In: strings.NewReader(""), Out: &stdout, Err: &stderr}
			err := run(context.Background(), append([]string{"draft"}, tt.args...),
				env(map[string]string{"FWCHECK_EXPORT_DIR": exportDir}), con, time.Now)

			if errors.Is(err, errUsage) != tt.wantUsage {
				t.Errorf("usage error = %v, want %v", errors.Is(err, errUsage), tt.wantUsage)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if strings.TrimSpace(stdout.String()) != draftFile {
				t.Errorf("stdout = %q, want %q", stdout.String(), draftFile)
			}
			if !strings.Contains(stderr.String(), "expectations") {
				t.Errorf("stderr = %q, want a summary", stderr.String())
			}
			content, err := fs.ReadFile(os.DirFS(snapDir), "fwcheck.draft.yaml")
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(strings.Join(strings.Fields(string(content)), " "), "- { from: Media, to: nas,") {
				t.Errorf("unexpected draft:\n%s", content)
			}
			entries, err := os.ReadDir(snapDir)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), ".tmp-") {
					t.Errorf("temporary file left behind: %s", e.Name())
				}
			}
		})
	}
}

func TestDraftWriteError(t *testing.T) {
	exportDir := exampleExport(t)
	snapDir := filepath.Join(exportDir, "2026-12-20T140405Z")
	// a non-empty directory where the draft belongs: the final rename fails
	if err := os.MkdirAll(filepath.Join(snapDir, "fwcheck.draft.yaml", "x"), 0o750); err != nil {
		t.Fatal(err)
	}

	err := run(context.Background(), []string{"draft"}, env(map[string]string{"FWCHECK_EXPORT_DIR": exportDir}),
		console{In: strings.NewReader(""), Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}, time.Now)
	if err == nil || !strings.Contains(err.Error(), "draft:") {
		t.Fatalf("err = %v, want a write error", err)
	}
	entries, err := os.ReadDir(snapDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Errorf("temporary file left behind: %s", e.Name())
		}
	}
}

func TestLoadDraftConfig(t *testing.T) {
	cfg := loadDraftConfig(env(nil))
	if cfg.ExportDir != "export" {
		t.Errorf("defaults = %+v", cfg)
	}
}

func TestValidateCommand(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	good := write("good.yaml", "version: 1\nnetworks:\n  Home: { vlan: 10, zone: Internal }\nexpect:\n  - { from: Home, to: internet, allow: true }\n")
	bad := write("bad.yaml", "version: 1\nexpect:\n  - { from: Hoem, to: internet, allow: true }\n  - { from: a, to: b, alow: true }\n")
	broken := write("broken.yaml", "version: 1\nexpect:\n  - { from: a, to: b, alow: true }\n")

	tests := []struct {
		name       string
		args       []string
		wantErr    string
		wantStdout string
		wantStderr []string
		wantUsage  bool
	}{
		{name: "valid file", args: []string{good}, wantStdout: good + ": ok (1 networks, 0 devices, 1 expectations)\n"},
		{name: "shape problems with lines", args: []string{bad}, wantErr: "has 2 problem(s)", wantStderr: []string{bad + `:4: unknown key "alow"`, bad + `:4: missing "allow"`}},
		{name: "every problem is reported", args: []string{broken}, wantErr: "has 2 problem(s)", wantStderr: []string{broken + `:3: unknown key "alow"`, broken + `:3: missing "allow"`}},
		{name: "missing default file", wantErr: "fwcheck.yaml not found; save a reviewed draft there or name a file"},
		{name: "missing named file", args: []string{filepath.Join(dir, "nope.yaml")}, wantErr: "validate: open"},
		{name: "two files", args: []string{good, bad}, wantErr: "too many arguments for validate", wantUsage: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := run(context.Background(), append([]string{"validate"}, tt.args...), env(nil),
				console{In: strings.NewReader(""), Out: &stdout, Err: &stderr}, time.Now)
			if tt.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
			if errors.Is(err, errUsage) != tt.wantUsage {
				t.Errorf("usage error = %v", errors.Is(err, errUsage))
			}
			if tt.wantStdout != "" && stdout.String() != tt.wantStdout {
				t.Errorf("stdout = %q, want %q", stdout.String(), tt.wantStdout)
			}
			for _, w := range tt.wantStderr {
				if !strings.Contains(stderr.String(), w) {
					t.Errorf("stderr %q does not contain %q", stderr.String(), w)
				}
			}
		})
	}

	// problems found by spec.Validate, after the file was read
	refs := write("refs.yaml", "version: 1\nnetworks:\n  Home: { vlan: 10, zone: Internal }\nexpect:\n  - { from: Hoem, to: internet, allow: true }\n")
	var stderr bytes.Buffer
	err := run(context.Background(), []string{"validate", refs}, env(nil),
		console{In: strings.NewReader(""), Out: &bytes.Buffer{}, Err: &stderr}, time.Now)
	if err == nil || !strings.Contains(stderr.String(), refs+`:5: from: "Hoem" is no network or device`) {
		t.Errorf("err = %v, stderr = %q", err, stderr.String())
	}
	// a problem without a line is reported with the file only
	noLine := write("noline.yaml", "version: 1\nports: [bad]\nexpect: []\n")
	stderr.Reset()
	_ = run(context.Background(), []string{"validate", noLine}, env(nil),
		console{In: strings.NewReader(""), Out: &bytes.Buffer{}, Err: &stderr}, time.Now)
	if !strings.HasPrefix(stderr.String(), noLine+`: ports: "bad"`) {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func mustCommand(name string) command {
	c, ok := findCommand(name)
	if !ok {
		panic("no command " + name)
	}
	return c
}

func TestEveryCommandHasHelp(t *testing.T) {
	for _, c := range commands() {
		if c.summary == "" || !strings.Contains(usage(), c.name) {
			t.Errorf("command %q has no summary or is missing in the usage", c.name)
		}
		if c.name != "help" && c.run == nil {
			t.Errorf("command %q has no run function", c.name)
		}
	}
}

func TestPlanCommand(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	networks := "version: 1\nports: [tcp/22]\nnetworks:\n  Home: { vlan: 10, zone: Internal }\n  IoT:  { vlan: 30, zone: IoT }\n"
	good := write("good.yaml", networks+"expect:\n  - { from: zone:Internal, to: zone:IoT, allow: true }\n  - { from: zone:IoT, to: zone:Internal, allow: false }\n")
	// equally specific lines with overlapping ports: validate cannot see it, plan does
	conflict := write("conflict.yaml", networks+"expect:\n  - { from: Home, to: IoT, ports: [tcp/22], allow: true }\n  - { from: Home, to: IoT, ports: [tcp/22, tcp/80], allow: false }\n")
	invalid := write("invalid.yaml", networks+"expect:\n  - { from: Hoem, to: IoT, allow: true }\n")

	tests := []struct {
		name       string
		args       []string
		wantErr    string
		wantStdout []string
		wantStderr string
	}{
		{name: "plan", args: []string{good}, wantStdout: []string{good + ": 2 tests from 2 networks", "from Home (VLAN 10, zone Internal)", "→ IoT   allow  line 7    tcp/22"}},
		{name: "conflict fails", args: []string{conflict}, wantErr: "has 1 conflict(s)", wantStdout: []string{"Home → IoT tcp/22: lines 7, 8"}},
		{name: "invalid file is not planned", args: []string{invalid}, wantErr: "plan: " + invalid + " has 1 problem(s)", wantStderr: invalid + `:7: from: "Hoem" is no network or device`},
		{name: "missing default file", wantErr: "plan: fwcheck.yaml not found; save a reviewed draft there or name a file: fwcheck plan <file>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := run(context.Background(), append([]string{"plan"}, tt.args...), env(nil),
				console{In: strings.NewReader(""), Out: &stdout, Err: &stderr}, time.Now)
			if tt.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
			for _, w := range tt.wantStdout {
				if !strings.Contains(stdout.String(), w) {
					t.Errorf("stdout does not contain %q:\n%s", w, stdout.String())
				}
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}

// fakeNetworks lets every connection from Home to IoT succeed and drops everything else.
type fakeNetworks struct{}

func (fakeNetworks) Network(name string, vlan int) (testrun.Network, error) {
	return testrun.Network{Name: name, VLAN: vlan, Addr: netip.MustParseAddr(fmt.Sprintf("10.0.%d.2", vlan))}, nil
}

func (fakeNetworks) Listen(testrun.Network, testrun.Port, int, func(netip.Addr) bool) (func() error, error) {
	return func() error { return nil }, nil
}

func (fakeNetworks) Probe(_ context.Context, from testrun.Network, _ testrun.Port, to netip.Addr) testrun.Outcome {
	if from.Name == "Home" && to == netip.MustParseAddr("10.0.30.2") {
		return testrun.Connected
	}
	return testrun.TimedOut
}

func (fakeNetworks) Present(context.Context, testrun.Network, netip.Addr) (bool, error) {
	return true, nil
}

func (fakeNetworks) Resolve(context.Context, string, int) (netip.Addr, error) {
	return netip.Addr{}, errors.New("no DNS in tests")
}

func TestRunCommand(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	networks := "version: 1\nports: [tcp/443]\nnetworks:\n  Home: { vlan: 10, zone: Internal }\n  IoT:  { vlan: 30, zone: IoT }\nexpect:\n"
	passing := write("pass.yaml", networks+"  - { from: Home, to: IoT, allow: true }\n  - { from: IoT, to: Home, allow: false }\n")
	failing := write("fail.yaml", networks+"  - { from: Home, to: IoT, allow: false }\n  - { from: IoT, to: Home, allow: false }\n")
	conflict := write("conflict.yaml", networks+"  - { from: Home, to: IoT, ports: [tcp/22], allow: true }\n  - { from: Home, to: IoT, ports: [tcp/22, tcp/80], allow: false }\n")

	original := newSystem
	t.Cleanup(func() { newSystem = original })
	newSystem = func(string) (testrun.System, error) { return fakeNetworks{}, nil }

	tests := []struct {
		name       string
		args       []string
		env        map[string]string
		system     func(string) (testrun.System, error)
		wantErr    string
		wantStdout []string
	}{
		{name: "all tests pass", args: []string{passing}, wantStdout: []string{passing + ": 2 tests: 2 passed, 0 failed, 0 skipped", "ok    → IoT   allow  tcp/443"}},
		{name: "a test fails", args: []string{failing}, wantErr: "run: 1 test(s) failed", wantStdout: []string{"FAIL  → IoT   block  tcp/443: expected block, got connected (line 7)"}},
		{name: "conflicts are not run", args: []string{conflict}, wantErr: "has 1 conflict(s), see fwcheck plan"},
		{name: "invalid configuration", args: []string{passing}, env: map[string]string{"FWCHECK_RUN_TIMEOUT": "soon", "FWCHECK_RUN_PARALLEL": "0"}, wantErr: "FWCHECK_RUN_TIMEOUT \"soon\""},
		{name: "no system", args: []string{passing}, system: func(string) (testrun.System, error) { return nil, errors.New("needs Linux") }, wantErr: "run: needs Linux"},
		{name: "missing file", wantErr: "run: fwcheck.yaml not found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.system != nil {
				newSystem = tt.system
				t.Cleanup(func() { newSystem = func(string) (testrun.System, error) { return fakeNetworks{}, nil } })
			}
			var stdout bytes.Buffer
			err := run(context.Background(), append([]string{"run"}, tt.args...), env(tt.env),
				console{In: strings.NewReader(""), Out: &stdout, Err: &bytes.Buffer{}}, time.Now)
			if tt.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
			for _, w := range tt.wantStdout {
				if !strings.Contains(stdout.String(), w) {
					t.Errorf("stdout does not contain %q:\n%s", w, stdout.String())
				}
			}
		})
	}
}

// TestRunCommandProgress: a person at a terminal sees a progress line that is gone before the
// results; a log gets one line that the run started. The results on stdout are the same.
func TestRunCommandProgress(t *testing.T) {
	file := filepath.Join(t.TempDir(), "fwcheck.yaml")
	spec := "version: 1\nports: [tcp/443]\nnetworks:\n  Home: { vlan: 10, zone: Internal }\n  IoT:  { vlan: 30, zone: IoT }\nexpect:\n" +
		"  - { from: Home, to: IoT, allow: true }\n  - { from: IoT, to: Home, allow: false }\n"
	if err := os.WriteFile(file, []byte(spec), 0o600); err != nil {
		t.Fatal(err)
	}
	original := newSystem
	t.Cleanup(func() { newSystem = original })
	newSystem = func(string) (testrun.System, error) { return fakeNetworks{}, nil }

	for _, terminal := range []bool{true, false} {
		var stdout, stderr bytes.Buffer
		err := run(context.Background(), []string{"run", file}, env(nil),
			console{In: strings.NewReader(""), ErrTerminal: terminal, Out: &stdout, Err: &stderr}, time.Now)
		if err != nil {
			t.Fatalf("terminal %v: %v", terminal, err)
		}
		if !strings.Contains(stdout.String(), "2 tests: 2 passed, 0 failed, 0 skipped") || strings.Contains(stdout.String(), "\r") {
			t.Errorf("terminal %v: stdout = %q, want the results only", terminal, stdout.String())
		}
		if terminal {
			if got := stderr.String(); !strings.Contains(got, "]  2/2  ") || !strings.HasSuffix(got, "\r\x1b[K") {
				t.Errorf("terminal: stderr = %q, want a progress line that is cleared at the end", got)
			}
		} else if got := stderr.String(); got != "running 2 tests from 2 networks\n" {
			t.Errorf("no terminal: stderr = %q, want one line", got)
		}
	}
}

func TestLoadRunConfig(t *testing.T) {
	cfg, err := loadRunConfig(env(map[string]string{"FWCHECK_RUN_TIMEOUT": "500ms", "FWCHECK_RUN_PARALLEL": "4", "FWCHECK_INTERNET_HOST": "example.org"}))
	if err != nil || cfg.Timeout != 500*time.Millisecond || cfg.Parallel != 4 || cfg.InternetHost != "example.org" || cfg.NetnsPrefix != "fwcheck-vlan" {
		t.Errorf("cfg = %+v, err = %v", cfg, err)
	}
	if _, err := loadRunConfig(env(map[string]string{"FWCHECK_RUN_PARALLEL": "1000"})); err == nil {
		t.Error("want error for too many parallel attempts")
	}
}

func TestLoadRunConfigRetryDelay(t *testing.T) {
	tests := []struct {
		raw     string
		want    time.Duration
		wantErr bool
	}{
		{raw: "", want: 10 * time.Minute},
		{raw: "off", want: 0},
		{raw: "0", want: 0},
		{raw: "0s", want: 0},
		{raw: "5m", want: 5 * time.Minute},
		{raw: "30m", want: 30 * time.Minute},
		{raw: "31m", wantErr: true}, // would collide with the next run of the hourly timer
		{raw: "-1m", wantErr: true},
		{raw: "soon", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			cfg, err := loadRunConfig(env(map[string]string{"FWCHECK_RUN_RETRY_DELAY": tt.raw}))
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "FWCHECK_RUN_RETRY_DELAY") {
					t.Errorf("err = %v, want one about FWCHECK_RUN_RETRY_DELAY", err)
				}
				return
			}
			if err != nil || cfg.RetryDelay != tt.want {
				t.Errorf("RetryDelay = %v, err = %v; want %v", cfg.RetryDelay, err, tt.want)
			}
		})
	}
}

// flakyNetworks drops Home → IoT on the first attempt and lets it through from then on, like an
// uplink that is back after a short outage; IoT → Home always gets through.
type flakyNetworks struct {
	fakeNetworks
	mu       sync.Mutex
	attempts int
}

func (f *flakyNetworks) Probe(_ context.Context, from testrun.Network, _ testrun.Port, _ netip.Addr) testrun.Outcome {
	f.mu.Lock()
	defer f.mu.Unlock()
	if from.Name == "IoT" {
		return testrun.Connected
	}
	f.attempts++
	if f.attempts == 1 {
		return testrun.TimedOut
	}
	return testrun.Connected
}

// TestRunCommandRetry: an allow test that fails at first runs once more after FWCHECK_RUN_RETRY_DELAY
// and passes; the run says so on stderr, in the output and to Home Assistant, and exits 0. A block
// test that fails is not retried and still fails the run.
func TestRunCommandRetry(t *testing.T) {
	file := filepath.Join(t.TempDir(), "fwcheck.yaml")
	networks := "version: 1\nports: [tcp/443]\nnetworks:\n  Home: { vlan: 10, zone: Internal }\n  IoT:  { vlan: 30, zone: IoT }\nexpect:\n" +
		"  - { from: Home, to: IoT, allow: true }\n"
	originalSystem, originalDir := newSystem, reportStateDir
	t.Cleanup(func() { newSystem, reportStateDir = originalSystem, originalDir })
	reportStateDir = t.TempDir()
	vars := map[string]string{"FWCHECK_RUN_RETRY_DELAY": "1ms", "FWCHECK_MQTT_URL": "mqtt://ha", "FWCHECK_MQTT_USERNAME": "fwcheck", "FWCHECK_MQTT_REPORT": "on"}

	tests := []struct {
		name       string
		expect     string
		terminal   bool
		wantErr    string
		wantStdout []string
	}{
		{
			name: "allow passes on the retry",
			wantStdout: []string{
				"1 tests: 1 passed (1 on the retry), 0 failed, 0 skipped",
				"ok    → IoT  allow  tcp/443: passed on the retry, at first expected allow, got timeout (line 7)",
			},
		},
		{
			name:    "block fails without retry",
			expect:  "  - { from: IoT, to: Home, allow: false }\n",
			wantErr: "run: 1 test(s) failed",
			wantStdout: []string{
				"FAIL  → Home  block  tcp/443: expected block, got connected (line 8)",
			},
		},
		{
			name: "no retry at a terminal", terminal: true, wantErr: "run: 1 test(s) failed",
			wantStdout: []string{"FAIL  → IoT  allow  tcp/443: expected allow, got timeout (line 7)"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := os.WriteFile(file, []byte(networks+tt.expect), 0o600); err != nil {
				t.Fatal(err)
			}
			sys := &flakyNetworks{}
			newSystem = func(string) (testrun.System, error) { return sys, nil }
			sent := fakePublish(t, nil)
			var stdout, stderr bytes.Buffer
			err := run(context.Background(), []string{"run", file}, env(vars),
				console{In: strings.NewReader(""), ErrTerminal: tt.terminal, Out: &stdout, Err: &stderr}, time.Now)
			if tt.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
			for _, w := range tt.wantStdout {
				if !strings.Contains(stdout.String(), w) {
					t.Errorf("stdout does not contain %q:\n%s", w, stdout.String())
				}
			}
			if tt.terminal {
				if sys.attempts != 1 || strings.Contains(stderr.String(), "once more") {
					t.Errorf("tried %d times, stderr %q; want no retry at a terminal", sys.attempts, stderr.String())
				}
				return
			}
			if !strings.Contains(stderr.String(), "1 allow test(s) failed, running them once more in 1ms (FWCHECK_RUN_RETRY_DELAY)\n") {
				t.Errorf("stderr = %q, want the retry announced", stderr.String())
			}
			if sys.attempts != 2 {
				t.Errorf("Home → IoT tried %d times, want twice", sys.attempts)
			}
			i := slices.IndexFunc(*sent, func(m mqtt.Message) bool { return m.Topic == "fwcheck/state" })
			if i < 0 || !strings.Contains(string((*sent)[i].Payload),
				`"recovered":1,"recovered_tests":["Home → IoT tcp/443: passed on the retry, at first expected allow, got timeout (line 7)"]`) {
				t.Errorf("state to Home Assistant: %v", *sent)
			}
			home := slices.IndexFunc(*sent, func(m mqtt.Message) bool { return m.Topic == "fwcheck/network_vlan10" })
			if home < 0 || !strings.Contains(string((*sent)[home].Payload), `"status":"ok","passed":1,"failed":0,"skipped":0,"recovered":1,`) {
				t.Errorf("Home to Home Assistant: %v", *sent)
			}
		})
	}
}

func TestRandomPort(t *testing.T) {
	for range 100 {
		p, err := randomPort()
		if err != nil || p < 20000 || p >= 60000 {
			t.Fatalf("randomPort = %d, %v", p, err)
		}
	}
}

// netnsWorkspace is a directory with a desired state (Home, IoT) and an export with one snapshot
// whose networks carry their details; networks.json can be replaced.
func netnsWorkspace(t *testing.T, networks string) string {
	t.Helper()
	dir := t.TempDir()
	if networks == "" {
		networks = `[
  {"id":"n1","name":"Management","enabled":true,"vlanId":1,"management":"GATEWAY","ipv4Configuration":{"hostIpAddress":"10.0.1.1","prefixLength":24,"dhcpConfiguration":{"mode":"SERVER","ipAddressRange":{"start":"10.0.1.100","stop":"10.0.1.254"}}}},
  {"id":"n10","name":"Home","enabled":true,"vlanId":10,"management":"GATEWAY","ipv4Configuration":{"hostIpAddress":"10.0.10.1","prefixLength":24,"dhcpConfiguration":{"mode":"SERVER","ipAddressRange":{"start":"10.0.10.100","stop":"10.0.10.254"}}}},
  {"id":"n30","name":"IoT","enabled":true,"vlanId":30,"management":"GATEWAY","ipv4Configuration":{"hostIpAddress":"10.0.30.1","prefixLength":24}}
]`
	}
	snap := filepath.Join(dir, "export", "2026-12-20T140405Z")
	if err := os.MkdirAll(snap, 0o750); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"snapshot.json": `{"applicationVersion":"11.1.61"}`, "zones.json": `[]`, "policies.json": `[]`,
		"traffic-matching-lists.json": `[]`, "clients.json": `[{"name":"Printer","ipAddress":"10.0.10.5"}]`,
		"networks.json": networks,
	} {
		if err := os.WriteFile(filepath.Join(snap, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	spec := "version: 1\nnetworks:\n  Home: { vlan: 10, zone: Internal }\n  IoT:  { vlan: 30, zone: IoT }\nexpect:\n  - { from: IoT, to: Home, allow: false }\n"
	if err := os.WriteFile(filepath.Join(dir, "fwcheck.yaml"), []byte(spec), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestNetnsCommand(t *testing.T) {
	checker := func(addrs ...string) func() (netns.Host, error) {
		return func() (netns.Host, error) {
			h := netns.Host{Parent: "eth0", MAC: net.HardwareAddr{0xb8, 0x27, 0xeb, 0x12, 0x34, 0x56}}
			for _, a := range addrs {
				h.Addrs = append(h.Addrs, netip.MustParsePrefix(a))
			}
			return h, nil
		}
	}
	original := readHost
	t.Cleanup(func() { readHost = original })

	tests := []struct {
		name        string
		networks    string // networks.json, default netnsWorkspace's
		host        func() (netns.Host, error)
		interactive bool
		input       string
		noSnapshot  bool
		args        []string
		wantErr     string
		wantStderr  []string
	}{
		{
			name: "writes install-netns.sh", host: checker("10.0.1.100/24"),
			wantStderr: []string{
				"Native network: Management (VLAN 1), eth0 has 10.0.1.100/24 in it.",
				"10  Home              10.0.10.6/24        10.0.10.1        .100-.254    02:12:34:56:00:0a",
				".5 is used by the client Printer, took .6",
				"30  IoT               10.0.30.5/24        10.0.30.1        none         02:12:34:56:00:1e",
				"sudo sh install-netns.sh",
				"02:12:34:56:00:1e  10.0.30.5        fwcheck IoT",
			},
		},
		{
			name: "asks when it is not clear", host: checker("192.168.1.20/24"), interactive: true, input: "2\n",
			wantStderr: []string{
				"Which network does eth0 get untagged",
				"eth0 has 192.168.1.20/24, which is in no network of the snapshot.",
				"   2  Home (VLAN 10, 10.0.10.0/24)",
				"Native network: Home (VLAN 10), chosen by you.",
			},
		},
		{
			name: "two networks to choose from", host: checker("10.0.10.9/24", "10.0.30.9/24"), interactive: true, input: "1\n",
			wantStderr: []string{"eth0 has addresses in Home and IoT."},
		},
		{
			name: "no answer", host: checker("192.168.1.20/24"), interactive: true, input: "",
			wantErr: `netns: no network chosen (""), nothing was written`,
		},
		{
			name: "not clear and no terminal", host: checker(),
			wantErr: "netns: cannot tell which network eth0 gets untagged: eth0 has no IPv4 address, which is in no network of the snapshot. Run fwcheck netns on the checker in a terminal",
		},
		{
			name: "nothing to choose from", host: checker("192.168.1.20/24"), interactive: true,
			networks: `[{"id":"n10","name":"Home","vlanId":10},{"id":"n30","name":"IoT","vlanId":30}]`,
			wantErr:  "netns: the snapshot has no network with a subnet: export again with this fwcheck",
		},
		{
			name: "a network the snapshot does not describe", host: checker("10.0.1.100/24"),
			networks: `[{"id":"n1","name":"Management","vlanId":1,"management":"GATEWAY","ipv4Configuration":{"hostIpAddress":"10.0.1.1","prefixLength":24}},{"id":"n10","name":"Home","vlanId":10},{"id":"n30","name":"IoT","vlanId":30}]`,
			wantErr:  "netns: cannot set up the namespaces, so no script was written:\n  Home (VLAN 10): the snapshot has no IPv4 configuration",
		},
		{
			name: "not on the checker", host: func() (netns.Host, error) { return netns.Host{}, errors.New("no /proc/net/route") },
			wantErr: "netns: no /proc/net/route",
		},
		{name: "no snapshot", host: checker("10.0.1.100/24"), noSnapshot: true, wantErr: "run fwcheck export first"},
		{name: "no desired state", host: checker("10.0.1.100/24"), args: []string{"missing.yaml"}, wantErr: "netns: open missing.yaml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := netnsWorkspace(t, tt.networks)
			if tt.noSnapshot {
				if err := os.RemoveAll(filepath.Join(dir, "export", "2026-12-20T140405Z")); err != nil {
					t.Fatal(err)
				}
			}
			t.Chdir(dir)
			readHost = tt.host
			var stdout, stderr bytes.Buffer
			err := run(context.Background(), append([]string{"netns"}, tt.args...), env(nil),
				console{In: strings.NewReader(tt.input), Interactive: tt.interactive, Out: &stdout, Err: &stderr}, time.Now)

			_, statErr := os.Stat(filepath.Join(dir, "install-netns.sh"))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q\nstderr:\n%s", err, tt.wantErr, stderr.String())
				}
				if statErr == nil {
					t.Error("install-netns.sh was written although netns failed")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v\nstderr:\n%s", err, stderr.String())
			}
			if stdout.String() != "install-netns.sh\n" {
				t.Errorf("stdout = %q, want the path of the script", stdout.String())
			}
			for _, w := range tt.wantStderr {
				if !strings.Contains(stderr.String(), w) {
					t.Errorf("stderr lacks %q:\n%s", w, stderr.String())
				}
			}
			info, err := os.Stat(filepath.Join(dir, "install-netns.sh"))
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o644 {
				t.Errorf("mode = %v, want 0644", info.Mode().Perm())
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), ".tmp-") {
					t.Errorf("temporary file %s left behind", e.Name())
				}
			}
		})
	}
}

func TestLoadNetnsConfig(t *testing.T) {
	if cfg := loadNetnsConfig(env(nil)); cfg.ExportDir != "export" || cfg.NetnsPrefix != "fwcheck-vlan" {
		t.Errorf("defaults = %+v", cfg)
	}
	cfg := loadNetnsConfig(env(map[string]string{"FWCHECK_EXPORT_DIR": "/var/lib/fwcheck", "FWCHECK_NETNS_PREFIX": "fw"}))
	if cfg.ExportDir != "/var/lib/fwcheck" || cfg.NetnsPrefix != "fw" {
		t.Errorf("cfg = %+v", cfg)
	}
}

// TestRunCommandBusy: a second run does not collide with the one running (their test ports would):
// at a terminal it says so at once, under systemd it waits and says it waits.
func TestRunCommandBusy(t *testing.T) {
	file := filepath.Join(t.TempDir(), "fwcheck.yaml")
	spec := "version: 1\nports: [tcp/443]\nnetworks:\n  Home: { vlan: 10, zone: Internal }\n  IoT:  { vlan: 30, zone: IoT }\nexpect:\n" +
		"  - { from: Home, to: IoT, allow: true }\n"
	if err := os.WriteFile(file, []byte(spec), 0o600); err != nil {
		t.Fatal(err)
	}
	originalDir, originalWait, originalSystem := runLockDir, runLockWait, newSystem
	t.Cleanup(func() { runLockDir, runLockWait, newSystem = originalDir, originalWait, originalSystem })
	runLockDir, runLockWait = t.TempDir(), 50*time.Millisecond
	started := false
	newSystem = func(string) (testrun.System, error) { started = true; return fakeNetworks{}, nil }

	unlock, err := testrun.Lock(runLockDir, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	for _, terminal := range []bool{true, false} {
		var stderr bytes.Buffer
		err := run(context.Background(), []string{"run", file}, env(nil),
			console{In: strings.NewReader(""), ErrTerminal: terminal, Out: &bytes.Buffer{}, Err: &stderr}, time.Now)
		if err == nil || !strings.Contains(err.Error(), "another fwcheck run is running, e.g. the one of the timer (systemctl status fwcheck.service)") || started {
			t.Errorf("terminal %v: err = %v, started %v; want the busy message before any network is touched", terminal, err, started)
		}
		if waits := strings.Contains(stderr.String(), "waiting for another fwcheck run to finish"); waits == terminal {
			t.Errorf("terminal %v: stderr = %q; only a run without terminal waits", terminal, stderr.String())
		}
	}
}

func TestReported(t *testing.T) {
	dir := t.TempDir()
	if vlans, err := readReported(filepath.Join(dir, "missing")); err != nil || vlans != nil {
		t.Errorf("no directory yet: %v %v", vlans, err)
	}
	if vlans, err := readReported(dir); err != nil || vlans != nil {
		t.Errorf("no file yet: %v %v", vlans, err)
	}
	if err := writeReported(filepath.Join(dir, "new"), []int{2, 3}); err != nil {
		t.Fatal(err)
	}
	if vlans, err := readReported(filepath.Join(dir, "new")); err != nil || !slices.Equal(vlans, []int{2, 3}) {
		t.Errorf("read back %v %v", vlans, err)
	}
	if err := os.WriteFile(filepath.Join(dir, reportedFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readReported(dir); err == nil || !strings.Contains(err.Error(), "read the networks of the last report") {
		t.Errorf("broken file: err = %v", err)
	}
	blocked := filepath.Join(dir, "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeReported(blocked, []int{1}); err == nil || !strings.Contains(err.Error(), "remember the reported networks") {
		t.Errorf("not a directory: err = %v", err)
	}
}
