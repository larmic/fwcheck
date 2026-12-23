// Package snapshot describes the files `fwcheck export` writes and reads them back.
package snapshot

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"
)

// File names inside a snapshot directory.
const (
	ZonesFile                = "zones.json"
	PoliciesFile             = "policies.json"
	TrafficMatchingListsFile = "traffic-matching-lists.json"
	NetworksFile             = "networks.json"
	ClientsFile              = "clients.json"
	DevicesFile              = "devices.json"
	ManifestFile             = "snapshot.json"

	// DraftFile is written by `fwcheck draft` next to the files it is derived from.
	DraftFile = "fwcheck.draft.yaml"
)

// DirLayout names snapshot directories; it sorts chronologically and contains no colons.
const DirLayout = "2006-01-02T150405Z"

var dirPattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{6}Z$`)

// Site is a UniFi site as recorded in the manifest.
type Site struct {
	ID                string `json:"id"`
	InternalReference string `json:"internalReference"`
	Name              string `json:"name"`
}

// Manifest describes the snapshot it is part of.
type Manifest struct {
	ExportedAt         time.Time      `json:"exportedAt"`
	FwcheckVersion     string         `json:"fwcheckVersion"`
	Console            string         `json:"console"`
	ApplicationVersion string         `json:"applicationVersion"`
	Site               Site           `json:"site"`
	Counts             map[string]int `json:"counts"`
}

// Zone is a firewall zone.
type Zone struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	NetworkIDs []string `json:"networkIds"`
}

// Network is a network (VLAN). Management tells who runs it: GATEWAY for a network with its
// subnet and DHCP on the UniFi gateway. IPv4 is only in the details of such a network, which
// fwcheck export fetches since it needs them for fwcheck netns; nil for an older snapshot, a
// network not managed by the gateway or a UniFi Network without the details endpoint.
type Network struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Enabled    bool        `json:"enabled"`
	VLANID     int         `json:"vlanId"`
	ZoneID     string      `json:"zoneId"`
	Default    bool        `json:"default"` // UniFi's default network (VLAN 1)
	Management string      `json:"management"`
	IPv4       *IPv4Config `json:"ipv4Configuration"`
	IPv6       *IPv6Config `json:"ipv6Configuration"` // nil: no IPv6 in this network
}

// IPv6Config is the IPv6 setup of a network, e.g. PREFIX_DELEGATION from the WAN. Only in the
// details of a network, like IPv4.
type IPv6Config struct {
	InterfaceType string `json:"interfaceType"`
}

// IPv4Config is the IPv4 setup of a network managed by the gateway: the gateway's own address
// with the prefix length of the subnet, and DHCP.
type IPv4Config struct {
	HostIPAddress    string      `json:"hostIpAddress"`
	PrefixLength     int         `json:"prefixLength"`
	AutoScaleEnabled bool        `json:"autoScaleEnabled"`
	DHCP             *DHCPConfig `json:"dhcpConfiguration"`
}

// DHCPConfig is the DHCP of a network; nil in IPv4Config means no DHCP at all. Mode SERVER is
// the gateway handing out IPAddressRange.
type DHCPConfig struct {
	Mode                     string   `json:"mode"`
	IPAddressRange           *IPRange `json:"ipAddressRange"`
	GatewayIPAddressOverride string   `json:"gatewayIpAddressOverride"`
}

// IPRange is a range of addresses, both ends included.
type IPRange struct {
	Start string `json:"start"`
	Stop  string `json:"stop"`
}

// Client is a device known to the console.
type Client struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	IPAddress  string `json:"ipAddress"`
	MACAddress string `json:"macAddress"`
}

// Device is a UniFi device adopted by the console: a switch, an access point, the gateway. Its
// management address is what fwcheck draft tests directly, as a target.
type Device struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Model      string   `json:"model"`
	MACAddress string   `json:"macAddress"`
	IPAddress  string   `json:"ipAddress"`
	State      string   `json:"state"`    // ONLINE when it is up
	Features   []string `json:"features"` // e.g. switching, accessPoint
}

// DeviceOnline is the State of a device that is up.
const DeviceOnline = "ONLINE"

// TrafficMatchingList is a named list of ports or IP addresses that policies refer to.
type TrafficMatchingList struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Type  string `json:"type"`
	Items []Item `json:"items"`
}

// Item is an entry of a filter or a list, for example {"type":"PORT_NUMBER","value":445}.
type Item struct {
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value"`
	Start json.RawMessage `json:"start"`
	Stop  json.RawMessage `json:"stop"`
}

// Policy is a firewall policy. Policies of a zone pair are applied in Index order.
type Policy struct {
	ID                    string   `json:"id"`
	Name                  string   `json:"name"`
	Description           string   `json:"description"`
	Enabled               bool     `json:"enabled"`
	Index                 int64    `json:"index"`
	Action                Action   `json:"action"`
	Source                Endpoint `json:"source"`
	Destination           Endpoint `json:"destination"`
	IPProtocolScope       Scope    `json:"ipProtocolScope"`
	ConnectionStateFilter []string `json:"connectionStateFilter"`
	Metadata              Metadata `json:"metadata"`
}

