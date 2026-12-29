package report

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

var finished = time.Date(2026, 12, 22, 13, 0, 12, 0, time.FixedZone("CET", 3600))

func TestMessages(t *testing.T) {
	msgs, err := Messages("fwcheck", Summary{
		Passed: 297, Failed: 2, Skipped: 104, Finished: finished, Duration: 41400 * time.Millisecond, Version: "v1.2.3",
		NotPresent: []string{"printer"},
		Recovered:  []string{"Home → internet (IPv6) tcp/443: passed on the retry, at first expected allow, got timeout (line 12)"},
		Failures:   []string{"IoT → Home tcp/443: expected block, got connected (line 58)", "IoT → Home tcp/22: expected block, got connected (line 58)"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var topics []string
	for _, m := range msgs {
		topics = append(topics, m.Topic)
		if !m.Retain {
			t.Errorf("%s is not retained: Home Assistant would lose it on a restart", m.Topic)
		}
	}
	want := []string{
		"homeassistant/binary_sensor/fwcheck/firewall/config",
		"homeassistant/sensor/fwcheck/failed/config",
		"homeassistant/sensor/fwcheck/passed/config",
		"homeassistant/sensor/fwcheck/skipped/config",
		"homeassistant/sensor/fwcheck/failures/config",
		"homeassistant/sensor/fwcheck/last_run/config",
		"homeassistant/sensor/fwcheck/recovered/config",
		"fwcheck/state",
	}
	if strings.Join(topics, " ") != strings.Join(want, " ") {
		t.Errorf("topics = %v, want %v", topics, want)
	}

	var firewall map[string]any
	if err := json.Unmarshal(msgs[0].Payload, &firewall); err != nil {
		t.Fatal(err)
	}
	if tmpl, _ := firewall["json_attributes_template"].(string); !strings.Contains(tmpl, "'not_present': value_json.not_present") {
		t.Errorf("firewall attributes = %s, want the devices not present", tmpl)
	}
	if firewall["unique_id"] != "fwcheck_firewall" || firewall["state_topic"] != "fwcheck/state" || firewall["device_class"] != "problem" ||
		firewall["expire_after"] != float64(7200) || firewall["device"].(map[string]any)["sw_version"] != "v1.2.3" {
		t.Errorf("firewall entity = %v", firewall)
	}
	var failures map[string]any
	if err := json.Unmarshal(msgs[4].Payload, &failures); err != nil {
		t.Fatal(err)
	}
	if failures["value_template"] != "{{ value_json.failures_text }}" || failures["expire_after"] != float64(7200) {
		t.Errorf("failures = %v, want the text as state, expiring", failures)
	}
	var lastRun map[string]any
	if err := json.Unmarshal(msgs[5].Payload, &lastRun); err != nil {
		t.Fatal(err)
	}
	if _, ok := lastRun["expire_after"]; ok || lastRun["device_class"] != "timestamp" {
		t.Errorf("last run = %v, want a timestamp that never expires", lastRun)
	}

	var recovered map[string]any
	if err := json.Unmarshal(msgs[6].Payload, &recovered); err != nil {
		t.Fatal(err)
	}
	if recovered["value_template"] != "{{ value_json.recovered }}" || recovered["state_class"] != "measurement" ||
		recovered["json_attributes_template"] != "{{ {'tests': value_json.recovered_tests} | tojson }}" || recovered["expire_after"] != float64(7200) {
		t.Errorf("recovered = %v, want the count as state and the tests as attribute", recovered)
	}

	wantState := `{"status":"failed","passed":297,"failed":2,"skipped":104,"failures":["IoT → Home tcp/443: expected block, got connected (line 58)","IoT → Home tcp/22: expected block, got connected (line 58)"],"failures_not_listed":0,"failures_text":"2 failed: IoT → Home tcp/443: expected block, got connected (line 58); IoT → Home tcp/22: expected block, got connected (line 58)","not_present":["printer"],` +
		`"recovered":1,"recovered_tests":["Home → internet (IPv6) tcp/443: passed on the retry, at first expected allow, got timeout (line 12)"],"finished":"2026-12-22T12:00:12Z","duration_s":41}`
	if got := string(msgs[7].Payload); got != wantState {
		t.Errorf("state = %s\nwant    %s", got, wantState)
	}
}

func TestMessagesState(t *testing.T) {
	many := make([]string, 25)
	for i := range many {
		many[i] = fmt.Sprintf("failure %d", i)
	}
	tests := []struct {
		name string
		s    Summary
		want string // part of the state
	}{
		{"all passed", Summary{Passed: 3}, `"status":"ok","passed":3,"failed":0,"skipped":0,"failures":[],"failures_not_listed":0,"failures_text":"none","not_present":[],"recovered":0,"recovered_tests":[]`},
		{"many recovered", Summary{Passed: 25, Recovered: many}, `"recovered":25,"recovered_tests":["failure 0",`},
		{"many recovered, 20 listed", Summary{Passed: 25, Recovered: many}, `"failure 19"],"finished"`},
		{"many failures", Summary{Failed: 25, Failures: many}, `"failures_not_listed":5`},
		{"many failures as text", Summary{Failed: 25, Failures: many}, `"failures_text":"25 failed: failure 0; failure 1; `},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msgs, err := Messages("fwcheck/pi", tt.s)
			if err != nil {
				t.Fatal(err)
			}
			last := msgs[len(msgs)-1]
			if last.Topic != "fwcheck/pi/state" || !strings.Contains(string(last.Payload), tt.want) {
				t.Errorf("%s: %s, want %s", last.Topic, last.Payload, tt.want)
			}
			if !strings.HasPrefix(msgs[0].Topic, "homeassistant/binary_sensor/fwcheck_pi/") {
				t.Errorf("discovery topic %s, want the node id fwcheck_pi", msgs[0].Topic)
			}
		})
	}
}

func TestNodeID(t *testing.T) {
	if got := NodeID("home/fw check+#"); got != "home_fw_check__" {
		t.Errorf("NodeID = %q", got)
	}
}

func TestDiscovery(t *testing.T) {
	msgs, err := Discovery("fwcheck/pi", "v1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	full, err := Messages("fwcheck/pi", Summary{Version: "v1.2.3", Finished: finished})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 7 || len(full) != 8 {
		t.Fatalf("discovery %d, messages %d: want the 7 discovery messages, and the state on top", len(msgs), len(full))
	}
	for i, m := range msgs {
		if m.Topic != full[i].Topic || string(m.Payload) != string(full[i].Payload) || !m.Retain {
			t.Errorf("discovery %d = %s, want %s as in Messages, retained", i, m.Topic, full[i].Topic)
		}
		if strings.HasSuffix(m.Topic, "/state") {
			t.Errorf("discovery must not send a state: %s", m.Topic)
		}
	}
}

func TestFailuresText(t *testing.T) {
	long := strings.Repeat("Hegemann → gateway tcp/22: expected block, got connected (line 98)", 10)
	tests := []struct {
		name     string
		failed   int
		failures []string
		want     string
	}{
		{"none failed", 0, nil, "none"},
		{"failures", 2, []string{"a → b tcp/22", "a → b tcp/80"}, "2 failed: a → b tcp/22; a → b tcp/80"},
		{"count only", 3, nil, "3 failed"},
		{"cut at the limit", 1, []string{long}, string([]rune("1 failed: " + long)[:254]) + "…"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := failuresText(tt.failed, tt.failures)
			if got != tt.want {
				t.Errorf("failuresText = %q, want %q", got, tt.want)
			}
			if n := utf8.RuneCountInString(got); n > maxStateLen {
				t.Errorf("%d characters: Home Assistant rejects a state over %d", n, maxStateLen)
			}
		})
	}
}

