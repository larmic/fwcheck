package specfile

import (
	"errors"
	"strings"
	"testing"

	"github.com/larmic/fwcheck/internal/spec"
)

func TestScalar(t *testing.T) {
	for in, want := range map[string]string{
		"Home":                  "Home",
		"Smart Home":            "Smart Home",
		"zone:IoT":              "zone:IoT",
		"tcp/445":               "tcp/445",
		"192.0.2.10":            "192.0.2.10",
		"Küche":                 "Küche",
		"Living Room (TV)":      "Living Room (TV)",
		"TODO":                  "TODO",
		"yes":                   `'yes'`,
		"Off":                   `'Off'`,
		"null":                  `'null'`,
		"123":                   `'123'`,
		"1e3":                   `'1e3'`,
		"a: b":                  `'a: b'`,
		"trailing:":             `'trailing:'`,
		"trailing ":             `'trailing '`,
		"#comment":              `'#comment'`,
		"a, b":                  `'a, b'`,
		"[x]":                   `'[x]'`,
		"Home → IoT":            `'Home → IoT'`,
		`policy "a" & <go>`:     `'policy "a" & <go>'`,
		"it's":                  `'it''s'`,
		"line\nbreak":           `"line\nbreak"`,
		"":                      `''`,
		"-dash":                 `'-dash'`,
		"control lights and TV": "control lights and TV",
	} {
		if got := scalar(in); got != want {
			t.Errorf("scalar(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestWriteEmpty(t *testing.T) {
	var b strings.Builder
	if err := Write(&b, &spec.Spec{Ports: spec.DefaultPorts}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"version: 1\n", "networks: {}\n", "devices: {}\n", "expect: []\n"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q in\n%s", want, b.String())
		}
	}
	if strings.Contains(b.String(), "Not tested") || strings.Contains(b.String(), "Notes") {
		t.Errorf("empty sections written:\n%s", b.String())
	}
}

func TestWriteComments(t *testing.T) {
	s := &spec.Spec{
		Ports:    spec.DefaultPorts,
		Networks: []spec.Network{{Name: "Home", VLAN: 10, Zone: "Internal"}},
		Devices:  []spec.Device{{Name: "nas", Addresses: []string{"192.0.2.5"}, Comment: "the NAS"}},
		Expect: []spec.Expectation{
			{From: []string{"zone:Internal"}, To: []string{"nas"}, Allow: true, Why: "backups", Comment: "short"},
			{From: []string{"zone:Internal"}, To: []string{"internet"}, Allow: true, Comment: strings.Repeat("long ", 30)},
		},
		NotTested: []string{"a\nb"},
	}
	var b strings.Builder
	if err := Write(&b, s); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{
		"  nas: 192.0.2.5  # the NAS\n",
		"allow: true,\n      why: backups }\n",
		"  # short\n  - { from: zone:Internal, to: nas,",
		"  # long long", // too long to trail: on its own line
		"#   a b\n",     // comments stay on one line
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "  # from zone") {
		t.Errorf("group heading written for expectations without group:\n%s", out)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestWriteError(t *testing.T) {
	s := &spec.Spec{Ports: spec.DefaultPorts, Header: []string{strings.Repeat("x", 5000)}}
	if err := Write(failingWriter{}, s); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("err = %v", err)
	}
	if err := Write(failingWriter{}, &spec.Spec{}); err == nil {
		t.Fatal("want error on flush")
	}
}
