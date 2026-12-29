package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// command is a subcommand of fwcheck with its help text.
type command struct {
	name    string
	args    string // shown in the usage, e.g. "[file]"
	maxArgs int
	summary string // one line for the command list
	help    string // what `fwcheck <name> --help` adds to the usage line
	run     func(ctx context.Context, args []string, getenv func(string) string, con console, now func() time.Time) error
}

// commands lists all subcommands in the order of the workflow.
func commands() []command {
	return []command{
		{
			name:    "config",
			args:    "[show | unifi | internet | mqtt | set NAME VALUE | unset NAME]",
			maxArgs: 3,
			summary: "Show or change the configuration file (default /etc/fwcheck/fwcheck.env)",
			help: `Every setting of fwcheck is an FWCHECK_* environment variable. Those not set in the
environment are read from the configuration file FWCHECK_CONFIG (default
/etc/fwcheck/fwcheck.env), one FWCHECK_NAME=value per line. The environment wins.

  show            the settings, marking those the environment overrides; secrets are not shown (default)
  mqtt            asks for the MQTT broker, tests the connection and saves it; the device fwcheck
                  appears in Home Assistant, runs with FWCHECK_MQTT_REPORT=on report to it
  unifi           asks for the console and the API key, checks the certificate and the key and
                  saves them, the fingerprint of a self-signed certificate included
  internet        asks for the host of the tests to the internet (suggests fwcheck.larmic.de),
                  checks that it is reached on tcp/443 and saves it; "off" turns them off
  set NAME VALUE  sets one setting
  unset NAME      removes one setting

Run it with sudo: the file holds secrets. It is readable by root and by the group of whoever
called sudo, so that person can use it without sudo.`,
			run: func(ctx context.Context, args []string, getenv func(string) string, con console, _ func() time.Time) error {
				return runConfigCmd(ctx, args, getenv, con)
			},
		},
		{
			name:    "export",
			summary: "Write the UniFi firewall configuration as a dated JSON snapshot",
			help: `Reads zones, policies, traffic matching lists, networks and connected clients of a UniFi
site through the Network Integration API and writes them to FWCHECK_EXPORT_DIR/<time>/.
Only reads, never changes anything on the console.

Environment:
  FWCHECK_UNIFI_URL               URL of the console, e.g. https://192.168.1.1 (required)
  FWCHECK_UNIFI_API_KEY           API key of a view-only user (required)
  FWCHECK_UNIFI_CERT_FINGERPRINT  SHA-256 fingerprint of a self-signed console certificate
  FWCHECK_UNIFI_SITE              site ID, internal reference or name (default "default")
  FWCHECK_UNIFI_TIMEOUT           timeout per API request (default "30s")
  FWCHECK_EXPORT_DIR              directory for the snapshots (default "export")`,
			run: func(ctx context.Context, _ []string, getenv func(string) string, con console, now func() time.Time) error {
				return runExport(ctx, getenv, con, now)
			},
		},
		{
			name:    "draft",
			summary: "Derive a draft of the desired state (YAML) from the newest snapshot",
			help: `Writes fwcheck.draft.yaml into the newest snapshot directory: networks by zone, devices and
one testable statement per line under expect. Review it and save it as fwcheck.yaml.
Works offline. Running it again replaces the draft of that snapshot.

Environment:
  FWCHECK_EXPORT_DIR  directory with the snapshots (default "export")`,
			run: func(_ context.Context, _ []string, getenv func(string) string, con console, _ func() time.Time) error {
				return runDraft(getenv, con)
			},
		},
		{
			name:    "validate",
			args:    "[file]",
			maxArgs: 1,
			summary: "Check a desired state file (default fwcheck.yaml) and report problems by line",
			help: `Checks the shape of the file, that every name in from and to is a network, device or zone,
that ports, VLANs and addresses are valid and that no two lines contradict each other.
Reports problems as file:line: message. Exit code 0 if the file is valid, 1 otherwise.`,
			run: func(_ context.Context, args []string, _ func(string) string, con console, _ func() time.Time) error {
				return runValidate(args, con)
			},
		},
		{
			name:    "plan",
			args:    "[file]",
			maxArgs: 1,
			summary: "Show the tests a desired state file (default fwcheck.yaml) results in",
			help: `A dry run: lists per network the checker sends from every target, the expected result
(allow or block), the line that decides it and the ports. The most specific line wins: the
target counts first (device, gateway or internet before network before zone), then the source
(network before zone), then ports (with before without).

Also lists lines with a device as source (not testable), network pairs no line applies to and
lines that never decide a test. Equally specific lines that disagree are conflicts and make it
fail (exit code 1).`,
			run: func(_ context.Context, args []string, _ func(string) string, con console, _ func() time.Time) error {
				return runPlan(args, con)
			},
		},
		{
			name:    "netns",
			args:    "[file]",
			maxArgs: 1,
			summary: "Write install-netns.sh: the network namespaces of a desired state file (default fwcheck.yaml) for this checker",
			help: `Runs on the checker. Works out one network namespace per network of the file, the way
fwcheck run needs them: an interface in the VLAN, a fixed address outside DHCP (.5 if it is
free), the gateway as default route and a fixed MAC address. Subnets, gateways, DHCP ranges and
the addresses clients use come from the newest snapshot, the interface with the default route
from this machine; the network it is in arrives untagged. If that is not clear, it asks.

Writes install-netns.sh into the current directory and changes nothing itself. Review the
script, then run it as root: it installs /usr/local/sbin/fwcheck-netns and a systemd unit,
starts the namespaces, checks every address for conflicts and pings every gateway.
"sudo sh install-netns.sh remove" undoes it. Writes no script if the snapshot does not tell
enough about a network.

Environment:
  FWCHECK_EXPORT_DIR    directory with the snapshots (default "export")
  FWCHECK_NETNS_PREFIX  prefix of the namespace per VLAN (default "fwcheck-vlan")`,
			run: func(_ context.Context, args []string, getenv func(string) string, con console, _ func() time.Time) error {
				return runNetns(args, getenv, con)
			},
		},
		{
			name:    "run",
			args:    "[file]",
			maxArgs: 1,
			summary: "Run every test of a desired state file (default fwcheck.yaml) once and report the results",
			help: `Runs on the checker (Linux, root or CAP_SYS_ADMIN and CAP_NET_ADMIN). For every network of the
file it enters the network namespace FWCHECK_NETNS_PREFIX<VLAN>, set up beforehand by the
system, and connects to every target of the plan (see fwcheck plan). Between networks it
opens a short-lived test port itself; devices, the gateway and the internet are contacted
directly. A network without namespace is not joined: its tests are skipped, with the reason;
if no network can be joined, run stops. An allow test that failed runs once more after
FWCHECK_RUN_RETRY_DELAY, in a pass that joins the networks anew, so a short outage of the uplink
does not fail it; a block test that failed is never retried. Results go to the console, progress to stderr (a line
that rewrites itself at a terminal, one start line otherwise); exit code 0 if every test
passed, 1 otherwise.
Run it from a scheduler (systemd timer, cron) to test regularly.

Environment:
  FWCHECK_NETNS_PREFIX   prefix of the namespace per VLAN (default "fwcheck-vlan")
  FWCHECK_INTERNET_HOST  host for tests to the internet; unset or "off" skips them
  FWCHECK_INTERNET_PORTS "web" tests it on tcp/80 and tcp/443 only (default), "all" on every port
  FWCHECK_RUN_TIMEOUT    timeout per connection attempt (default "3s")
  FWCHECK_RUN_PARALLEL   connection attempts at the same time (default 16)
  FWCHECK_RUN_RETRY_DELAY wait before the allow tests that failed run once more, up to 30m;
                         "off" for no retry (default "10m")
  FWCHECK_MQTT_URL       MQTT broker for Home Assistant, see fwcheck config mqtt
  FWCHECK_MQTT_USERNAME  user name at the broker
  FWCHECK_MQTT_PASSWORD  password at the broker
  FWCHECK_MQTT_TOPIC     base topic, also names the device (default "fwcheck")
  FWCHECK_MQTT_REPORT    "on" reports this run to the broker; set by the systemd unit, so a run
                         by hand does not report`,
			run: func(ctx context.Context, args []string, getenv func(string) string, con console, _ func() time.Time) error {
				return runRun(ctx, args, getenv, con)
			},
		},
		{
			name:    "version",
			summary: "Print the version",
			run: func(_ context.Context, _ []string, _ func(string) string, con console, _ func() time.Time) error {
				_, err := fmt.Fprintln(con.Out, version)
				return err
			},
		},
		{
			name:    "help",
			args:    "[command]",
			maxArgs: 1,
			summary: "Show this help, or the help of a command",
		},
	}
}

func findCommand(name string) (command, bool) {
	all := commands()
	i := slices.IndexFunc(all, func(c command) bool { return c.name == name })
	if i < 0 {
		return command{}, false
	}
	return all[i], true
}

func isHelpFlag(arg string) bool {
	return arg == "-h" || arg == "-help" || arg == "--help"
}

// usage is the help of fwcheck itself.
func usage() string {
	var b strings.Builder
	b.WriteString("fwcheck checks a UniFi firewall against a desired state.\n\nUsage:\n  fwcheck <command> [arguments]\n\nCommands:\n")
	for _, c := range commands() {
		fmt.Fprintf(&b, "  %-9s %s\n", c.name, c.summary)
	}
	b.WriteString("\nRun 'fwcheck <command> --help' for details. Configuration is read from environment\nvariables, see README.md.\n")
	return b.String()
}

// help is the help of one command.
func (c command) usage() string {
	s := strings.TrimSpace("Usage: fwcheck "+c.name+" "+c.args) + "\n\n" + c.summary + ".\n"
	if c.help != "" {
		s += "\n" + c.help + "\n"
	}
	return s
}

func printHelp(w io.Writer, text string) error {
	_, err := fmt.Fprint(w, text)
	return err
}
