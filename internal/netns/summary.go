package netns

import (
	"fmt"
	"io"
	"slices"
	"strings"
)

// WriteSummary tells what fwcheck netns worked out and what install-netns.sh will do: the table
// of namespaces with everything that is not the usual case, the steps of the script, how to
// review and run it, and the test clients to name in UniFi afterwards. native says how the
// native network was found, e.g. "eth0 has 10.0.1.100/24 in it".
func WriteSummary(w io.Writer, s *Setup, src Source, native string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Read %s and %s: %d networks to test.\n", src.Snapshot, src.Spec, len(s.Namespaces))
	fmt.Fprintf(&b, "Native network: %s (VLAN %d), %s.\n\n", s.Native, s.NativeVLAN, native)

	// a note every network has is said once, below the table
	allAutoScale := len(s.Namespaces) > 1 && !slices.ContainsFunc(s.Namespaces, func(n Namespace) bool {
		return !slices.Contains(n.Notes, autoScaleNote)
	})
	fmt.Fprintf(&b, "  %4s  %-16s  %-18s  %-15s  %-11s  %s\n", "VLAN", "network", "checker address", "gateway", "DHCP", "MAC")
	for _, n := range s.Namespaces {
		fmt.Fprintf(&b, "  %4d  %-16s  %-18s  %-15s  %-11s  %s\n", n.VLAN, oneLine(n.Network), n.Addr, n.Gateway, n.DHCP, n.MAC)
		if n.Native {
			fmt.Fprintf(&b, "        untagged on %s: a macvlan next to %s's own address\n", s.Parent, s.Parent)
		}
		for _, note := range n.Notes {
			if !allAutoScale || note != autoScaleNote {
				fmt.Fprintf(&b, "        %s\n", note)
			}
		}
	}
	if len(s.Left) > 0 {
		b.WriteString("\nNot joined; fwcheck run skips the tests from and to these networks:\n")
		for _, l := range s.Left {
			fmt.Fprintf(&b, "  %4d  %s: %s\n", l.VLAN, oneLine(l.Network), l.Why)
		}
	}
	if allAutoScale {
		b.WriteString("\nUniFi may grow these subnets (auto scale, on by default): run fwcheck netns again when one changes.\n")
	}

	fmt.Fprintf(&b, "\nWrote %s. Run as root, it will:\n", ScriptFile)
	fmt.Fprintf(&b, "  1. check it runs here: %s in %s (%s), and arping installed\n", s.Parent, s.Native, s.NativeSubnet)
	fmt.Fprintf(&b, "  2. write %s: one namespace per network as above,\n", NetnsBin)
	b.WriteString("     each address checked for conflicts (arping) before it is used\n")
	fmt.Fprintf(&b, "  3. write %s and reload NetworkManager, if it runs\n", NMConfFile)
	fmt.Fprintf(&b, "  4. write and enable %s: the namespaces now and at every boot\n", UnitFile)
	b.WriteString("  5. check every namespace sees its gateway (arping, so a firewall that blocks ping does not matter)\n")

	fmt.Fprintf(&b, "\nReview it before you run it; it changes the network setup of this machine:\n")
	fmt.Fprintf(&b, "  less %s\n", ScriptFile)
	fmt.Fprintf(&b, "  sudo sh %s            (undo: sudo sh %[1]s remove)\n", ScriptFile)

	b.WriteString("\nThen name the test clients in UniFi once; they send no name of their own:\n")
	for _, n := range s.Namespaces {
		fmt.Fprintf(&b, "  %s  %-15s  fwcheck %s\n", n.MAC, n.Addr.Addr(), oneLine(n.Network))
	}

	if _, err := io.WriteString(w, b.String()); err != nil {
		return fmt.Errorf("write summary: %w", err)
	}
	return nil
}
