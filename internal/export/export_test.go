package export

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/larmic/fwcheck/internal/snapshot"
	"github.com/larmic/fwcheck/internal/unifi"
)

const prefix = "/proxy/network/integration/v1/"

// collections served by the fake console, keyed by path below v1.
func collections() map[string]string {
	return map[string]string{
		"sites":                               `[{"id":"site-1","internalReference":"default","name":"Default"}]`,
		"sites/site-1/firewall/zones":         `[{"id":"z1","name":"Internal"},{"id":"z2","name":"External"}]`,
		"sites/site-1/firewall/policies":      `[{"id":"p1","name":"Block IoT","action":{"type":"BLOCK"}}]`,
		"sites/site-1/traffic-matching-lists": `[]`,
		"sites/site-1/networks":               `[{"id":"n1","name":"IoT","vlanId":30}]`,
		"sites/site-1/networks/n1":            `{"id":"n1","name":"IoT","vlanId":30,"ipv4Configuration":{"hostIpAddress":"192.0.2.1","prefixLength":24}}`,
		"sites/site-1/clients":                `[{"id":"c1","name":"nas","ipAddress":"192.0.2.5"}]`,
		"sites/site-1/devices":                `[{"id":"d1","name":"Switch","model":"USW Lite 8","ipAddress":"192.0.2.2","state":"ONLINE"}]`,
	}
}

func newClient(t *testing.T, data map[string]string) *unifi.Client {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, prefix)
		if path == "info" {
			_, _ = fmt.Fprint(w, `{"applicationVersion":"10.1.85"}`)
			return
		}
		items, ok := data[path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(items, "{") {
			_, _ = fmt.Fprint(w, items) // a single resource, e.g. the details of a network
			return
		}
		var list []json.RawMessage
		if err := json.Unmarshal([]byte(items), &list); err != nil {
			t.Errorf("bad fixture %s: %v", path, err)
		}
		_, _ = fmt.Fprintf(w, `{"offset":0,"limit":200,"count":%d,"totalCount":%[1]d,"data":%s}`, len(list), items)
	}))
	t.Cleanup(ts.Close)
	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	return unifi.New(ts.Client(), u, "key")
}

var exportedAt = time.Date(2026, 12, 20, 15, 4, 5, 0, time.FixedZone("CET", 3600))

