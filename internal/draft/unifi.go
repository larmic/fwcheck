package draft

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/larmic/fwcheck/internal/snapshot"
	"github.com/larmic/fwcheck/internal/spec"
)

// unifiKey is the identity of a UniFi device among the devices of the draft: a policy that names
// its address gets the same device.
func unifiKey(d snapshot.Device) string { return "unifi:" + cmp.Or(d.ID, d.MACAddress, d.IPAddress) }

// registerUnifiDevices makes the UniFi devices known by their addresses like clients, so a policy
// that names a switch by its address calls it by its name. A client with the address wins.
func (b *builder) registerUnifiDevices() {
	for _, d := range b.s.Devices {
		c := snapshot.Client{ID: unifiKey(d), Name: cmp.Or(d.Name, d.Model), IPAddress: d.IPAddress, MACAddress: d.MACAddress}
		if _, ok := b.clientsByIP[d.IPAddress]; !ok && d.IPAddress != "" {
			b.clientsByIP[d.IPAddress] = c
		}
		if mac := strings.ToLower(d.MACAddress); mac != "" {
			if _, ok := b.clientsByMAC[mac]; !ok {
				b.clientsByMAC[mac] = c
			}
		}
	}
}

// unifiDevices adds the UniFi devices (switches, access points) as targets: whoever reaches the
// management of a switch can reconfigure the network, and a checker often has no namespace in the
// network they are in (UniFi's default network, VLAN 1, is untagged only). A test to the device
// itself needs none. Every line to the device's zone or network gets a line below it with the
// same verdict for the devices; lines from the device's own zone or network are left out, as
// traffic inside a network does not pass the firewall. The gateway is tested as gateway; devices
// that were not online at the export are listed in the notes instead, a test to them says nothing.
func (b *builder) unifiDevices() {
	if b.s.Devices == nil {
		b.spec.Notes = append(b.spec.Notes, "the snapshot has no UniFi devices (devices.json): export again with this version to test switches and access points")
		return
	}
	gateways := make(map[netip.Addr]bool)
	for _, n := range b.s.Networks {
		if n.IPv4 == nil {
			continue
		}
		if a, err := netip.ParseAddr(n.IPv4.HostIPAddress); err == nil {
			gateways[a] = true
		}
	}

	type infra struct{ name, network, zone string }
	var found []infra
	for _, d := range b.s.Devices {
		label := cmp.Or(d.Name, d.Model, d.MACAddress)
		addr, err := netip.ParseAddr(d.IPAddress)
		if slices.Contains(d.Features, "gateway") || (err == nil && gateways[addr]) {
			continue // tested as gateway
		}
		if err != nil || !addr.Is4() {
			b.spec.Notes = append(b.spec.Notes, fmt.Sprintf("UniFi device %q has no IPv4 address, not tested", label))
			continue
		}
		if d.State != snapshot.DeviceOnline {
			b.spec.Notes = append(b.spec.Notes, fmt.Sprintf("UniFi device %q was %s at the export, not tested", label, strings.ToLower(cmp.Or(d.State, "not online"))))
			continue
		}
		i := slices.IndexFunc(b.s.Networks, func(n snapshot.Network) bool { return n.Enabled && subnetOf(n).Contains(addr) })
		z, ok := b.zones[b.s.Networks[max(i, 0)].ZoneID]
		if i < 0 || !ok {
			b.spec.Notes = append(b.spec.Notes, fmt.Sprintf("UniFi device %q: %s is in no network of the snapshot, not tested (a gateway shows its WAN address here; it is tested as gateway)", label, addr))
			continue
		}
		comment := strings.TrimSpace("UniFi " + d.Model)
		name := slug(label)
		if name == "" || name == spec.Gateway || name == spec.Internet {
			name = strings.TrimPrefix(name+"-device", "-") // the reserved names of the file
		}
		name = b.device("client:"+unifiKey(d), name, []string{addr.String()}, comment)
		b.spec.Devices[b.deviceIndex["client:"+unifiKey(d)]].Comment = comment
		found = append(found, infra{name, b.s.Networks[i].Name, z.Name})
	}
	if len(found) == 0 {
		return
	}

	networks := make(map[string]bool)
	for _, n := range b.spec.Networks {
		networks[n.Name] = true
	}
	fromNetworks := func(from []string) bool {
		return !slices.ContainsFunc(from, func(f string) bool { return !strings.HasPrefix(f, spec.ZonePrefix) && !networks[f] })
	}

	var out []spec.Expectation
	for _, e := range b.spec.Expect {
		out = append(out, e)
		if !fromNetworks(e.From) || e.IP == spec.IPv6 {
			continue // a device as source: the checker cannot send as it; UniFi devices are tested over IPv4
		}
		var to, in []string
		for _, d := range found {
			target := slices.Contains(e.To, spec.Zone(d.zone)) || slices.Contains(e.To, d.network)
			inside := slices.Contains(e.From, spec.Zone(d.zone)) || slices.Contains(e.From, d.network)
			if target && !inside && !slices.Contains(to, d.name) {
				to = append(to, d.name)
				if !slices.Contains(in, d.network) {
					in = append(in, d.network)
				}
			}
		}
		if to == nil {
			continue
		}
		c := e
		c.To = to
		c.Comment = "UniFi devices in " + strings.Join(in, ", ") + ", as above"
		out = append(out, c)
	}
	b.spec.Expect = out
}
