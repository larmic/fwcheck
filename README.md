# fwcheck

[![License](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](https://opensource.org/licenses/Apache-2.0)
[![CI](https://github.com/larmic/fwcheck/actions/workflows/ci.yml/badge.svg)](https://github.com/larmic/fwcheck/actions/workflows/ci.yml)

A firewall checker for a UniFi home network. The goal: a dedicated Raspberry Pi, connected to every VLAN through a
trunk port, tests real reachability against a desired state kept in a YAML file and reports the results to
Home Assistant via MQTT. Exporting the UniFi firewall configuration regularly shows unintended rule changes.

fwcheck is a single Go binary. Its only dependency is [go.yaml.in/yaml/v3](https://github.com/yaml/go-yaml) to read
the desired state.

**Setup guide: [fwcheck.larmic.de](https://fwcheck.larmic.de)**, from UniFi and the checker to the first test run, along a
made-up example network. Its source is in [site/](site/), see [The guide](#the-guide).

## Status

| Command            | Status          | Purpose                                                                   |
|--------------------|-----------------|---------------------------------------------------------------------------|
| `fwcheck export`   | **implemented** | UniFi Network API → dated JSON snapshot                                   |
| `fwcheck draft`    | **implemented** | JSON snapshot → YAML draft of the desired state, names instead of IDs     |
| `fwcheck validate` | **implemented** | Does the YAML match its schema? Can every name be resolved?               |
| `fwcheck plan`     | **implemented** | Dry run: which tests result from the YAML?                                |
| `fwcheck drift`    | planned         | New export against the YAML: have rules changed? Static, no root needed   |
| `fwcheck netns`    | **implemented** | Write `install-netns.sh`: the network namespaces of the YAML for this checker, to review and run |
| `fwcheck run`      | **implemented** | Run every test once from one network namespace per VLAN; console output, and a report to Home Assistant over MQTT |
| `fwcheck config`   | **implemented** | Show or change the configuration file; asks for UniFi and MQTT, tests and saves them |

`fwcheck version` prints the version. `fwcheck help` (or `-h`, `--help`) lists the commands;
`fwcheck <command> --help` or `fwcheck help <command>` shows what a command does and which
environment variables it reads.

## Configuration

Every setting is an `FWCHECK_*` variable. Those not set in the environment are read from the
configuration file, `/etc/fwcheck/fwcheck.env` (or `FWCHECK_CONFIG`): one `FWCHECK_NAME=value` per
line, `#` starts a comment, a value may be quoted. The environment wins, so a `.env` in a checkout or a
variable in your shell still works.

`fwcheck config` writes the file, so you do not have to:

```sh
sudo fwcheck config unifi        # console URL and API key: checks the certificate and the key, then saves them
sudo fwcheck config internet     # host for tests to the internet (suggests fwcheck.larmic.de), or off
sudo fwcheck config mqtt         # MQTT broker for Home Assistant: tests the connection, then saves it
sudo fwcheck config set FWCHECK_RUN_PARALLEL 8
sudo fwcheck config unset FWCHECK_RUN_PARALLEL
fwcheck config                   # every setting, marking those the environment overrides; secrets are not shown
```

The file holds the API key and the MQTT password. `fwcheck config` writes it readable by root and by
the group of whoever called `sudo` (mode `0640`), so that person can run `export` and `draft`
without `sudo`, and nobody else can read it. A password is typed without echo. Nothing is saved if
the test of the connection fails. A file fwcheck cannot read is reported once; then only the
environment counts.

## `fwcheck export`

Reads the firewall configuration of a UniFi site through the official
[UniFi Network Integration API](https://developer.ui.com/) and writes it as a dated snapshot. The export only reads,
it never changes anything on the console.

### What you need

1. **A UniFi console with the Network application and its Integration API** (`/proxy/network/integration/v1`).
   The firewall endpoints (zones, policies, traffic matching lists) are part of the zone-based firewall.
2. **A dedicated user with the role *View Only*** for the Network application
   (UniFi OS → Admins & Users). An API key inherits the permissions of the user who created it, so a key of a
   view-only user can neither change the firewall nor anything else.
3. **An API key of that user.** Log in as that user and create it in the Network application under
   Settings → Control Plane → Integrations (location as of Network 9/10; it may move between versions).
   The key is shown only once.
4. **HTTPS access from the machine running fwcheck to the console** (usually port 443 of the gateway, for example
   `https://192.168.1.1`). For the console's factory certificate, the first run tells you the line
   to add, see [TLS](#tls).

### Configuration

`sudo fwcheck config unifi` saves these, see [Configuration](#configuration); or set them yourself:

| Variable                | Default   | Description                                                                 |
|-------------------------|-----------|-----------------------------------------------------------------------------|
| `FWCHECK_UNIFI_URL`     | –         | **Required.** URL of the console, e.g. `https://192.168.1.1`. Only `https`. A path prefix is kept, the API path is appended. |
| `FWCHECK_UNIFI_API_KEY` | –         | **Required.** API key from step 3, sent as `X-API-KEY` header               |
| `FWCHECK_UNIFI_CERT_FINGERPRINT` | – | SHA-256 fingerprint of the console certificate to trust, see [TLS](#tls). Needed for the factory certificate |
| `FWCHECK_UNIFI_SITE`    | `default` | Site ID, internal reference (the short name in UI URLs) or site name        |
| `FWCHECK_UNIFI_TIMEOUT` | `30s`     | Timeout per API request (Go duration)                                       |
| `FWCHECK_EXPORT_DIR`    | `export`  | Directory the snapshots are written to; created if missing                  |

Keep the API key out of your shell history, for example in a `.env` file only you can read. `.env` is
git-ignored; [.env.example](.env.example) lists all variables:

```sh
cp .env.example .env && chmod 600 .env   # then fill in FWCHECK_UNIFI_API_KEY

make export                              # loads .env, then runs fwcheck export
# or, with an installed binary:
set -a; . ./.env; set +a
fwcheck export
```

Values in `.env` take precedence over variables of the same name in your shell.

### Output

Every run creates a new directory named after the export time in UTC and prints its path. Existing snapshots are
never overwritten, and the directory only appears once every file has been written.

```
export/2026-12-20T140405Z/
├── snapshot.json                # export time, console, Network version, site, fwcheck version, item counts
├── zones.json                   # firewall zones
├── policies.json                # firewall policies
├── traffic-matching-lists.json  # port and IP lists referenced by policies
├── networks.json                # networks / VLANs, with subnet, gateway and DHCP range
├── clients.json                 # clients, used later to resolve names to IP addresses
└── devices.json                 # UniFi devices (gateway, switches, access points) with address and state
```

Each file contains the items exactly as the API returns them (all pages), as an indented JSON array. For networks
`export` also reads the details of every network (one more request each) and stores those instead of the list
items: only the details carry the IPv4 configuration (subnet, gateway, DHCP range) that `fwcheck netns` needs.
A UniFi Network without the details endpoint keeps the list items; `netns` then says what is missing.

The snapshot contains IP and MAC addresses and device names of your network. Files are created with mode `0600`.
`/export/` is git-ignored; do not push snapshots to a public repository.

Exit codes: `0` success, `1` error (configuration, API, file system), `2` wrong command line.

### TLS

The API key is sent with every request, so fwcheck only talks to a console whose certificate it
trusts. Verification is never switched off.

* **Certificate from a public CA** (e.g. Let's Encrypt) for the host in `FWCHECK_UNIFI_URL`: works as is.
* **Factory certificate of the console** (self-signed, issued for `unifi.local`): fwcheck stops
  before sending anything and shows the certificate's fingerprint:

  ```
  the certificate of udm.example.com is self-signed and issued for unifi.local, ….
  This is normal for a UniFi console without its own certificate.

    fingerprint: 3F:A1:5C:0E:…:E2:90:4B:7D

  To be sure, compare it with the fingerprint your browser shows for https://udm.example.com.
  Trust this certificate and continue? [y/N] y

  To not be asked again, add this line to your configuration (.env), or run sudo fwcheck config unifi:

    FWCHECK_UNIFI_CERT_FINGERPRINT=3FA15C0E…E2904B7D
  ```

  Compare the fingerprint with the one your browser shows (certificate details, SHA-256) while you
  are in your own network. In a terminal, `y` continues the export; anything else aborts it.
  Without a terminal (cron, systemd, a pipe) fwcheck never asks: it stops and prints the line instead.
  Add the line to your `.env`, or let `fwcheck config unifi` ask and save it: from then on fwcheck
  accepts exactly this certificate, for whatever name it is issued, and nothing else, without asking.
* **Certificate changed** (new certificate installed, console reset): fwcheck stops and shows the
  pinned and the presented fingerprint. It deliberately does not ask, so a habitual `y` cannot
  accept a swapped certificate. Update the line only if you changed the certificate yourself, e.g. with
  `sudo fwcheck config unset FWCHECK_UNIFI_CERT_FINGERPRINT` and then `sudo fwcheck config unifi`.

The fingerprint can also be read with
`openssl s_client -connect <host>:443 </dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256`.
On Linux a custom CA can be added with `SSL_CERT_FILE` (or `SSL_CERT_DIR`).

### Caveats

The API paths are taken from the Integration API documentation of Network 10.1 and work with Network
11.1.61: `sites`, `info`, `sites/{siteId}/firewall/zones`, `sites/{siteId}/firewall/policies`,
`sites/{siteId}/traffic-matching-lists`, `sites/{siteId}/networks`, `sites/{siteId}/clients`,
`sites/{siteId}/devices`, paginated with
`offset` and `limit`. A path that differs in your Network version shows up as `404 Not Found` with the
failing path in the error message.

The networks endpoint returns no subnets, so rules that match a subnet (for example the system rule
*Isolated Networks*) cannot be mapped to a network yet.

## `fwcheck draft`

Derives a first draft of the desired state from the newest snapshot and writes it as
`fwcheck.draft.yaml` into that snapshot's directory, next to the files it is derived from:

```
export/2026-12-20T140405Z/
├── snapshot.json, zones.json, policies.json, …
└── fwcheck.draft.yaml
```

You review it and save it as `fwcheck.yaml`, the file later commands test against. Running `draft`
again replaces the draft of that snapshot (it follows from the snapshot alone); fwcheck never writes
`fwcheck.yaml`.

`fwcheck.yaml` describes your network (names, addresses, VLANs). Keep it out of this repository:
`/fwcheck.yaml` is git-ignored here. If you want its history, keep it in a private repository of
your own.

### What you need

A snapshot from [`fwcheck export`](#fwcheck-export). `draft` works offline: it needs neither the console nor
the API key.

```sh
fwcheck export   # or: make export
fwcheck draft    # or: make draft
```

### Configuration

| Variable             | Default  | Description                                          |
|----------------------|----------|------------------------------------------------------|
| `FWCHECK_EXPORT_DIR` | `export` | Directory with the snapshots; the newest one is used |

### The file

```yaml
version: 1
ports: [tcp/22, tcp/80, tcp/443, tcp/random]   # tested where a line names no ports

networks:                                       # grouped by firewall zone
  # zone Internal
  Home:       { vlan: 10, zone: Internal, ipv6: true }
  # zone IoT
  Smart Home: { vlan: 30, zone: IoT }
  Media:      { vlan: 31, zone: IoT }

devices:                                        # IP or MAC addresses, resolved via the UniFi client list
  nas:            192.168.10.20
  home-assistant: aa:bb:cc:00:00:02

expect:
  - { from: zone:Internal,  to: zone:IoT,      allow: true,
      why: control lights and TV from phones }
  - { from: zone:IoT,       to: zone:Internal, allow: false }
  - { from: Media,          to: nas,           ports: [tcp/32400], allow: true,
      why: the TV streams from the NAS }
  # not testable: the checker cannot send as home-assistant
  - { from: home-assistant, to: nas,           ports: [tcp/445], allow: true,
      why: backups }
  # only home-assistant is allowed
  - { from: zone:IoT,       to: nas,           ports: [tcp/445], allow: false,
      why: backups }
  - { from: zone:IoT,       to: gateway,       ports: [tcp/53, udp/53], allow: true }
  - { from: zone:IoT,       to: gateway,       ports: [tcp/8443], allow: true, ip: 6 }
```

* **`networks`**: every enabled network (VLAN) with its firewall zone, grouped by zone. This is
  where a zone is defined: `zone:IoT` means all networks listed with `zone: IoT`. `ipv6: true`
  marks a network UniFi gives IPv6 (the draft sets it from the network's IPv6 configuration): it is
  tested over IPv6 as well, see [How a test is decided](#how-a-test-is-decided).
* **`devices`**: single devices that rules refer to, named after the UniFi client, with the IP or
  MAC address the rule uses. A device without a known client is called `host-<address>` and marked
  `TODO`; give it a name.
* **`expect`**: each line is a statement about the desired state. `from` and `to` take a network or
  device name, `zone:<name>` for all networks of a zone, `gateway` (the UniFi gateway itself) or
  `internet`. When lines overlap, the most specific one wins: device before network before zone,
  with ports before without, one IP version before both.
* **`ip`**: `4` or `6` makes a line about that IP version only; without it a line is about both.
  The draft sets it for policies UniFi limits to IPv4 or IPv6, so a rule that differs between the
  two is tested as it is: above, IoT reaches tcp/8443 of the gateway over IPv6 only.
* **`why`**: the reason for a line, shown when a test fails. It has exactly one source: the
  **description of the UniFi policy** the line comes from (Settings → Policy Engine → the policy →
  Description). A line has a `why` if and only if that policy has a description; lines from policies
  without one, and lines from UniFi defaults, have none. So the reason is maintained where the rule
  is: add descriptions in UniFi and run `fwcheck export` and `fwcheck draft` again. Everything the
  draft derives itself (which policy a line comes from, why a line exists) is a comment.
* **Comments** name the policy a line comes from, and only for your own policies. Lines from what
  UniFi brings along (zone defaults like *Allow All Traffic*, system rules like *Allow DNS* for
  guests) have no comment. The `why`
  goes on a line of its own inside the entry, so long reasons keep the columns aligned. Policies
  listed under **Not tested** show their description too.

A complete draft of an example network is in
[internal/draft/testdata/example.draft.yaml](internal/draft/testdata/example.draft.yaml).

### How the draft is derived

* For every pair of zones that contain networks, plus `gateway` and `internet` as targets, the
  rule that matches all traffic (usually the zone default *Allow/Block All Traffic*, or a policy of
  yours without filters) becomes the zone line.
* Policies applied before it become additional lines: networks, devices (single IP addresses or
  address lists) and TCP/UDP ports.
* A filter of subnets that are exactly the subnets of networks counts as those networks. That is
  how UniFi isolates a network ("Isolate Network" in its settings): the system rule *Isolated
  Networks* blocks its subnet, and the draft turns it into lines like
  `{ from: Guest Flat, to: zone:Internal, allow: false }  # system rule "Isolated Networks"`.
  This needs a snapshot with the subnets of the networks (`fwcheck export` since `netns`).
* A connection needs its answers. For every pair of networks a line allows, the draft looks at the
  other direction, where UniFi applies its rules in order to the answers too. If the first rule that
  matches them blocks, the draft expects block, e.g.
  `{ from: zone:Internal, to: Guests, allow: false }  # answers blocked by system rule "Post-Authorization Restrictions" (Hotspot → Internal)`.
  UniFi's own rules do this for guest networks and isolated networks, while the matrix still shows
  *Allow All*; **Notes** then says that the matrix allows but the firewall blocks.
* A policy that allows ports for **one protocol only** where the zone pair blocks (e.g. DHCP and NTP
  over UDP to the gateway) gets a line below it that blocks the same ports for the other protocol:
  `{ from: zone:IoT, to: gateway, ports: [tcp/67, tcp/123], allow: false }  # only UDP is allowed, policy "IoT → Gateway"`.
  "UDP only" is a decision too; without the line nothing notices the policy widening to TCP and UDP.
  Ports another policy allows for that protocol (DNS over TCP, say) are left out, and so are ports
  fwcheck cannot test: of UDP only port 53, so a TCP-only policy rarely gets such a line.
* A line that blocks **port 53** (tcp/53 or udp/53, to any target) gets a comment naming the networks
  it is tested from: `# port 53 fails if content filtering is on for IoT: the gateway then answers DNS itself`.
  UniFi's content filtering redirects every DNS connection of a network to the gateway before any
  policy applies, so tcp/53 and udp/53 always connect there, even to an address on the internet the
  network may not reach. The snapshot does not say where content filtering is on, so the comment
  stands on every such line: if the test fails, turn content filtering off for that network or
  expect allow.
* **UniFi devices** (switches, access points; from `devices.json`) become devices of the draft,
  named after their UniFi name, with their management address: whoever reaches a switch can
  reconfigure the network. Every line to a device's zone or network gets a line below it with the
  same verdict for the devices, e.g.
  `{ from: zone:IoT, to: [switch-office, ap-living-room], allow: false }  # UniFi devices in Management, as above`.
  A test to a device needs no namespace in its network, so this also covers UniFi's default network
  (VLAN 1), which a checker whose port has another native network cannot join. Lines from the
  device's own zone or network are left out (that traffic does not pass the firewall), the gateway
  is tested as `gateway`, and a device that was not online at the export, or has no IPv4 address in
  one of the networks, is listed under **Notes**. A snapshot from before `devices.json` gets a note
  to export again.
* Return traffic rules and system rules that change nothing for a new connection are left out.
* A policy for a single source device (by MAC or IP) becomes a line `from: <device>`. It belongs to
  the desired state, but the checker cannot send as that device, so the line is marked
  `# not testable` and only `drift` compares it. Next to it the draft adds the line the checker
  can test: the rest of the zone cannot reach the target. Both lines come from the same policy and
  share its `why`.
* A policy UniFi limits to **one IP version** becomes a line with `ip: 4` or `ip: 6`, more specific than
  the zone line, which is about both. Lines for blocked answers are about IPv4 where the rule names
  addresses (they are IPv4 subnets), and the UniFi devices are only tested over IPv4.
* Everything else (ICMP, other subnets, source ports, traffic from the internet, …) is listed as
  a comment under **Not tested**, so nothing disappears silently. **Notes** lists port and address
  lists no policy uses.

Whether a line is tested is decided by fwcheck from the line itself, not by a setting in the file,
so a failing test cannot be switched off by marking it untestable.

## `fwcheck validate`

Checks a desired state file and reports every problem with its line, like a compiler:

```sh
fwcheck validate                     # checks ./fwcheck.yaml
fwcheck validate path/to/file.yaml   # checks any file, e.g. a draft in export/<snapshot>/
make validate-draft                  # drafts from the newest snapshot and validates that draft
```

```
fwcheck.yaml:42: from: "Intrn" is no network or device
fwcheck.yaml:57: unknown key "alow" (allowed: from, to, ports, allow, why)
fwcheck.yaml:57: missing "allow"
```

It works offline and needs no configuration. It checks:

* **Shape**: valid YAML, `version: 1`, no unknown or duplicate keys, `allow` is `true` or `false`.
* **References**: every name in `from` and `to` is a network, a device, `zone:<name>` of a zone that
  has networks, `gateway` or `internet` (the last two only as `to`). A name that differs only in case
  gets a suggestion.
* **Values**: ports like `tcp/443`, `udp/53` or `tcp/random`, VLANs 1–4094, IP or MAC addresses,
  unique network and device names, no device named like a network.
* **Contradictions**: two lines about the same traffic must agree.

Exit code `0` if the file is valid, `1` otherwise. Whether the content is what you want is not
checked: that is the review.

## `fwcheck plan`

A dry run: shows the tests a desired state results in, before anything is sent.

```sh
fwcheck plan                     # plans ./fwcheck.yaml
fwcheck plan path/to/file.yaml   # plans any file
make plan-draft                  # drafts from the newest snapshot and plans that draft
```

```
fwcheck.yaml: 139 tests from 5 networks

from Smart Home (VLAN 30, zone IoT)
  → Home      block  line 49   tcp/22, tcp/80, tcp/443, tcp/random
  → nas       block  line 57   tcp/445
  → gateway   block  line 63   tcp/22, tcp/80, tcp/443, tcp/random
  → gateway   allow  line 64   tcp/53, udp/53
  → internet  allow  line 65   tcp/22, tcp/80, tcp/443, tcp/random
…
Not testable, the checker cannot send as a device:
  line 54: home-assistant → nas (tcp/445): allow

Never decides a test, more specific lines cover everything it applies to:
  line 40: zone:Internal → zone:IoT: block
```

How the tests come about:

* **Sources** are the networks: the checker sends from each VLAN it joins. `zone:<name>` stands for
  all networks of the zone. Lines with a device as source are listed as not testable.
* **Targets** are all other networks, and the devices, `gateway` and `internet` where a line names
  them. A device is only tested on the ports its lines name.
* **Ports**: the default `ports` where an applicable line names none, plus every port an applicable
  line names.
* **The most specific line decides**: the target counts first (device, `gateway` or `internet`
  before network before zone), then the source (network before zone), then ports (with before
  without), then the IP version (`ip: 4` or `ip: 6` before a line about both). Each row names the
  deciding line.
* **IPv6**: from a network with `ipv6: true`, every target that has IPv6 is tested a second time over
  IPv6, shown as e.g. `→ IoT (IPv6)`: the other networks with `ipv6: true`, `gateway`, `internet`
  and devices with an IPv6 address. Rows without `(IPv6)` are IPv4; the first line counts the IPv6
  tests, e.g. `695 tests (62 over IPv6) from 9 networks`, and so does the first line of `run`.

It also lists network pairs no line applies to (**Not covered**) and lines that never decide a test.
Two equally specific lines that disagree are a **conflict**; `plan` then fails with exit code 1.
The full plan of the example network is in
[internal/plan/testdata/example.plan.txt](internal/plan/testdata/example.plan.txt).

## `fwcheck netns`

Works out the network namespaces `fwcheck run` needs, one per network of the desired state, and
writes them as `install-netns.sh` into the current directory. It changes nothing itself: you
review the script and run it as root.

```sh
fwcheck netns                        # for ./fwcheck.yaml and the newest snapshot
fwcheck netns path/to/file.yaml
make netns                           # from a checkout: go run . netns
make netns-draft                     # drafts from the newest snapshot and writes it for that draft
less install-netns.sh                # review it
sudo sh install-netns.sh             # install, start and check; undo: sudo sh install-netns.sh remove
```

For every network it picks:

* **an interface in the VLAN** on the interface with the default route (e.g. `eth0`). The network
  that interface is in arrives untagged and gets a macvlan, all others a VLAN interface. Which
  network that is, `netns` finds from the interface's address; if that is not clear, it asks in a
  terminal and fails without one.
* **a fixed address outside DHCP**: `.5` if it is free, otherwise the next free one, avoiding the
  DHCP range, the gateway, the checker's own address and every address of the client list.
* **the gateway** of the network as default route, or the gateway DHCP hands out if UniFi overrides it.
* **a fixed MAC address**, derived from the interface's MAC and the VLAN ID (`02:` + its last three
  bytes + the VLAN ID), so UniFi shows one client per network, the same after every reboot.
* **IPv6 by SLAAC** in a network with `ipv6: true`: address and default route come from the
  gateway's router advertisements, a stable address from the fixed MAC, no temporary ones. Without
  `ipv6: true` IPv6 stays off in the namespace, so UniFi sees no IPv6 addresses of the checker there.
  After changing `ipv6` in `fwcheck.yaml`, run `netns` and the new `install-netns.sh` again.

It prints that table, what the script will do and which test clients to name in UniFi once (they
send no name of their own). The [guide](https://fwcheck.larmic.de/) shows the output for its
example network: [site/src/example/netns.txt](site/src/example/netns.txt) and
[install-netns.sh](site/src/example/install-netns.sh).

`install-netns.sh` first checks it runs on the machine it was made for (the interface reaches the
gateway of its network directly) and that `arping` from iputils is installed. Then it installs
`/usr/local/sbin/fwcheck-netns` (creates and removes the namespaces), `fwcheck-netns.service`
(at every boot) and, if NetworkManager runs, `/etc/NetworkManager/conf.d/fwcheck.conf` (leaves the
test interfaces `fwc*` alone). Before an address is used, `fwcheck-netns` checks with `arping -D`
that no other device answers for it; a network whose address is taken is left out and reported.
At the end the script checks with `arping` that every namespace sees its gateway: the VLAN arrives,
whatever the firewall allows (a guest network usually blocks ping to the gateway), and that every
namespace with IPv6 has an IPv6 address after a few seconds (a warning only: its IPv6 tests are
skipped until it has one). Network names only ever appear in
comments and quoted data, so a name cannot run anything.

UniFi does not tag its default network (VLAN 1) on a port whose native network is another one, so
`netns` gives it no namespace and lists it as not joined; `fwcheck run` then skips the tests from
and to it, with that reason. Nothing needs to be removed from the desired state for it.

`netns` writes no script if the snapshot does not tell enough about a network: no subnet (an older
snapshot, or a network not managed by the gateway), DHCP that the gateway does not run itself, or
no free address. Run it again, and the new script, whenever networks change in UniFi.

### Configuration

| Variable               | Default        | Description                                          |
|------------------------|----------------|------------------------------------------------------|
| `FWCHECK_EXPORT_DIR`   | `export`       | Directory with the snapshots; the newest one is used |
| `FWCHECK_NETNS_PREFIX` | `fwcheck-vlan` | Prefix of the network namespace per VLAN             |

## `fwcheck run`

Runs every test of the plan once, prints the results and exits: `0` if every test passed, `1`
otherwise. To test regularly, start it from a scheduler (systemd timer, cron). It runs on the
checker, a Linux machine connected to every VLAN.

```sh
sudo fwcheck run                     # runs ./fwcheck.yaml
sudo fwcheck run path/to/file.yaml
make run                             # from a checkout: loads .env, go run with sudo
sudo fwcheck run                     # with an installed binary: settings from /etc/fwcheck/fwcheck.env
make run-draft                       # drafts from the newest snapshot and runs that draft
```

While it runs, a terminal shows one progress line on stderr: a bar, the count, the test that just
finished, the failures so far and the time; it is gone before the results. Without a terminal, e.g.
under the systemd timer, there is only the line `running <n> tests from <m> networks`, so the
journal is not filled with progress.

**A second try for allow tests.** Without a terminal, e.g. under the systemd timer, an `allow` test
that failed runs once more after `FWCHECK_RUN_RETRY_DELAY` (10 minutes by default), and only the
second try counts. A short outage of the uplink would otherwise fail every test to the internet, as
the provider's nightly reconnect does when it brings a new IPv6 prefix and SLAAC takes some minutes to
follow; a rule that really drops still fails an hour later. The second try is a pass of its own: it
joins the networks anew (new SLAAC addresses included), resolves the internet host and asks the
devices again. The run says `<n> allow test(s) failed, running them once more in 10m0s
(FWCHECK_RUN_RETRY_DELAY)` on stderr meanwhile. A **`block` test that failed is never retried**: a
packet that got through where it must not is a leak, whatever happens next. A test that passed only on
the second try counts as passed, but does not hide: the first line says `… passed (6 on the retry)`,
its row says `passed on the retry, at first expected allow, got timeout`, and Home Assistant counts it
in *Recovered tests*. A run at a terminal does not retry: while you work on your file you want the
result now. `FWCHECK_RUN_RETRY_DELAY=off` turns the retry off.

Only one run at a time uses the namespaces: two would open the same test ports there. A run locks
`/run/netns` (flock; read access is enough). If another run holds it, a run at a terminal stops at
once with "another fwcheck run is running, e.g. the one of the timer (systemctl status
fwcheck.service); try again when it is done". A run without terminal, e.g. the timer's, says
`waiting for another fwcheck run to finish` and waits up to 15 minutes, so a run by hand does not
cost the timer its hourly result.

`make run` passes only the `FWCHECK_*` variables of `run` on to `sudo`, never the API key. As root
already, use `make run SUDO=`.

```
fwcheck.yaml: 403 tests: 399 passed, 2 failed, 2 skipped

from IoT (VLAN 3, zone IoT)
  ok    → Intern    block  tcp/22, tcp/80, tcp/443, tcp/41237
  FAIL  → gateway   block  tcp/22: expected block, got connected (line 79)
  skip  → internet  allow  tcp/22, tcp/80, tcp/443, tcp/41237: no internet target configured (FWCHECK_INTERNET_HOST) (line 80)
```

### What you need

* **Linux, root** (or `CAP_SYS_ADMIN` and `CAP_NET_ADMIN`).
* **One network namespace per VLAN**, named `fwcheck-vlan<VLAN ID>` (e.g. `fwcheck-vlan5`), each with
  an interface in that VLAN, an IPv4 address and a default route to the UniFi gateway, and in a
  network with `ipv6: true` an IPv6 address and default route by SLAAC. The system
  sets them up, fwcheck only enters them; [`fwcheck netns`](#fwcheck-netns) writes the script that does it.
  A network without namespace is not joined: every test from it and to it is skipped, with the reason.
  If no network can be joined at all, `run` stops before sending anything.
* fwcheck changes nothing in UniFi and nothing in the network setup.

### Configuration

| Variable                | Default        | Description                                                        |
|-------------------------|----------------|--------------------------------------------------------------------|
| `FWCHECK_NETNS_PREFIX`  | `fwcheck-vlan` | Prefix of the network namespace per VLAN                           |
| `FWCHECK_INTERNET_HOST` | –              | Host for tests to the internet, see below. Unset or `off`: these tests are skipped, so nothing is sent to a third party you did not choose |
| `FWCHECK_INTERNET_PORTS` | `web`         | `web`: test the internet on tcp/80 and tcp/443 only. `all`: on every port, for a host that refuses closed ports |
| `FWCHECK_RUN_TIMEOUT`   | `3s`           | Timeout per connection attempt                                     |
| `FWCHECK_RUN_PARALLEL`  | `16`           | Connection attempts at the same time                               |
| `FWCHECK_RUN_RETRY_DELAY` | `10m`        | Wait before the `allow` tests that failed run once more, up to `30m`; `off` (or `0`) for no retry. Only runs without a terminal retry, see above |
| `FWCHECK_MQTT_URL`      | –              | MQTT broker for Home Assistant: `mqtt://host` (port 1883) or `mqtts://host` (port 8883, TLS). Unset: nothing is sent |
| `FWCHECK_MQTT_USERNAME` | –              | User name at the broker                                            |
| `FWCHECK_MQTT_PASSWORD` | –              | Password at the broker                                             |
| `FWCHECK_MQTT_TOPIC`    | `fwcheck`      | Base topic; the result goes to `<topic>/state`. Also names the device in Home Assistant |
| `FWCHECK_MQTT_REPORT`   | –              | `on`: report this run to the broker. The systemd unit of the package sets it, so a run by hand does not report |

### Report to Home Assistant

`sudo fwcheck config mqtt` asks for the broker, tests the connection and sends the discovery
messages, so Home Assistant shows the device right away, without values. A run reports its result
only with `FWCHECK_MQTT_REPORT=on`, which the systemd unit of the package sets: runs by hand, e.g. while the desired
state is still being worked on, raise no alarm, and say "not reported to Home Assistant". Home
Assistant finds the result by MQTT discovery: a device **fwcheck** with

| Entity        | Type                     | Value                                               |
|---------------|--------------------------|-----------------------------------------------------|
| Firewall      | binary sensor, `problem` | Problem when a test failed; the failed tests (up to 20) and the devices not present as attributes |
| Failed tests  | sensor                   | number                                              |
| Passed tests  | sensor                   | number                                              |
| Skipped tests | sensor                   | number                                              |
| Failures      | sensor                   | `none`, or e.g. `2 failed: IoT → Home tcp/443: …; …`, cut at 255 characters. A state, so the logbook (Activity) and the history show what went wrong |
| Last run      | sensor, `timestamp`      | when the last run ended                             |
| Recovered tests | sensor                 | number of tests that failed at first and passed on the retry; them (up to 20) as the attribute `tests`. No alarm, but its history shows an uplink that drops, e.g. every night |
| *one per network*, named after it | sensor | `ok`, `failed`, or `skipped` when nothing was tested from it (e.g. not joined); the network, VLAN, zone, its counts and its rows as attributes |

The sensor of a network has the rows of the output from that network as the attribute `rows`, one
object per row: `to`, `ip` (4 or 6), `expect` (`allow` or `block`), `status` (`ok`, `FAIL`, `skip`),
`ports`, `reason` and `line`; `recovered` counts the tests from that network that passed only on the
retry. Build a dashboard from them, e.g. a card per network that lists its
failed rows. The entity belongs to the **VLAN**, not the name (`<topic>/network_vlan<VLAN>`): renaming
a network keeps its entity and history, Home Assistant takes the new name with the next run. A new
network gets its entity with the next run. A network that leaves `fwcheck.yaml`, or changes its VLAN,
loses its entity: `run` remembers which VLANs it reported in `/var/lib/fwcheck/mqtt-networks.json`
(`StateDirectory=` of the unit) and sends an empty discovery message for each that is gone, which
deletes the entity. If that file cannot be written, `run` warns and the entity of a removed network
stays (unavailable after two hours).

The discovery messages (`homeassistant/…/config`) and the results (`<topic>/state` and
`<topic>/network_vlan<VLAN>`, JSON) are retained, so Home Assistant has them after a restart. Every entity except *Last run* expires after
two hours without a new result and becomes unavailable: a checker that stopped running is noticed.
fwcheck connects only for the report and speaks MQTT 3.1.1 itself (no library), publishing with QoS 1
so every message is acknowledged. A broker that cannot be reached or refuses makes `run` fail with
"report to MQTT"; the results are in the output anyway.

### How a test is decided

* **Between networks** the checker opens a short-lived test port in the target network itself
  (TCP: accepts and closes; UDP: echoes, only to its own addresses) and connects from the source
  network. Connected means allowed; a refusal or no answer means blocked.
* **To devices, the gateway and the internet** it connects to the real target. Connected or refused
  (a closed port answers itself) means the firewall let the packet through; no answer means
  blocked. UDP is only tested on port 53 with a DNS query; other UDP ports of real targets are
  skipped, nothing answers them reliably.
* **To the internet** it connects to `FWCHECK_INTERNET_HOST`, by default on tcp/80 and tcp/443 only;
  tests on other ports are skipped. A web server answers these two and silently drops the rest,
  which would look like the firewall blocking: an `allow` test on tcp/22 would fail.
  `sudo fwcheck config internet` suggests `fwcheck.larmic.de`, the guide of fwcheck, served by
  GitHub Pages: every run then opens and closes one TCP connection per network and port to it,
  nothing else is sent, but GitHub sees the public address of your network. Any other web server
  works the same way. To test every port, use a host of your own that refuses closed ports (a
  TCP reset, e.g. a small VPS without a firewall that drops) and set `FWCHECK_INTERNET_PORTS=all`.
* `tcp/random` and `udp/random` use one random port from 20000–59999 per run.
* **Is the device there?** A device that is off or asleep does not answer either and would look
  blocked: an `allow` test to it would fail, a `block` test would pass without proving anything. So
  before the tests, `run` asks every device that is a target once with ARP, from the checker's
  namespace in the network whose subnet holds the device's address. ARP stays inside the VLAN; no
  firewall is in between, so this only tells whether the device is on. A device that does not answer
  within `FWCHECK_RUN_TIMEOUT` (ARP repeated every second) is *not present*: its tests are skipped with
  "does not answer in <network> (ARP): off or asleep", the output lists it below the counts, and Home
  Assistant gets it as the attribute `not_present` of *Firewall*. The tests themselves still go
  through the firewall from the source network. A device in a network without namespace (e.g. the
  default network left out by `fwcheck netns`), or a check that fails, is tested as before; then an
  offline device still looks blocked. A device that is never on is never tested: watch the list.
* Devices given only by MAC address are skipped for now; resolving them via UniFi comes later.
* **Over IPv6** the same, between the checker's IPv6 addresses (SLAAC) in the networks with
  `ipv6: true`: to the test port in the target network, to the gateway at the IPv6 default route of
  the source network (its link-local address), to the internet host at its AAAA address and to a
  device at its first IPv6 address in the file. A namespace without IPv6 address yet (no router
  advertisement), a host without AAAA or a device without IPv6 address skip their IPv6 tests, with the
  reason. Devices are checked for presence by ARP, so over IPv4 only.

### Testing the namespace code

`make integration` tests the Linux part against real network namespaces with an nftables router in
a privileged Docker container, and runs an `install-netns.sh` written by `fwcheck netns` against a
trunk port whose other end plays switch and gateway: with an address conflict, without, on the
wrong machine, and `remove`. It sends only files git tracks or would track to Docker, never
`.env`, `export/` or `fwcheck.yaml`.

## Local development

Requirements: [Go](https://go.dev/doc/install) (version from [go.mod](go.mod)) and
[golangci-lint](https://golangci-lint.run/welcome/install/). The race detector needs cgo and a C compiler.

```sh
make              # list all targets
make check        # everything CI checks (run before every commit)
make go-test      # run tests with the race detector
make lint         # run golangci-lint
make go-build-dist # build the release binaries and checksums.txt into ./dist
make export       # run `fwcheck export` with the FWCHECK_* variables from .env or your shell
make draft        # run `fwcheck draft` on the newest snapshot
make validate     # run `fwcheck validate` on ./fwcheck.yaml
make validate-draft # draft from the newest snapshot and validate that draft
make plan         # run `fwcheck plan` on ./fwcheck.yaml
make plan-draft   # draft from the newest snapshot and plan that draft
make netns        # write install-netns.sh for ./fwcheck.yaml (on the checker)
make netns-draft  # draft from the newest snapshot and write install-netns.sh for that draft
make run          # run ./fwcheck.yaml once with sudo (go run -exec sudo)
make run-draft    # draft from the newest snapshot and run that draft once with sudo
make fwcheck-help # the help of fwcheck; CMD=plan for the help of one command
make integration  # test fwcheck run against real network namespaces (privileged Docker)
```

Code layout:

* `main.go`: command dispatch; `config.go`: configuration from environment variables
* `site/`: the guide at [fwcheck.larmic.de](https://fwcheck.larmic.de) (Astro, see [The guide](#the-guide))
* `internal/unifi`: read-only client for the UniFi Network Integration API (pagination, API key, no redirects)
* `internal/export`: writes the snapshot; `internal/snapshot`: its file format, reads it back
* `internal/spec`: the desired state (core, no I/O); `internal/draft`: snapshot → desired state;
  `internal/specfile`: writes and reads it as YAML; `spec.Validate`: the checks of `fwcheck validate`;
  `internal/plan`: the tests of `fwcheck plan`; `internal/run`: executes them (`fwcheck run`),
  the Linux namespace access in `internal/run/linux.go`

## The guide

[fwcheck.larmic.de](https://fwcheck.larmic.de) is a static [Astro](https://astro.build) site in `site/`, built and
deployed to GitHub Pages by [.github/workflows/pages.yml](.github/workflows/pages.yml) when `site/` or Go code
changes. Requirements: Node (version in `site/.nvmrc`).

```sh
make site-install # npm ci and the Chromium of the browser test
make site-dev     # dev server on http://localhost:4321
make site-gates   # every gate of the guide's CI job: format, lint, architecture, types, unit tests,
                  # build, HTML/links/JS budget/no external resources, browser test with accessibility
```

The guide cannot drift from the code unnoticed:

- Its example (`site/src/example/`) starts from a made-up snapshot. `TestSiteExample` (`site_example_test.go`, part
  of `make check`) runs `fwcheck draft` on it, adds the one why of the review, validates, plans and runs the result
  against a simulated network, and compares every file and output the guide prints with what fwcheck writes; after
  changing the snapshot or an output format run `go test -run TestSiteExample -update-site-example` and review the
  diff.
- A unit test of the site compares its configuration reference and command list with the Go code and
  `commands.go`, another one checks that the UniFi zone matrix of the example, its snapshot and its YAML say the same.
- Pages settings (once): Settings → Pages → Source "GitHub Actions", custom domain `fwcheck.larmic.de`, Enforce HTTPS.

## Guardrails for humans and AI agents

The repository is set up so that neither a person nor an AI agent can break `main` unnoticed:

| Guard                         | Where                                     | Catches                                              |
|-------------------------------|-------------------------------------------|------------------------------------------------------|
| `go mod tidy -diff`           | CI `test`, `make check`                   | Untidy or manually edited `go.mod`                   |
| golangci-lint v2              | CI `test`, `make check`                   | Bugs, unhandled errors, insecure code, formatting    |
| Race tests + coverage ≥ 80 %  | CI `test`, `make check`                   | Regressions, data races, untested code               |
| govulncheck                   | CI `test`                                 | Known vulnerabilities in reachable code              |
| Guide gates (`make site-gates`) | CI `pages.yml` `gates`                  | Guide out of sync with the code, broken links, a11y  |
| Cross-compile + smoke test    | CI `build` (amd64, arm64, arm/v7)         | Binary does not build for the Pi or crashes on start |
| CODEOWNERS                    | [.github/CODEOWNERS](.github/CODEOWNERS)  | Weakening tests, lint rules, CI or agent rules       |
| [AGENTS.md](AGENTS.md)        | read by AI agents (`CLAUDE.md` imports it) | Tells agents how to verify and what not to touch     |

CI alone does not stop anything from reaching `main`. Configure a ruleset for `main`
(Settings → Rules → Rulesets → New branch ruleset):

- **Require a pull request before merging**, with **Require review from Code Owners**
- **Require status checks to pass**: `test` and `build`, with **Require branches to be up to date**
- **Block force pushes** and **Restrict deletions**
- Bypass list: *Repository admin*, mode *For pull requests only*.

No guard proves that a change is *correct*. Review what an agent built, especially new tests.

## Installation

Every [GitHub release](https://github.com/larmic/fwcheck/releases) has a package and a plain binary per
architecture:

| Architecture | Package (Debian, Ubuntu, Raspberry Pi OS / Fedora)          | Binary                | For                                 |
|--------------|-------------------------------------------------------------|-----------------------|-------------------------------------|
| arm64        | `fwcheck-linux-arm64.deb` / `.rpm`                          | `fwcheck-linux-arm64` | Raspberry Pi 3/4/5 with a 64-bit OS |
| armv7        | `fwcheck-linux-armv7.deb` / `.rpm`                          | `fwcheck-linux-armv7` | Raspberry Pi 2/3/4 with a 32-bit OS |
| amd64        | `fwcheck-linux-amd64.deb` / `.rpm`                          | `fwcheck-linux-amd64` | Linux on x86-64                     |

`checksums.txt` holds the SHA-256 of all of them. On a Raspberry Pi with a 64-bit OS (`uname -m` prints
`aarch64`):

```sh
cd "$(mktemp -d)" && chmod 755 .   # a fresh directory: no old download is checked, and apt may read it
curl -fLO https://github.com/larmic/fwcheck/releases/latest/download/fwcheck-linux-arm64.deb
curl -fLO https://github.com/larmic/fwcheck/releases/latest/download/checksums.txt
sha256sum --check --ignore-missing checksums.txt
sudo apt install ./fwcheck-linux-arm64.deb    # Fedora: the .rpm with sudo dnf install
fwcheck version
```

The package installs

* `/usr/bin/fwcheck`
* `fwcheck.service` and `fwcheck.timer` (in `/usr/lib/systemd/system`): **installed, not enabled**; when to
  start testing is your decision (`sudo systemctl enable --now fwcheck.timer`). Change them with
  `sudo systemctl edit fwcheck.service`, which an update keeps.
* `/etc/fwcheck/`, for the configuration (written by `fwcheck config`) and the desired state; an update or a
  removal never touches the files in it
* `iproute2` and `arping` as dependencies, used by `install-netns.sh`

An **update** is the same commands with the newer package; the timer stays enabled. `sudo apt remove fwcheck`
removes it. `releases/latest/download/<file>` always gets the newest release; a pre-release (`v1.2.3-rc.1`)
only by its version, e.g. `releases/download/v1.2.3-rc.1/fwcheck-linux-arm64.deb`.

Without `.deb` or `.rpm`, install the binary as `/usr/local/bin/fwcheck` and the units from
[packaging/](packaging/) into `/etc/systemd/system` (with that path in `ExecStart`); the guide shows how:
[Install by hand](https://fwcheck.larmic.de/install-by-hand/).

### Build it yourself

For another platform, or before there is a release: with [Go](https://go.dev/doc/install) (version from
[go.mod](go.mod)).

```sh
git clone https://github.com/larmic/fwcheck.git && cd fwcheck
make go-build-dist        # dist/fwcheck-linux-{amd64,arm64,armv7} and checksums.txt
make go-build-packages    # the same plus a .deb and an .rpm per architecture (nfpm, packaging/nfpm.yaml)
make go-build-binary      # or ./bin/fwcheck for this machine, e.g. macOS for export, draft and plan
```

A binary built with plain `go build` reports its version as `dev`.

## Releases

The version comes from git, there is no version file; `fwcheck version` prints it.

| Event               | CI result                                                          | Version in binary |
|---------------------|--------------------------------------------------------------------|-------------------|
| Pull request, push  | binaries and packages built and smoke-tested (the .deb installed), not published | short commit SHA  |
| Tag `v1.2.3`        | GitHub release `v1.2.3` with the binaries, packages and `checksums.txt` | `v1.2.3`          |
| Tag `v1.2.3-rc.1`   | the same as a pre-release: not marked as latest                    | `v1.2.3-rc.1`     |

Create a release with `make release`, a release candidate with `make pre-release`. Both suggest the next
version (the next minor version, or the next `-rc.N` of the version being prepared), ask for it and for a
confirmation, and only tag a clean `main` that is the same as `origin/main`; then they push the tag.
`DRY_RUN=1 make release` shows what would happen. By hand: `git tag v1.2.3 && git push origin v1.2.3`.

The release job runs only after `test` and `build` passed for the tagged commit, and it is the only job with
write access to the repository. A pre-release is downloaded by its version, e.g.
`https://github.com/larmic/fwcheck/releases/download/v1.2.3-rc.1/fwcheck-linux-arm64`; `releases/latest`
always gets the newest real release.

The release notes are the subjects of the commits since the previous version (`scripts/release-notes.sh`):
a release lists everything since the previous release, its candidates included; a candidate lists what is
new since the previous tag. So a commit subject should make sense to someone who reads the notes.
`sh scripts/release-notes.sh v1.2.3` shows them for a tag that exists.

## Dependency updates

[Renovate](renovate.json) opens grouped PRs (Go toolchain, GitHub Actions + golangci-lint), waits 3 days after a
release (`minimumReleaseAge`) and merges `minor`, `patch` and digest updates automatically once CI is green. Major
updates and GitHub Actions updates wait for review.
