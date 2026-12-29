// Package report turns the results of a run into MQTT messages for Home Assistant: discovery
// messages that create a device "fwcheck" with its entities, and one state message they all read.
// All are retained, so Home Assistant knows the device and the last result after a restart.
package report

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/larmic/fwcheck/internal/mqtt"
)

// DiscoveryPrefix is where Home Assistant looks for MQTT discovery messages (its default).
const DiscoveryPrefix = "homeassistant"

// ExpireAfter is how long Home Assistant keeps a result: without a newer one it shows the
// entities as unavailable, so a checker that stopped running does not go unnoticed. Twice the
// hourly timer of the guide.
const ExpireAfter = 2 * time.Hour

// maxFailures limits the failures listed in the state message; the count is always complete.
const maxFailures = 20

// maxStateLen is the longest state Home Assistant accepts (characters); a longer one is rejected.
const maxStateLen = 255

// Summary is the outcome of a run.
type Summary struct {
	Passed, Failed, Skipped int
	Failures                []string // one line per failed test, e.g. "IoT → Home tcp/443: expected block, got connected (line 58)"
	NotPresent              []string // devices that did not answer in their network, their tests skipped
	Recovered               []string // one line per test that failed at first and passed on the retry
	Finished                time.Time
	Duration                time.Duration
	Version                 string // of fwcheck
}

// state is the payload of the state message; every entity takes its value from it.
type state struct {
	Status    string   `json:"status"` // "ok" or "failed"
	Passed    int      `json:"passed"`
	Failed    int      `json:"failed"`
	Skipped   int      `json:"skipped"`
	Failures  []string `json:"failures"`
	More      int      `json:"failures_not_listed"`
	Text      string   `json:"failures_text"` // the state of the entity Failures: "none" or "2 failed: …"
	Absent    []string `json:"not_present"`   // devices off or asleep: their tests were skipped
	Recovered int      `json:"recovered"`     // tests that passed only on the retry, counted in passed
	// the first maxFailures of them: a short outage of the uplink, not the firewall
	RecoveredTests []string `json:"recovered_tests"`
	Finished       string   `json:"finished"`
	DurationS      int      `json:"duration_s"`
}

// entity is one entity of the device, as Home Assistant's MQTT discovery describes it.
type entity struct {
	component, object string
	config            map[string]any
}

var unsafe = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// NodeID turns a topic into the id of the device in Home Assistant, e.g. "fwcheck/pi" → "fwcheck_pi".
func NodeID(topic string) string { return unsafe.ReplaceAllString(topic, "_") }

// Messages returns the discovery messages and the state message, all to be retained. topic is
// the base topic: the state goes to <topic>/state.
func Messages(topic string, s Summary) ([]mqtt.Message, error) {
	msgs, err := Discovery(topic, s.Version)
	if err != nil {
		return nil, err
	}
	st := state{
		Status: "ok", Passed: s.Passed, Failed: s.Failed, Skipped: s.Skipped, Failures: s.Failures,
		Finished: s.Finished.UTC().Format(time.RFC3339), DurationS: int(s.Duration.Round(time.Second).Seconds()),
	}
	if st.Failures == nil {
		st.Failures = []string{}
	}
	st.Text = failuresText(s.Failed, s.Failures)
	st.Absent = s.NotPresent
	if st.Absent == nil {
		st.Absent = []string{}
	}
	st.Recovered, st.RecoveredTests = len(s.Recovered), s.Recovered
	if st.RecoveredTests == nil {
		st.RecoveredTests = []string{}
	}
	if len(st.RecoveredTests) > maxFailures {
		st.RecoveredTests = st.RecoveredTests[:maxFailures]
	}
	if len(st.Failures) > maxFailures {
		st.More = len(st.Failures) - maxFailures
		st.Failures = st.Failures[:maxFailures]
	}
	if s.Failed > 0 {
		st.Status = "failed"
	}
	payload, err := json.Marshal(st)
	if err != nil {
		return nil, fmt.Errorf("state: %w", err)
	}
	return append(msgs, mqtt.Message{Topic: topic + "/state", Payload: payload, Retain: true}), nil
}

