package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/larmic/fwcheck/internal/netns"
	"github.com/larmic/fwcheck/internal/plan"
	testrun "github.com/larmic/fwcheck/internal/run"
)

// The guide at site/ shows a made-up example network. Its snapshot (site/src/example/snapshot) is
// hand-made data in the format of fwcheck export; everything after it is written by fwcheck here:
// the draft by fwcheck draft, the reviewed fwcheck.yaml as the draft plus one why, and the outputs
// of validate, plan and run as golden files next to them. Change the snapshot or the review, then
// regenerate them with
//
//	go test -run TestSiteExample -update-site-example
//
// and review the diff; the guide renders whatever these files say.
var updateSiteExample = flag.Bool("update-site-example", false, "rewrite the outputs of the guide's example in site/src/example")

const siteExampleDir = "site/src/example"

// siteExampleRandomPort is the port the example run uses for tcp/random, fixed so the output is stable.
const siteExampleRandomPort = 41237

// siteExampleSnapshot is the made-up snapshot the draft of the guide is derived from.
const siteExampleSnapshot = "snapshot/2026-12-20T140405Z"

// siteExampleReview is the one change the owner makes in the review: the exception gets its why.
var siteExampleReview = struct{ policy, why string }{`# policy "TV to NAS"`, "TV streams from the NAS"}

// siteExampleDrift is the one rule of the example network that differs from the desired state:
// UniFi lets Smart Home open HTTPS connections to Home although fwcheck.yaml blocks them.
var siteExampleDrift = struct{ from, to, port string }{"Smart Home", "Home", "tcp/443"}