func TestRun(t *testing.T) {
	out := filepath.Join(t.TempDir(), "export")
	dir, err := Run(context.Background(), newClient(t, collections()), Options{
		Site: "default", OutDir: out, Console: "https://udm", Version: "v1.2.3", ExportedAt: exportedAt,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if want := filepath.Join(out, "2026-12-20T140405Z"); dir != want {
		t.Errorf("dir = %s, want %s", dir, want)
	}

	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("output dir has %d entries, want only the snapshot (no temporary leftovers)", len(entries))
	}

	for file, want := range map[string]string{
		"zones.json":                  `[{"id":"z1","name":"Internal"},{"id":"z2","name":"External"}]`,
		"policies.json":               `[{"id":"p1","name":"Block IoT","action":{"type":"BLOCK"}}]`,
		"traffic-matching-lists.json": `[]`,
		"networks.json":               `[{"id":"n1","name":"IoT","vlanId":30,"ipv4Configuration":{"hostIpAddress":"192.0.2.1","prefixLength":24}}]`,
		"clients.json":                `[{"id":"c1","name":"nas","ipAddress":"192.0.2.5"}]`,
		"devices.json":                `[{"id":"d1","name":"Switch","model":"USW Lite 8","ipAddress":"192.0.2.2","state":"ONLINE"}]`,
	} {
		got := readCompact(t, dir, file)
		if got != want {
			t.Errorf("%s = %s, want %s", file, got, want)
		}
	}

	var m snapshot.Manifest
	if err := json.Unmarshal([]byte(readCompact(t, dir, ManifestFile)), &m); err != nil {
		t.Fatal(err)
	}
	if !m.ExportedAt.Equal(exportedAt) || m.ExportedAt.Location() != time.UTC {
		t.Errorf("ExportedAt = %v, want %v in UTC", m.ExportedAt, exportedAt)
	}
	if m.ApplicationVersion != "10.1.85" || m.FwcheckVersion != "v1.2.3" || m.Console != "https://udm" || m.Site.ID != "site-1" {
		t.Errorf("unexpected manifest %+v", m)
	}
	if m.Counts["zones.json"] != 2 || m.Counts["traffic-matching-lists.json"] != 0 || len(m.Counts) != len(Resources) {
		t.Errorf("Counts = %v", m.Counts)
	}

	info, err := os.Stat(filepath.Join(dir, "clients.json"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("clients.json mode = %v, want 0600", perm)
	}
}

// readCompact returns the compacted file content; key order is kept, so this also checks
// that the export passes the API data through unchanged.
func readCompact(t *testing.T, dir, file string) string {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, file)
	if !strings.HasSuffix(string(data), "\n") {
		t.Errorf("%s does not end with a newline", path)
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, data); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return buf.String()
}

func TestRunErrors(t *testing.T) {
	without := func(path string) map[string]string {
		c := collections()
		delete(c, path)
		return c
	}
	tests := []struct {
		name    string
		data    map[string]string
		site    string
		outDir  func(t *testing.T) string
		wantErr string
	}{
		{
			name: "unknown site", data: collections(), site: "nope",
			wantErr: `site "nope" not found`,
		},
		{
			name: "resource missing", data: without("sites/site-1/firewall/policies"), site: "default",
			wantErr: "export policies.json:",
		},
		{
			name: "snapshot already exists", data: collections(), site: "default",
			outDir: func(t *testing.T) string {
				dir := t.TempDir()
				if err := os.Mkdir(filepath.Join(dir, "2026-12-20T140405Z"), 0o750); err != nil {
					t.Fatal(err)
				}
				return dir
			},
			wantErr: "already exists",
		},
		{
			name: "output dir is a file", data: collections(), site: "default",
			outDir: func(t *testing.T) string {
				file := filepath.Join(t.TempDir(), "file")
				if err := os.WriteFile(file, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				return file
			},
			wantErr: "create output directory",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := t.TempDir()
			if tt.outDir != nil {
				out = tt.outDir(t)
			}
			_, err := Run(context.Background(), newClient(t, tt.data), Options{Site: tt.site, OutDir: out, ExportedAt: exportedAt})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestRunNetworkDetails(t *testing.T) {
	tests := []struct {
		name    string
		data    func() map[string]string
		want    string // networks.json, compacted
		wantErr string
	}{
		{
			name: "details replace the list item",
			data: collections,
			want: `[{"id":"n1","name":"IoT","vlanId":30,"ipv4Configuration":{"hostIpAddress":"192.0.2.1","prefixLength":24}}]`,
		},
		{
			name: "a version without the details endpoint keeps the list item",
			data: func() map[string]string {
				c := collections()
				delete(c, "sites/site-1/networks/n1")
				return c
			},
			want: `[{"id":"n1","name":"IoT","vlanId":30}]`,
		},
		{
			name: "a network without id",
			data: func() map[string]string {
				c := collections()
				c["sites/site-1/networks"] = `[{"name":"IoT","vlanId":30}]`
				return c
			},
			wantErr: "export networks.json: item 0 has no id",
		},
		{
			name: "details that cannot be decoded",
			data: func() map[string]string {
				c := collections()
				c["sites/site-1/networks/n1"] = `{"id":`
				return c
			},
			wantErr: "export networks.json: details of n1:",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, err := Run(context.Background(), newClient(t, tt.data()), Options{Site: "default", OutDir: t.TempDir(), ExportedAt: exportedAt})
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := readCompact(t, dir, "networks.json"); got != tt.want {
				t.Errorf("networks.json = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestRunFailsWithoutInfo(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(ts.Close)
	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Run(context.Background(), unifi.New(ts.Client(), u, "key"), Options{Site: "default", OutDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "read application info") {
		t.Fatalf("err = %v", err)
	}
}

func TestWriteRemovesTemporaryDirectoryOnError(t *testing.T) {
	out := t.TempDir()
	_, err := write(out, "snap", map[string]any{"bad.json": func() {}})
	if err == nil || !strings.Contains(err.Error(), "encode bad.json") {
		t.Fatalf("err = %v", err)
	}
	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("leftover entries: %v", entries)
	}
}
