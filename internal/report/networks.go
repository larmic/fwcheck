package report

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"

	"github.com/larmic/fwcheck/internal/mqtt"
)

// Network is the outcome of a run for one source network: one entity in Home Assistant, whose
// attributes are the rows of the output for that network.
type Network struct {
	Name    string `json:"network"`
	VLAN    int    `json:"vlan"`
	Zone    string `json:"zone"`
	Status  string `json:"status"` // ok, failed, or skipped when nothing was tested from it
	Passed  int    `json:"passed"`
	Failed  int    `json:"failed"`
	Skipped int    `json:"skipped"`
	// Recovered are the passed tests that failed at first and passed on the retry
	Recovered int   `json:"recovered"`
	Rows      []Row `json:"rows"`
}

// Row is one row of the output: a target, the IP version, the expectation, the result and the ports.
type Row struct {
	To     string   `json:"to"`
	IP     int      `json:"ip"`
	Expect string   `json:"expect"` // allow or block
	Status string   `json:"status"` // ok, FAIL or skip
	Ports  []string `json:"ports"`
	Reason string   `json:"reason,omitempty"`
	Line   int      `json:"line"`
}

// networkObject is the object id of a network's entity. It is the VLAN, not the name: renaming a
// network in UniFi keeps its entity, its history and the dashboards that use it.
func networkObject(vlan int) string { return "network_vlan" + strconv.Itoa(vlan) }

// NetworkMessages returns, retained, the discovery and the state of an entity per network, and
// empty messages for the VLANs of removed: an empty retained discovery message deletes the entity
// in Home Assistant, an empty state clears what the broker kept for it. removed are the VLANs an
// earlier run reported that are no longer in the desired state.
func NetworkMessages(topic, version string, networks []Network, removed []int) ([]mqtt.Message, error) {
	node := NodeID(topic)
	device := map[string]any{"identifiers": []string{node}, "name": "fwcheck", "model": "fwcheck", "manufacturer": "fwcheck", "sw_version": version}
	var msgs []mqtt.Message
	for _, n := range networks {
		object := networkObject(n.VLAN)
		stateTopic := topic + "/" + object
		config := map[string]any{
			"name":                  n.Name,
			"unique_id":             node + "_" + object,
			"icon":                  "mdi:lan",
			"state_topic":           stateTopic,
			"value_template":        "{{ value_json.status }}",
			"json_attributes_topic": stateTopic,
			"expire_after":          int(ExpireAfter.Seconds()),
			"device":                device,
		}
		if n.Rows == nil {
			n.Rows = []Row{}
		}
		discovery, err := json.Marshal(config)
		if err != nil {
			return nil, fmt.Errorf("discovery of network %s: %w", n.Name, err)
		}
		state, err := json.Marshal(n)
		if err != nil {
			return nil, fmt.Errorf("state of network %s: %w", n.Name, err)
		}
		msgs = append(msgs,
			mqtt.Message{Topic: configTopic(node, object), Payload: discovery, Retain: true},
			mqtt.Message{Topic: stateTopic, Payload: state, Retain: true})
	}
	for _, vlan := range removed {
		if slices.ContainsFunc(networks, func(n Network) bool { return n.VLAN == vlan }) {
			continue
		}
		object := networkObject(vlan)
		msgs = append(msgs,
			mqtt.Message{Topic: configTopic(node, object), Payload: []byte{}, Retain: true},
			mqtt.Message{Topic: topic + "/" + object, Payload: []byte{}, Retain: true})
	}
	return msgs, nil
}

func configTopic(node, object string) string {
	return fmt.Sprintf("%s/sensor/%s/%s/config", DiscoveryPrefix, node, object)
}
