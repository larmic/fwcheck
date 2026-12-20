package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func (fakeNetworks) Listen(testrun.Network, testrun.Port, func(netip.Addr) bool) (func() error, error) {
	return func() error { return nil }, nil
}

func (fakeNetworks) Probe(_ context.Context, from testrun.Network, _ testrun.Port, to netip.Addr) testrun.Outcome {
	if from.Name == "Home" && to == netip.MustParseAddr("10.0.30.2") {
		return testrun.Connected
	}
	return testrun.TimedOut
}

func (fakeNetworks) Resolve(context.Context, string) (netip.Addr, error) {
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

func TestLoadRunConfig(t *testing.T) {
	cfg, err := loadRunConfig(env(map[string]string{"FWCHECK_RUN_TIMEOUT": "500ms", "FWCHECK_RUN_PARALLEL": "4", "FWCHECK_INTERNET_HOST": "example.org"}))
	if err != nil || cfg.Timeout != 500*time.Millisecond || cfg.Parallel != 4 || cfg.InternetHost != "example.org" || cfg.NetnsPrefix != "fwcheck-vlan" {
		t.Errorf("cfg = %+v, err = %v", cfg, err)
	}
	if _, err := loadRunConfig(env(map[string]string{"FWCHECK_RUN_PARALLEL": "1000"})); err == nil {
		t.Error("want error for too many parallel attempts")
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
