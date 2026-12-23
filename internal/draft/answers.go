package draft

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/larmic/fwcheck/internal/plan"
	"github.com/larmic/fwcheck/internal/snapshot"
	"github.com/larmic/fwcheck/internal/spec"
)

// answers makes the draft say what the firewall does, not only what its matrix shows: a
// connection needs its answers too. For every pair of networks the draft allows, it looks at
// the other direction, where UniFi applies the policies in order to the answers as well. If the
// first policy that matches them blocks, no connection comes about, and the draft expects block,
// naming that policy.
//
// UniFi's own rules do this: "Isolated Networks" blocks everything from an isolated network,
// answers included, and "Post-Authorization Restrictions" blocks everything from a guest network
// to private addresses, before the rule that allows return traffic.
func (b *builder) answers() {
	byName := make(map[string]snapshot.Network)
	for _, n := range b.s.Networks {
		if n.Enabled {
			byName[n.Name] = n
		}
	}
	zoneOf := func(n snapshot.Network) string { return b.zones[n.ZoneID].Name }

	// the network pairs with at least one allowed test, and what blocks their answers
	type pair struct{ from, to string }
	blockedBy := make(map[pair]snapshot.Policy)
	seen := make(map[pair]bool)
	for _, t := range plan.Build(b.spec).Tests {
		p := pair{t.From, t.To}
		dst, ok := byName[t.To]
		if !t.Allow || !ok || seen[p] {
			continue
		}
		seen[p] = true
		if policy, blocked := b.answerBlocked(dst, byName[t.From]); blocked {
			blockedBy[p] = policy
		}
	}
	if len(blockedBy) == 0 {
		return
	}

	// one line per source zone and target network where the same policy blocks every network of
	// the zone that has an allowed test to the target, otherwise one per source network
	type line struct {
		zone, from, to string // zone of the source, the source (zone:<name> or a network), the target network
		policy         snapshot.Policy
	}
	var lines []line
	done := make(map[pair]bool)
	keys := slices.SortedFunc(func(yield func(pair) bool) {
		for p := range blockedBy {
			if !yield(p) {
				return
			}
		}
	}, func(a, c pair) int {
		return cmp.Or(cmp.Compare(byName[a.from].VLANID, byName[c.from].VLANID), cmp.Compare(byName[a.to].VLANID, byName[c.to].VLANID))
	})
	for _, p := range keys {
		if done[p] {
			continue
		}
		zone, policy := zoneOf(byName[p.from]), blockedBy[p]
		whole := true
		for _, n := range b.spec.Networks {
			if n.Zone != zone || n.Name == p.to {
				continue
			}
			q := pair{n.Name, p.to}
			if !seen[q] {
				continue // no allowed test from this network to the target anyway
			}
			if other, ok := blockedBy[q]; !ok || other.ID != policy.ID {
				whole = false
				break
			}
		}
		if whole {
			for _, n := range b.spec.Networks {
				if n.Zone == zone {
					done[pair{n.Name, p.to}] = true
				}
			}
			lines = append(lines, line{zone, spec.Zone(zone), p.to, policy})
			continue
		}
		done[p] = true
		lines = append(lines, line{zone, p.from, p.to, policy})
	}

	for _, l := range lines {
		to := byName[l.to]
		e := spec.Expectation{
			Group: "from zone " + l.zone, From: []string{l.from}, To: []string{l.to}, Allow: false, IP: answersIP(l.policy),
			Comment: fmt.Sprintf("answers blocked by %s (%s → %s)", ref(l.policy), zoneOf(to), l.zone),
		}
		last := -1
		for i, x := range b.spec.Expect {
			if x.Group == e.Group {
				last = i
			}
		}
		b.spec.Expect = slices.Insert(b.spec.Expect, last+1, e)
	}

	// a zone pair whose matrix cell allows while every network of the target zone is blocked
	// from the whole source zone: UniFi shows "Allow All", the firewall blocks
	for _, zl := range b.spec.Expect {
		if !zl.Allow || len(zl.From) != 1 || len(zl.To) != 1 || len(zl.Ports) > 0 ||
			!strings.HasPrefix(zl.From[0], spec.ZonePrefix) || !strings.HasPrefix(zl.To[0], spec.ZonePrefix) {
			continue
		}
		srcZone, dstZone := strings.TrimPrefix(zl.From[0], spec.ZonePrefix), strings.TrimPrefix(zl.To[0], spec.ZonePrefix)
		var policies []string
		all := true
		for _, n := range b.spec.Networks {
			if n.Zone != dstZone {
				continue
			}
			i := slices.IndexFunc(lines, func(l line) bool { return l.from == zl.From[0] && l.to == n.Name })
			if i < 0 {
				all = false
				break
			}
			if r := ref(lines[i].policy); !slices.Contains(policies, r) {
				policies = append(policies, r)
			}
		}
		if all && len(policies) > 0 {
			b.spec.Notes = append(b.spec.Notes, fmt.Sprintf("%s → %s: UniFi's matrix allows, but %s blocks the answers, so the firewall blocks; "+
				"set the matrix to block to make it say so", srcZone, dstZone, strings.Join(policies, " and ")))
		}
	}
}