// failuresText is the failures as one line Home Assistant can keep as a state: its logbook and history
// record state changes only, not attributes, so this is what shows there what went wrong. Cut at the
// state's length limit; the attribute failures of Firewall keeps up to 20 lines in full.
func failuresText(failed int, failures []string) string {
	if failed == 0 {
		return "none"
	}
	text := fmt.Sprintf("%d failed", failed)
	if len(failures) > 0 {
		text += ": " + strings.Join(failures, "; ")
	}
	if utf8.RuneCountInString(text) <= maxStateLen {
		return text
	}
	runes := []rune(text)
	return string(runes[:maxStateLen-1]) + "…"
}

// Discovery returns the retained discovery messages alone: they create the device and its
// entities in Home Assistant, which show no value until the first state message.
func Discovery(topic, version string) ([]mqtt.Message, error) {
	node := NodeID(topic)
	stateTopic := topic + "/state"
	device := map[string]any{
		"identifiers":  []string{node},
		"name":         "fwcheck",
		"model":        "fwcheck",
		"manufacturer": "fwcheck",
		"sw_version":   version,
	}
	expire := int(ExpireAfter.Seconds())
	entities := []entity{
		{"binary_sensor", "firewall", map[string]any{
			"name":                     "Firewall",
			"device_class":             "problem",
			"value_template":           "{{ 'ON' if value_json.failed > 0 else 'OFF' }}",
			"json_attributes_topic":    stateTopic,
			"json_attributes_template": "{{ {'failures': value_json.failures, 'failures_not_listed': value_json.failures_not_listed, 'not_present': value_json.not_present} | tojson }}",
			"expire_after":             expire,
		}},
		{"sensor", "failed", map[string]any{
			"name": "Failed tests", "icon": "mdi:shield-alert", "state_class": "measurement",
			"value_template": "{{ value_json.failed }}", "expire_after": expire,
		}},
		{"sensor", "passed", map[string]any{
			"name": "Passed tests", "icon": "mdi:shield-check", "state_class": "measurement",
			"value_template": "{{ value_json.passed }}", "expire_after": expire,
		}},
		{"sensor", "skipped", map[string]any{
			"name": "Skipped tests", "icon": "mdi:shield-off-outline", "state_class": "measurement",
			"value_template": "{{ value_json.skipped }}", "expire_after": expire,
		}},
		// the reasons as a state, so they reach the logbook ("Activity") and the history
		{"sensor", "failures", map[string]any{
			"name": "Failures", "icon": "mdi:alert-circle-outline",
			"value_template": "{{ value_json.failures_text }}", "expire_after": expire,
		}},
		// no expiry: when the checker stops, this still tells since when
		{"sensor", "last_run", map[string]any{
			"name": "Last run", "device_class": "timestamp", "value_template": "{{ value_json.finished }}",
		}},
		// no alarm: these passed, but a history of them shows an uplink that drops, e.g. every night
		{"sensor", "recovered", map[string]any{
			"name": "Recovered tests", "icon": "mdi:shield-refresh", "state_class": "measurement",
			"value_template": "{{ value_json.recovered }}", "expire_after": expire,
			"json_attributes_topic":    stateTopic,
			"json_attributes_template": "{{ {'tests': value_json.recovered_tests} | tojson }}",
		}},
	}

	var msgs []mqtt.Message
	for _, e := range entities {
		e.config["unique_id"] = node + "_" + e.object
		e.config["state_topic"] = stateTopic
		e.config["device"] = device
		payload, err := json.Marshal(e.config)
		if err != nil {
			return nil, fmt.Errorf("discovery of %s: %w", e.object, err)
		}
		msgs = append(msgs, mqtt.Message{
			Topic: fmt.Sprintf("%s/%s/%s/%s/config", DiscoveryPrefix, e.component, node, e.object), Payload: payload, Retain: true,
		})
	}
	return msgs, nil
}
