//go:build linux

package netns

import (
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/larmic/fwcheck/internal/snapshot"
	"github.com/larmic/fwcheck/internal/spec"
)

// Where TestInstallScript writes the scripts it runs, inside the container of make integration.
const (
	installPath = "/var/lib/fwcheck-test/install-netns.sh"
	otherPath   = "/var/lib/fwcheck-test/other-install-netns.sh"
)

// TestInstallScript runs a generated install-netns.sh for real: against a trunk port whose other
// end plays switch and gateway (testdata/trunk-setup.sh), with systemctl standing in for systemd
// (testdata/systemctl). It needs root, so it only runs with FWCHECK_NETNS_TEST=1, see
// `make integration`.
func TestInstallScript(t *testing.T) {
	if os.Getenv("FWCHECK_NETNS_TEST") != "1" {
		t.Skip("set FWCHECK_NETNS_TEST=1 and run as root to run install-netns.sh for real (make integration)")
	}
	output(t, exec.CommandContext(t.Context(), "sh", "testdata/trunk-setup.sh", "up"))
	t.Cleanup(func() {
		// t.Context is done by now
		_ = exec.CommandContext(context.Background(), "sh", installPath, "remove").Run()
		_ = exec.CommandContext(context.Background(), "sh", "testdata/trunk-setup.sh", "down").Run()
	})
	stand, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", stand+":"+os.Getenv("PATH")) // the systemctl stand-in

	iface, err := net.InterfaceByName("trunk0")
	if err != nil {
		t.Fatal(err)
	}
	addrs, err := iface.Addrs()
	if err != nil {
		t.Fatal(err)
	}
	host := hostOf("trunk0", iface.HardwareAddr, addrs)
	snap := &snapshot.Snapshot{Networks: []snapshot.Network{network("Management", 1), network("Home", 10), network("IoT", 30)}}
	if c := NativeCandidates(snap, host); len(c) != 1 || c[0].Name != "Management" {
		t.Fatalf("native candidates = %+v, want Management", c)
	}
	s, problems := Build(Input{
		Networks: []spec.Network{{Name: "Management", VLAN: 1}, {Name: "Home", VLAN: 10}, {Name: "IoT", VLAN: 30}},
		Snapshot: snap, Host: host, Native: "Management", Prefix: "fwtest-ns",
	})
	if problems != nil {
		t.Fatal(problems)
	}
	var b bytes.Buffer
	if err := WriteScript(&b, s, source); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(installPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(installPath, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("an address another device uses is left out", func(t *testing.T) {
		output(t, exec.CommandContext(t.Context(), "sh", "testdata/trunk-setup.sh", "conflict-on"))
		defer output(t, exec.CommandContext(context.Background(), "sh", "testdata/trunk-setup.sh", "conflict-off"))

		out, err := exec.CommandContext(t.Context(), "sh", installPath).CombinedOutput()
		if err == nil {
			t.Fatalf("install must fail with a conflict:\n%s", out)
		}
		for _, want := range []string{
			"10.0.30.5 in VLAN 30 (IoT) is used by another device; fwtest-ns30 left out",
			"ok    VLAN 1 Management: 10.0.1.5/24 reaches 10.0.1.1",
			"ok    VLAN 10 Home: 10.0.10.5/24 reaches 10.0.10.1",
			"FAIL  VLAN 30 IoT: 10.0.30.5/24 does not reach 10.0.30.1",
			"not every namespace works yet",
		} {
			if !strings.Contains(string(out), want) {
				t.Errorf("output lacks %q:\n%s", want, out)
			}
		}
	})

	t.Run("install", func(t *testing.T) {
		out, err := exec.CommandContext(t.Context(), "sh", installPath).CombinedOutput()
		if err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
		if !strings.Contains(string(out), "ok    VLAN 30 IoT: 10.0.30.5/24 reaches 10.0.30.1") {
			t.Errorf("output:\n%s", out)
		}
		shown := output(t, exec.CommandContext(t.Context(), "sh", "testdata/trunk-setup.sh", "show"))
		for _, n := range s.Namespaces {
			_, block, ok := strings.Cut(shown, "namespace "+n.Name+"\n")
			if !ok {
				t.Errorf("no namespace %s:\n%s", n.Name, shown)
				continue
			}
			block, _, _ = strings.Cut(block, "namespace ")
			if !strings.Contains(block, n.Dev) || !strings.Contains(block, n.MAC.String()) || !strings.Contains(block, n.Addr.String()) {
				t.Errorf("%s: want %s with MAC %s and %s:\n%s", n.Name, n.Dev, n.MAC, n.Addr, block)
			}
			if strings.Contains(block, "ipv6 ") {
				t.Errorf("%s has IPv6 addresses:\n%s", n.Name, block)
			}
		}
		// the gateway sees every test interface with its own MAC address: one client per network
		for _, want := range []string{"10.0.10.5 dev sw0.10 lladdr 02:", "10.0.30.5 dev sw0.30 lladdr 02:"} {
			if !strings.Contains(shown, want) {
				t.Errorf("the gateway does not see %q:\n%s", want, shown)
			}
		}
	})

	t.Run("a script made on another machine stops before it changes anything", func(t *testing.T) {
		other := strings.Replace(b.String(), "NATIVE_GATEWAY=10.0.1.1", "NATIVE_GATEWAY=192.0.2.1", 1)
		if err := os.WriteFile(otherPath, []byte(other), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.CommandContext(t.Context(), "sh", otherPath).CombinedOutput()
		if err == nil || !strings.Contains(string(out), "was this script made on another machine?") {
			t.Errorf("err = %v, output:\n%s", err, out)
		}
	})

	t.Run("remove", func(t *testing.T) {
		out, err := exec.CommandContext(t.Context(), "sh", installPath, "remove").CombinedOutput()
		if err != nil {
			t.Fatalf("remove: %v\n%s", err, out)
		}
		if shown := output(t, exec.CommandContext(t.Context(), "sh", "testdata/trunk-setup.sh", "show")); strings.Contains(shown, "namespace ") {
			t.Errorf("namespaces left after remove:\n%s", shown)
		}
		for _, f := range []string{NetnsBin, UnitFile} {
			if _, err := os.Stat(f); err == nil {
				t.Errorf("%s left after remove", f)
			}
		}
	})
}

// output runs cmd and returns what it printed; it fails the test if cmd fails.
func output(t *testing.T, cmd *exec.Cmd) string {
	t.Helper()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", strings.Join(cmd.Args, " "), err, out)
	}
	return string(out)
}
