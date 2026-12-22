package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/larmic/fwcheck/internal/netns"
	"github.com/larmic/fwcheck/internal/snapshot"
)

// readHost finds the checker's interface on the trunk port; tests replace it.
var readHost = netns.ReadHost

// runNetns writes install-netns.sh into the current directory: the network namespaces of the
// desired state for this checker, worked out from the newest snapshot. It changes nothing on the
// system; the person reviews the script and runs it.
func runNetns(args []string, getenv func(string) string, con console) (err error) {
	cfg := loadNetnsConfig(getenv)
	file, s, err := loadSpec("netns", args, con)
	if err != nil {
		return err
	}
	dir, err := snapshot.Latest(cfg.ExportDir)
	if err != nil {
		return fmt.Errorf("netns: %w", err)
	}
	snap, err := snapshot.Read(dir)
	if err != nil {
		return fmt.Errorf("netns: %w", err)
	}
	host, err := readHost()
	if err != nil {
		return fmt.Errorf("netns: %w", err)
	}
	native, how, err := nativeNetwork(snap, host, con)
	if err != nil {
		return fmt.Errorf("netns: %w", err)
	}

	setup, problems := netns.Build(netns.Input{
		Networks: s.Networks, Snapshot: snap, Host: host, Native: native, Prefix: cfg.NetnsPrefix,
	})
	if len(problems) > 0 {
		msg := "cannot set up the namespaces, so no script was written:\n  " + strings.Join(problems, "\n  ")
		return fmt.Errorf("netns: %s", msg)
	}

	src := netns.Source{Version: version, Snapshot: dir, Spec: file}
	if err := writeScript(setup, src); err != nil {
		return fmt.Errorf("netns: %w", err)
	}
	if err := netns.WriteSummary(con.Err, setup, src, how); err != nil {
		return fmt.Errorf("netns: %w", err)
	}
	_, err = fmt.Fprintln(con.Out, netns.ScriptFile)
	return err
}

// writeScript writes install-netns.sh through a temporary file, so an interrupted run never
// leaves half a script behind that someone could run.
func writeScript(setup *netns.Setup, src netns.Source) (err error) {
	f, err := os.CreateTemp(".", ".tmp-"+netns.ScriptFile+"-")
	if err != nil {
		return fmt.Errorf("create %s: %w", netns.ScriptFile, err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(f.Name()))
		}
	}()
	if err := netns.WriteScript(f, setup, src); err != nil {
		return errors.Join(err, f.Close())
	}
	if err := f.Chmod(0o644); err != nil {
		return errors.Join(fmt.Errorf("write %s: %w", netns.ScriptFile, err), f.Close())
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("write %s: %w", netns.ScriptFile, err)
	}
	if err := os.Rename(f.Name(), netns.ScriptFile); err != nil {
		return fmt.Errorf("write %s: %w", netns.ScriptFile, err)
	}
	return nil
}

// nativeNetwork finds the network the checker's interface is in untagged: the one whose subnet
// holds its address. When that is not clear, a person chooses in a terminal; without one it fails.
// how says how it was found, for the summary.
func nativeNetwork(snap *snapshot.Snapshot, host netns.Host, con console) (name, how string, err error) {
	addrs := make([]string, len(host.Addrs))
	for i, a := range host.Addrs {
		addrs[i] = a.String()
	}
	have := strings.Join(addrs, ", ")
	if have == "" {
		have = "no IPv4 address"
	}

	candidates := netns.NativeCandidates(snap, host)
	if len(candidates) == 1 {
		return candidates[0].Name, fmt.Sprintf("%s has %s in it", host.Parent, have), nil
	}
	why := fmt.Sprintf("%s has %s, which is in no network of the snapshot", host.Parent, have)
	if len(candidates) > 1 {
		names := make([]string, len(candidates))
		for i, c := range candidates {
			names[i] = c.Name
		}
		why = fmt.Sprintf("%s has addresses in %s", host.Parent, strings.Join(names, " and "))
	}
	if !con.Interactive {
		return "", "", fmt.Errorf("cannot tell which network %s gets untagged: %s. Run fwcheck netns on the checker in a terminal to choose it", host.Parent, why)
	}
	return chooseNative(snap, host.Parent, why, con)
}

// chooseNative asks which network arrives untagged on the parent interface.
func chooseNative(snap *snapshot.Snapshot, parent, why string, con console) (name, how string, err error) {
	type choice struct {
		net    snapshot.Network
		subnet netip.Prefix
	}
	var choices []choice
	for _, n := range snap.Networks {
		if subnet, ok := netns.Subnet(n); ok {
			choices = append(choices, choice{n, subnet})
		}
	}
	if len(choices) == 0 {
		return "", "", errors.New("the snapshot has no network with a subnet: export again with this fwcheck")
	}
	slices.SortFunc(choices, func(a, b choice) int { return a.net.VLANID - b.net.VLANID })

	var b strings.Builder
	fmt.Fprintf(&b, "Which network does %s get untagged (the native network of its switch port)?\n%s.\n\n", parent, why)
	for i, c := range choices {
		fmt.Fprintf(&b, "  %2d  %s (VLAN %d, %s)\n", i+1, c.net.Name, c.net.VLANID, c.subnet)
	}
	fmt.Fprintf(&b, "\nNumber [1-%d]: ", len(choices))
	if _, err := io.WriteString(con.Err, b.String()); err != nil {
		return "", "", fmt.Errorf("print question: %w", err)
	}
	answer, err := bufio.NewReader(con.In).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", "", fmt.Errorf("read answer: %w", err)
	}
	i, err := strconv.Atoi(strings.TrimSpace(answer))
	if err != nil || i < 1 || i > len(choices) {
		return "", "", fmt.Errorf("no network chosen (%q), nothing was written", strings.TrimSpace(answer))
	}
	c := choices[i-1].net
	return c.Name, "chosen by you", nil
}
