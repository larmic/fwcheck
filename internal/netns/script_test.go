package netns

import (
	"bytes"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/larmic/fwcheck/internal/spec"
)

var source = Source{Version: "v1.2.3", Snapshot: "export/2026-12-20T140405Z", Spec: "fwcheck.yaml"}

func script(t *testing.T, change func(*Input)) string {
	t.Helper()
	s, problems := Build(input(change))
	if problems != nil {
		t.Fatalf("problems: %v", problems)
	}
	var b bytes.Buffer
	if err := WriteScript(&b, s, source); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// heredoc returns the body of the quoted here-document that starts with <<'name'.
func heredoc(t *testing.T, text, name string) string {
	t.Helper()
	_, rest, ok := strings.Cut(text, "<<'"+name+"'\n")
	if !ok {
		t.Fatalf("no here-document %s", name)
	}
	body, _, ok := strings.Cut(rest, "\n"+name+"\n")
	if !ok {
		t.Fatalf("here-document %s does not end", name)
	}
	return body
}

// shellCheck parses a script with sh -n, without running it.
func shellCheck(t *testing.T, text string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "sh", "-n")
	cmd.Stdin = strings.NewReader(text)
	out, err := cmd.CombinedOutput()
	if errors.Is(err, exec.ErrNotFound) {
		t.Skip("no sh to parse the script with")
	}
	if err != nil {
		t.Fatalf("sh -n: %v\n%s", err, out)
	}
}

func TestWriteScript(t *testing.T) {
	text := script(t, func(in *Input) {
		for i := range in.Networks {
			in.Networks[i].IPv6 = in.Networks[i].Name == "Home"
		}
	})

	shellCheck(t, text)
	inner := heredoc(t, text, "FWCHECK_NETNS")
	shellCheck(t, inner)

	data := "1    native 10.0.1.5/24        10.0.1.1        02:12:34:56:00:01 ipv4 Management\n" +
		"10   tagged 10.0.10.5/24       10.0.10.1       02:12:34:56:00:0a ipv6 Home\n" +
		"30   tagged 10.0.30.5/24       10.0.30.1       02:12:34:56:00:1e ipv4 Smart Home"
	if got := heredoc(t, inner, "NETWORKS"); got != data {
		t.Errorf("fwcheck-netns networks:\n%s\nwant:\n%s", got, data)
	}
	if got := heredoc(t, strings.Replace(text, inner, "", 1), "NETWORKS"); got != data {
		t.Errorf("networks the install script checks:\n%s\nwant:\n%s", got, data)
	}
	for _, want := range []string{
		"# Written by fwcheck netns v1.2.3 from export/2026-12-20T140405Z and fwcheck.yaml.",
		"PARENT=eth0\nPREFIX=fwcheck-vlan\n# Management (VLAN 1): the network eth0 is in, untagged\nNATIVE_SUBNET=10.0.1.0/24\nNATIVE_GATEWAY=10.0.1.1",
		"#   1     Management *      10.0.1.5/24         10.0.1.1         02:12:34:56:00:01  -",
		"#   10    Home              10.0.10.5/24        10.0.10.1        02:12:34:56:00:0a  SLAAC",
		`if [ "$family" = ipv6 ]; then`,
		`"net.ipv6.conf.$dev.use_tempaddr=0"`,
		`echo "  ok    VLAN $vlan $name: IPv6 $addr6"`,
		"#   * untagged on eth0 (the network it is in): a macvlan",
		`*" via "* | "") die "$PARENT is not in $NATIVE_SUBNET: was this script made on another machine?"`,
		"cat >/usr/local/sbin/fwcheck-netns.tmp <<'FWCHECK_NETNS'",
		"ExecStart=/usr/local/sbin/fwcheck-netns up",
		"unmanaged-devices=interface-name:fwc*",
		`arping -q -c 2 -w 3 -I "fwc$vlan" "$gw"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("script lacks %q", want)
		}
	}
	for _, want := range []string{
		"# Written by install-netns.sh (fwcheck netns v1.2.3)",
		"PARENT=eth0\nPREFIX=fwcheck-vlan\n",
		`arping -q -D -c 2 -w 3 -I "$dev"`,
		`type vlan id "$vlan"`,
		"type macvlan mode bridge",
	} {
		if !strings.Contains(inner, want) {
			t.Errorf("fwcheck-netns lacks %q", want)
		}
	}
	if left := regexp.MustCompile(`@[A-Z_]+@`).FindAllString(text, -1); left != nil {
		t.Errorf("placeholders left in the script: %v", left)
	}
}

// TestWriteScriptNamesAreInert: a network is named in UniFi by whoever runs it. Its name must
// only ever end up in comments and quoted here-documents, never where the shell expands or runs it.
func TestWriteScriptNamesAreInert(t *testing.T) {
	const evil = "Lab $(touch pwned) `id` \"x' ; rm -rf /\nnext line"
	text := script(t, func(in *Input) {
		in.Networks = []spec.Network{{Name: evil, VLAN: 10}, {Name: evil + " native", VLAN: 1}}
		in.Snapshot.Networks[0].Name = evil + " native"
		in.Native = evil + " native"
	})
	shellCheck(t, text)
	shellCheck(t, heredoc(t, text, "FWCHECK_NETNS"))
	if strings.Contains(text, "\nnext line") {
		t.Fatal("a line break in a name must not start a new line in the script")
	}

	inQuoted := "" // the delimiter of the quoted here-document we are in
	for i, line := range strings.Split(text, "\n") {
		if inQuoted != "" {
			if line == inQuoted {
				inQuoted = ""
			}
			continue
		}
		if _, d, ok := strings.Cut(line, "<<'"); ok {
			inQuoted = strings.TrimSuffix(d, "'")
		}
		if strings.Contains(line, "touch pwned") && !strings.HasPrefix(strings.TrimSpace(line), "#") {
			t.Errorf("line %d has the name outside a comment or quoted here-document: %s", i+1, line)
		}
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestWriteScriptError(t *testing.T) {
	s, _ := Build(input(nil))
	if err := WriteScript(failingWriter{}, s, source); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Errorf("err = %v", err)
	}
	if err := WriteSummary(failingWriter{}, s, source, "eth0 has 10.0.1.100/24 in it"); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Errorf("err = %v", err)
	}
}