// answerBlocked reports whether the answers from dst to src are blocked: the first policy of the
// pair dst → src that matches them blocks.
func (b *builder) answerBlocked(dst, src snapshot.Network) (snapshot.Policy, bool) {
	var policies []snapshot.Policy
	for _, p := range b.s.Policies {
		if p.Enabled && p.Source.ZoneID == dst.ZoneID && p.Destination.ZoneID == src.ZoneID {
			policies = append(policies, p)
		}
	}
	slices.SortStableFunc(policies, func(a, c snapshot.Policy) int { return cmp.Compare(a.Index, c.Index) })
	for _, p := range policies {
		if !matchesAnswers(p) || !b.covers(p.Source.TrafficFilter, dst) || !b.covers(p.Destination.TrafficFilter, src) {
			continue
		}
		return p, !allows(p)
	}
	return snapshot.Policy{}, false
}

// answersIP is the IP version a line for blocked answers is about: what matchesAnswers and covers
// know is IPv4, so a policy that names addresses, or is about IPv4 only, blocks the answers over
// IPv4; one for whole zones blocks them over both.
func answersIP(p snapshot.Policy) int {
	named := func(f *snapshot.TrafficFilter) bool { return f != nil && f.IPAddress != nil }
	if p.IPProtocolScope.IPVersion == "IPV4" || named(p.Source.TrafficFilter) || named(p.Destination.TrafficFilter) {
		return spec.IPv4
	}
	return 0
}

// matchesAnswers reports whether a policy applies to the answers of a TCP connection: established
// traffic over IPv4. When it is not sure, it says no, so the policy is passed over.
func matchesAnswers(p snapshot.Policy) bool {
	if p.IPProtocolScope.IPVersion == "IPV6" {
		return false
	}
	if len(p.ConnectionStateFilter) > 0 && !slices.Contains(p.ConnectionStateFilter, "ESTABLISHED") {
		return false
	}
	if f := p.IPProtocolScope.ProtocolFilter; f != nil {
		if f.Preset != nil || f.Protocol == nil {
			return false
		}
		tcp := f.Protocol.Name == "TCP" || f.Protocol.Name == "TCP_UDP"
		return tcp != f.MatchOpposite
	}
	return true
}

// covers reports whether a traffic filter matches every address of a network. Ports are never
// covered: an answer goes to a port the client picked. When it is not sure, it says no.
func (b *builder) covers(f *snapshot.TrafficFilter, n snapshot.Network) bool {
	if f == nil {
		return true
	}
	if len(f.Other) > 0 || f.Port != nil || f.MACAddress != nil {
		return false
	}
	if f.Network != nil && slices.Contains(f.Network.NetworkIDs, n.ID) == f.Network.MatchOpposite {
		return false
	}
	if f.IPAddress != nil {
		subnet := subnetOf(n)
		if !subnet.IsValid() || f.IPAddress.MatchOpposite {
			return false
		}
		items, reason := b.items(f.IPAddress)
		if reason != "" || !slices.ContainsFunc(items, func(it snapshot.Item) bool { return itemCovers(it, subnet) }) {
			return false
		}
	}
	return true
}

// itemCovers reports whether a subnet item of an address filter contains the whole subnet.
func itemCovers(it snapshot.Item, subnet netip.Prefix) bool {
	v := strings.Trim(string(it.Value), `"`)
	p, err := netip.ParsePrefix(v)
	return err == nil && p.Bits() <= subnet.Bits() && p.Contains(subnet.Addr())
}