func TestSiteExample(t *testing.T) {
	dir, err := filepath.Abs(siteExampleDir)
	if err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		t.Helper()
		data, err := fs.ReadFile(os.DirFS(dir), name)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	t.Run("draft", func(t *testing.T) {
		siteExampleGolden(t, dir, "fwcheck.draft.yaml", siteExampleDraft(t, dir))
	})
	t.Run("draft is valid", func(t *testing.T) {
		out, err := siteExampleCommand(t, dir, "validate", "fwcheck.draft.yaml")
		if err != nil {
			t.Fatalf("the example draft must be valid: %v\n%s", err, out)
		}
	})
	t.Run("review", func(t *testing.T) {
		siteExampleGolden(t, dir, "fwcheck.yaml", siteExampleReviewed(t, read("fwcheck.draft.yaml")))
	})
	t.Run("validate", func(t *testing.T) {
		out, err := siteExampleCommand(t, dir, "validate", "fwcheck.yaml")
		if err != nil {
			t.Fatalf("the example must be valid: %v\n%s", err, out)
		}
		siteExampleGolden(t, dir, "validate.txt", out)
	})
	t.Run("validate finds a typo", func(t *testing.T) {
		final := read("fwcheck.yaml")
		broken := strings.Replace(final, "to: nas,", "to: NAS,", 1)
		if broken == final {
			t.Fatal(`fwcheck.yaml has no "to: nas," to break`)
		}
		tmp := t.TempDir()
		if err := os.WriteFile(filepath.Join(tmp, "fwcheck.yaml"), []byte(broken), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := siteExampleCommand(t, tmp, "validate", "fwcheck.yaml")
		if err == nil {
			t.Fatal("a typo must make validate fail")
		}
		siteExampleGolden(t, dir, "validate-error.txt", out+"fwcheck: "+err.Error()+"\n")
	})
	t.Run("plan", func(t *testing.T) {
		out, err := siteExampleCommand(t, dir, "plan", "fwcheck.yaml")
		if err != nil {
			t.Fatalf("the example must plan without conflicts: %v\n%s", err, out)
		}
		siteExampleGolden(t, dir, "plan.txt", out)
	})
	t.Run("netns", func(t *testing.T) {
		out, script := siteExampleNetns(t, dir)
		siteExampleGolden(t, dir, "netns.txt", out)
		siteExampleGolden(t, dir, "install-netns.sh", script)
	})
	t.Run("run", func(t *testing.T) {
		siteExampleGolden(t, dir, "run.txt", siteExampleRun(t, dir))
	})
}

// siteExampleChecker is the checker of the example network: eth0 on the trunk port, in
// Management untagged with an address from DHCP.
var siteExampleChecker = netns.Host{
	Parent: "eth0",
	MAC:    net.HardwareAddr{0xb8, 0x27, 0xeb, 0x12, 0x34, 0x56},
	Addrs:  []netip.Prefix{netip.MustParsePrefix("10.0.1.100/24")},
}

// siteExampleNetns runs fwcheck netns on the checker of the example, with the reviewed
// fwcheck.yaml and the example snapshot under export/, and returns what it printed and the
// install-netns.sh it wrote.
func siteExampleNetns(t *testing.T, dir string) (string, string) {
	t.Helper()
	work := t.TempDir()
	if err := os.CopyFS(filepath.Join(work, "export", filepath.Base(siteExampleSnapshot)), os.DirFS(filepath.Join(dir, siteExampleSnapshot))); err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(os.DirFS(dir), "fwcheck.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "fwcheck.yaml"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	original := readHost
	t.Cleanup(func() { readHost = original })
	readHost = func() (netns.Host, error) { return siteExampleChecker, nil }

	out, err := siteExampleCommand(t, work, "netns")
	if err != nil {
		t.Fatalf("netns of the example: %v\n%s", err, out)
	}
	script, err := fs.ReadFile(os.DirFS(work), "install-netns.sh")
	if err != nil {
		t.Fatal(err)
	}
	return out, string(script)
}

// siteExampleDraft runs fwcheck draft with its default configuration on a copy of the example
// snapshot under export/ and returns the draft it wrote.
func siteExampleDraft(t *testing.T, dir string) string {
	t.Helper()
	work := t.TempDir()
	snap := filepath.Join(work, "export", filepath.Base(siteExampleSnapshot))
	if err := os.CopyFS(snap, os.DirFS(filepath.Join(dir, siteExampleSnapshot))); err != nil {
		t.Fatal(err)
	}
	out, err := siteExampleCommand(t, work, "draft")
	if err != nil {
		t.Fatalf("draft of the example snapshot: %v\n%s", err, out)
	}
	data, err := fs.ReadFile(os.DirFS(snap), "fwcheck.draft.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// siteExampleReviewed is the draft after the review: the line of the exception gets its why,
// written the way a person would add it, nothing else changes.
func siteExampleReviewed(t *testing.T, draft string) string {
	t.Helper()
	lines := strings.SplitAfter(draft, "\n")
	found := 0
	for i, l := range lines {
		head, _, ok := strings.Cut(l, " }")
		if !ok || !strings.HasSuffix(strings.TrimSpace(l), siteExampleReview.policy) {
			continue
		}
		found++
		lines[i] = head + ",  " + siteExampleReview.policy + "\n      why: " + siteExampleReview.why + " }\n"
	}
	if found != 1 {
		t.Fatalf("the draft should have exactly one line with %s, got %d", siteExampleReview.policy, found)
	}
	return strings.Join(lines, "")
}

// siteExampleCommand runs a fwcheck command in dir and returns what it printed (stdout, then stderr).
func siteExampleCommand(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	t.Chdir(dir)
	var stdout, stderr bytes.Buffer
	err := run(context.Background(), args, env(nil), console{In: strings.NewReader(""), Out: &stdout, Err: &stderr}, time.Now)
	return stdout.String() + stderr.String(), err
}

// siteExampleRun runs the plan of the example against a simulated network that behaves as the
// desired state says, except for siteExampleDrift. FWCHECK_INTERNET_HOST is not set, so the
// tests to the internet are skipped.
func siteExampleRun(t *testing.T, dir string) string {
	t.Helper()
	t.Chdir(dir)
	var stderr bytes.Buffer
	file, s, err := loadSpec("run", []string{"fwcheck.yaml"}, console{Err: &stderr})
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
	p := plan.Build(s)
	results, err := testrun.Run(context.Background(), siteExampleNetwork{plan: p}, s, p, testrun.Options{
		RandomPort: siteExampleRandomPort,
		Parallel:   4,
		Timeout:    time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	out.WriteString(file + ": ")
	if err := testrun.Write(&out, p, results); err != nil {
		t.Fatal(err)
	}
	if _, failed, _ := testrun.Counts(results); failed != 1 {
		t.Errorf("the example run should have exactly one failed test, got %d", failed)
	}
	return out.String()
}

// siteExampleNetwork simulates the example network: the checker has 10.0.<vlan>.5 in every
// VLAN, the gateway is 10.0.<vlan>.1 and nas is 10.0.10.20. A probe connects when the plan
// expects allow, and times out when it expects block.
type siteExampleNetwork struct{ plan *plan.Plan }

func (siteExampleNetwork) Network(name string, vlan int) (testrun.Network, error) {
	return testrun.Network{
		Name: name, VLAN: vlan,
		Addr:    netip.MustParseAddr(fmt.Sprintf("10.0.%d.5", vlan)),
		Gateway: netip.MustParseAddr(fmt.Sprintf("10.0.%d.1", vlan)),
	}, nil
}

func (siteExampleNetwork) Listen(testrun.Network, testrun.Port, int, func(netip.Addr) bool) (func() error, error) {
	return func() error { return nil }, nil
}

func (n siteExampleNetwork) Probe(_ context.Context, from testrun.Network, p testrun.Port, addr netip.Addr) testrun.Outcome {
	to := n.name(from, addr)
	if from.Name == siteExampleDrift.from && to == siteExampleDrift.to && p.String() == siteExampleDrift.port {
		return testrun.Connected
	}
	port := p.String()
	if p.Num == siteExampleRandomPort {
		port = p.Proto + "/random"
	}
	for _, t := range n.plan.Tests {
		if t.From == from.Name && t.To == to && t.Port == port && t.Allow {
			return testrun.Connected
		}
	}
	return testrun.TimedOut
}

// name is the name of the target an address belongs to, seen from a source network.
func (n siteExampleNetwork) name(from testrun.Network, addr netip.Addr) string {
	if addr == from.Gateway {
		return "gateway"
	}
	if addr == netip.MustParseAddr("10.0.10.20") {
		return "nas"
	}
	for name, ip := range map[string]string{"switch-office": "10.0.1.2", "ap-living-room": "10.0.1.3"} {
		if addr == netip.MustParseAddr(ip) {
			return name
		}
	}
	for _, src := range n.plan.Sources {
		if addr == netip.MustParseAddr(fmt.Sprintf("10.0.%d.5", src.VLAN)) {
			return src.Name
		}
	}
	return ""
}

func (siteExampleNetwork) Present(context.Context, testrun.Network, netip.Addr) (bool, error) {
	return true, nil
}

func (siteExampleNetwork) Resolve(context.Context, string, int) (netip.Addr, error) {
	return netip.Addr{}, fmt.Errorf("not used: FWCHECK_INTERNET_HOST is not set in the example")
}

// siteExampleGolden compares got with the golden file, or rewrites it with -update-site-example.
func siteExampleGolden(t *testing.T, dir, name, got string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if *updateSiteExample {
		if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := fs.ReadFile(os.DirFS(dir), name)
	if err != nil {
		t.Fatalf("%v (create it with go test -run TestSiteExample -update-site-example)", err)
	}
	if got != string(want) {
		t.Errorf("%s is out of date; regenerate it with go test -run TestSiteExample -update-site-example and review the diff\ngot:\n%s\nwant:\n%s", path, got, want)
	}
}
