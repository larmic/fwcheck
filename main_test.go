package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"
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
		{name: "help", args: []string{"help"}, wantStdout: usage},
		{name: "--help", args: []string{"--help"}, wantStdout: usage},
		{name: "export with arguments", args: []string{"export", "x"}, wantUsage: true, wantErr: "export takes no arguments"},
		{name: "export without configuration", args: []string{"export"}, wantErr: "FWCHECK_UNIFI_URL is required"},
		{
			name: "export with unreachable console",
			args: []string{"export"},
			env: map[string]string{
				"FWCHECK_UNIFI_URL":     "https://127.0.0.1:1",
				"FWCHECK_UNIFI_API_KEY": "key",
				"FWCHECK_UNIFI_TIMEOUT": "2s",
			},
			wantErr: "export: read application info",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := run(context.Background(), tt.args, env(tt.env), &stdout, &stderr, time.Now)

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