// Origin values of Metadata.
const (
	OriginSystem  = "SYSTEM_DEFINED"
	OriginUser    = "USER_DEFINED"
	OriginDerived = "DERIVED"
)

// Metadata tells who created a policy.
type Metadata struct {
	Origin string `json:"origin"`
}

// Action is what a policy does with matching traffic: ALLOW, BLOCK or REJECT.
type Action struct {
	Type string `json:"type"`
}

// Endpoint is the source or destination of a policy.
type Endpoint struct {
	ZoneID        string         `json:"zoneId"`
	TrafficFilter *TrafficFilter `json:"trafficFilter"`
}

// TrafficFilter narrows an endpoint. Other lists the keys of filters fwcheck does not know.
type TrafficFilter struct {
	IPAddress  *ValueFilter
	Port       *ValueFilter
	Network    *NetworkFilter
	MACAddress *MACFilter
	Other      []string
}

// ValueFilter matches IP addresses or ports, given inline or as a traffic matching list.
type ValueFilter struct {
	MatchOpposite         bool   `json:"matchOpposite"`
	Items                 []Item `json:"items"`
	TrafficMatchingListID string `json:"trafficMatchingListId"`
}

// NetworkFilter matches networks.
type NetworkFilter struct {
	MatchOpposite bool     `json:"matchOpposite"`
	NetworkIDs    []string `json:"networkIds"`
}

// MACFilter matches devices by MAC address.
type MACFilter struct {
	MACAddresses []string `json:"macAddresses"`
}

// UnmarshalJSON decodes the known filters and records the names of all others.
func (f *TrafficFilter) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("decode traffic filter: %w", err)
	}
	for key, value := range raw {
		var err error
		switch key {
		case "type":
			continue
		case "ipAddressFilter":
			err = json.Unmarshal(value, &f.IPAddress)
		case "portFilter":
			err = json.Unmarshal(value, &f.Port)
		case "networkFilter":
			err = json.Unmarshal(value, &f.Network)
		case "macAddressFilter":
			err = json.Unmarshal(value, &f.MACAddress)
		default:
			f.Other = append(f.Other, key)
		}
		if err != nil {
			return fmt.Errorf("decode %s: %w", key, err)
		}
	}
	slices.Sort(f.Other)
	return nil
}

// Scope restricts a policy to an IP version and protocols.
type Scope struct {
	IPVersion      string          `json:"ipVersion"`
	ProtocolFilter *ProtocolFilter `json:"protocolFilter"`
}

// ProtocolFilter matches a protocol (e.g. TCP, UDP, TCP_UDP, ICMP) or a preset.
type ProtocolFilter struct {
	MatchOpposite bool  `json:"matchOpposite"`
	Protocol      *Name `json:"protocol"`
	Preset        *Name `json:"preset"`
}

// Name is a named value.
type Name struct {
	Name string `json:"name"`
}

// Snapshot is a complete export.
type Snapshot struct {
	Dir      string
	Manifest Manifest
	Zones    []Zone
	Networks []Network
	Policies []Policy
	Lists    []TrafficMatchingList
	Clients  []Client
	Devices  []Device // nil for a snapshot from before fwcheck exported devices
}

// Read reads the snapshot in dir.
func Read(dir string) (*Snapshot, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open snapshot: %w", err)
	}
	defer func() { _ = root.Close() }()

	s := &Snapshot{Dir: dir}
	for file, into := range map[string]any{
		ManifestFile:             &s.Manifest,
		ZonesFile:                &s.Zones,
		NetworksFile:             &s.Networks,
		PoliciesFile:             &s.Policies,
		TrafficMatchingListsFile: &s.Lists,
		ClientsFile:              &s.Clients,
	} {
		if err := readJSON(root, dir, file, into); err != nil {
			return nil, err
		}
	}
	// optional: snapshots of older versions of fwcheck have no devices
	if err := readJSON(root, dir, DevicesFile, &s.Devices); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return s, nil
}

func readJSON(root *os.Root, dir, file string, into any) error {
	data, err := root.ReadFile(file)
	if err != nil {
		return fmt.Errorf("read snapshot: %w", err)
	}
	if err := json.Unmarshal(data, into); err != nil {
		return fmt.Errorf("decode %s: %w", filepath.Join(dir, file), err)
	}
	return nil
}

// Latest returns the newest snapshot directory in exportDir.
func Latest(exportDir string) (string, error) {
	entries, err := os.ReadDir(exportDir)
	if err != nil {
		return "", fmt.Errorf("list snapshots: %w", err)
	}
	var newest string
	for _, e := range entries {
		if e.IsDir() && dirPattern.MatchString(e.Name()) && e.Name() > newest {
			newest = e.Name()
		}
	}
	if newest == "" {
		return "", errors.New("no snapshot in " + exportDir + ", run fwcheck export first")
	}
	return filepath.Join(exportDir, newest), nil
}
