package snapshot

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSnapshot(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func complete() map[string]string {
	return map[string]string{
		ManifestFile:             `{"applicationVersion":"11.1.61","site":{"name":"Default"}}`,
		ZonesFile:                `[{"id":"z1","name":"Internal","networkIds":["n1"]}]`,
		NetworksFile:             `[{"id":"n1","name":"Home","enabled":true,"vlanId":10,"zoneId":"z1"}]`,
		PoliciesFile:             `[{"id":"p1","name":"rule","enabled":true,"index":1,"action":{"type":"ALLOW"},"source":{"zoneId":"z1","trafficFilter":{"type":"X","portFilter":{"items":[{"type":"PORT_NUMBER","value":53}]},"geoFilter":{},"appFilter":{}}},"destination":{"zoneId":"z1"},"ipProtocolScope":{"ipVersion":"IPV4"},"metadata":{"origin":"USER_DEFINED"}}]`,
		TrafficMatchingListsFile: `[]`,
		ClientsFile:              `[{"name":"nas","ipAddress":"192.0.2.5","macAddress":"aa:bb:cc:dd:ee:ff"}]`,
		DevicesFile:              `[{"id":"d1","name":"Switch","model":"USW Lite 8","ipAddress":"192.0.2.2","state":"ONLINE","features":["switching"]}]`,
	}
}

func TestRead(t *testing.T) {
	dir := t.TempDir()
	writeSnapshot(t, dir, complete())

	s, err := Read(dir)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if s.Dir != dir || s.Manifest.ApplicationVersion != "11.1.61" || s.Zones[0].NetworkIDs[0] != "n1" ||
		s.Networks[0].VLANID != 10 || s.Clients[0].MACAddress != "aa:bb:cc:dd:ee:ff" {
		t.Errorf("unexpected snapshot %+v", s)
	}
	f := s.Policies[0].Source.TrafficFilter
	if f == nil || f.Port == nil || string(f.Port.Items[0].Value) != "53" {
		t.Fatalf("port filter not decoded: %+v", f)
	}
	if strings.Join(f.Other, ",") != "appFilter,geoFilter" {
		t.Errorf("Other = %v, want the unknown filters sorted", f.Other)
	}
	if len(s.Devices) != 1 || s.Devices[0].IPAddress != "192.0.2.2" || s.Devices[0].State != DeviceOnline || s.Devices[0].Features[0] != "switching" {
		t.Errorf("Devices = %+v", s.Devices)
	}
}

// A snapshot of an older fwcheck has no devices.json: it is read without devices.
func TestReadWithoutDevices(t *testing.T) {
	files := complete()
	delete(files, DevicesFile)
	dir := t.TempDir()
	writeSnapshot(t, dir, files)
	s, err := Read(dir)
	if err != nil || s.Devices != nil {
		t.Fatalf("Read = %+v, %v; want no devices and no error", s, err)
	}
}

func TestReadNetworkDetails(t *testing.T) {
	files := complete()
	files[NetworksFile] = `[
		{"id":"n1","name":"Home","vlanId":10,"management":"GATEWAY","ipv4Configuration":{"autoScaleEnabled":true,
		 "hostIpAddress":"10.0.10.1","prefixLength":24,"dhcpConfiguration":{"mode":"SERVER",
		 "ipAddressRange":{"start":"10.0.10.100","stop":"10.0.10.254"},"gatewayIpAddressOverride":"10.0.10.2"}}},
		{"id":"n2","name":"Lab","vlanId":20,"management":"GATEWAY","ipv4Configuration":{"hostIpAddress":"10.0.20.1","prefixLength":24}},
		{"id":"n3","name":"Old","vlanId":30}]`
	dir := t.TempDir()
	writeSnapshot(t, dir, files)

	s, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	home, lab, old := s.Networks[0], s.Networks[1], s.Networks[2]
	want := IPv4Config{HostIPAddress: "10.0.10.1", PrefixLength: 24, AutoScaleEnabled: true, DHCP: &DHCPConfig{
		Mode: "SERVER", IPAddressRange: &IPRange{Start: "10.0.10.100", Stop: "10.0.10.254"}, GatewayIPAddressOverride: "10.0.10.2",
	}}
	if home.Management != "GATEWAY" || home.IPv4 == nil || home.IPv4.DHCP == nil || home.IPv4.DHCP.IPAddressRange == nil ||
		home.IPv4.HostIPAddress != want.HostIPAddress || home.IPv4.PrefixLength != want.PrefixLength ||
		!home.IPv4.AutoScaleEnabled || *home.IPv4.DHCP.IPAddressRange != *want.DHCP.IPAddressRange ||
		home.IPv4.DHCP.Mode != want.DHCP.Mode || home.IPv4.DHCP.GatewayIPAddressOverride != want.DHCP.GatewayIPAddressOverride {
		t.Errorf("Home = %+v, want IPv4 %+v", home, want)
	}
	if lab.IPv4 == nil || lab.IPv4.DHCP != nil {
		t.Errorf("Lab = %+v, want IPv4 without DHCP", lab)
	}
	if old.IPv4 != nil {
		t.Errorf("Old = %+v, want no IPv4 (a snapshot without details)", old)
	}
}

func TestReadErrors(t *testing.T) {
	tests := []struct {
		name    string
		change  func(map[string]string)
		wantErr string
	}{
		{name: "missing file", change: func(m map[string]string) { delete(m, ClientsFile) }, wantErr: "read snapshot"},
		{name: "invalid json", change: func(m map[string]string) { m[ZonesFile] = `{` }, wantErr: "decode "},
		{name: "invalid devices", change: func(m map[string]string) { m[DevicesFile] = `{` }, wantErr: "decode "},
		{name: "invalid filter", change: func(m map[string]string) {
			m[PoliciesFile] = `[{"source":{"trafficFilter":[]}}]`
		}, wantErr: "decode traffic filter"},
		{name: "invalid known filter", change: func(m map[string]string) {
			m[PoliciesFile] = `[{"source":{"trafficFilter":{"portFilter":[]}}}]`
		}, wantErr: "decode portFilter"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := complete()
			tt.change(files)
			dir := t.TempDir()
			writeSnapshot(t, dir, files)
			if _, err := Read(dir); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
	if _, err := Read(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("want error for a missing directory")
	}
}

func TestLatest(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"2026-12-20T194217Z", "2026-12-20T194243Z", "2025-01-01T000000Z", ".tmp-2027-01-01T000000Z-1", "notes"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "2030-01-01T000000Z"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := Latest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "2026-12-20T194243Z"); got != want {
		t.Errorf("Latest = %s, want %s (files and temporary directories are ignored)", got, want)
	}

	if _, err := Latest(t.TempDir()); err == nil || !strings.Contains(err.Error(), "run fwcheck export first") {
		t.Errorf("empty dir: err = %v", err)
	}
	if _, err := Latest(filepath.Join(dir, "missing")); err == nil {
		t.Error("missing dir: want error")
	}
}

func TestItemKeepsRawValues(t *testing.T) {
	var it Item
	if err := json.Unmarshal([]byte(`{"type":"PORT_NUMBER_RANGE","start":1,"stop":9}`), &it); err != nil {
		t.Fatal(err)
	}
	if string(it.Start) != "1" || string(it.Stop) != "9" {
		t.Errorf("%+v", it)
	}
}