func TestNetworkMessages(t *testing.T) {
	msgs, err := NetworkMessages("fwcheck/pi", "v1.2.3", []Network{
		{Name: "Home", VLAN: 10, Zone: "Internal", Status: "ok", Passed: 2, Rows: []Row{
			{To: "IoT", IP: 6, Expect: "allow", Status: "ok", Ports: []string{"tcp/22", "tcp/443"}, Line: 5},
		}},
		{Name: "Guest", VLAN: 50, Zone: "Hotspot", Status: "skipped"},
	}, []int{10, 30, 50})
	if err != nil {
		t.Fatal(err)
	}
	var topics []string
	for _, m := range msgs {
		topics = append(topics, m.Topic)
		if !m.Retain {
			t.Errorf("%s is not retained", m.Topic)
		}
	}
	want := []string{
		"homeassistant/sensor/fwcheck_pi/network_vlan10/config", "fwcheck/pi/network_vlan10",
		"homeassistant/sensor/fwcheck_pi/network_vlan50/config", "fwcheck/pi/network_vlan50",
		// VLAN 30 is gone: its entity is deleted, its state cleared
		"homeassistant/sensor/fwcheck_pi/network_vlan30/config", "fwcheck/pi/network_vlan30",
	}
	if !slices.Equal(topics, want) {
		t.Fatalf("topics = %q, want %q", topics, want)
	}
	var config map[string]any
	if err := json.Unmarshal(msgs[0].Payload, &config); err != nil {
		t.Fatal(err)
	}
	if config["name"] != "Home" || config["unique_id"] != "fwcheck_pi_network_vlan10" || config["state_topic"] != "fwcheck/pi/network_vlan10" ||
		config["json_attributes_topic"] != "fwcheck/pi/network_vlan10" || config["value_template"] != "{{ value_json.status }}" ||
		config["expire_after"] != float64(7200) {
		t.Errorf("config = %v", config)
	}
	if device, _ := config["device"].(map[string]any); device["sw_version"] != "v1.2.3" {
		t.Errorf("device = %v", config["device"])
	}
	wantState := `{"network":"Home","vlan":10,"zone":"Internal","status":"ok","passed":2,"failed":0,"skipped":0,"recovered":0,` +
		`"rows":[{"to":"IoT","ip":6,"expect":"allow","status":"ok","ports":["tcp/22","tcp/443"],"line":5}]}`
	if got := string(msgs[1].Payload); got != wantState {
		t.Errorf("state = %s\nwant    %s", got, wantState)
	}
	if got := string(msgs[3].Payload); !strings.Contains(got, `"rows":[]`) {
		t.Errorf("state without rows = %s", got)
	}
	if len(msgs[4].Payload) != 0 || len(msgs[5].Payload) != 0 {
		t.Error("the messages of a removed network must be empty")
	}
}
