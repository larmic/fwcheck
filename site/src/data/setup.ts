// The files and commands of the setup steps, written for the example network (example.ts). They are examples to
// adapt: fwcheck itself never creates namespaces, interfaces or routes (fwcheck netns only writes a script), and
// never schedules itself: its package installs the timer, the person enables it.
import { GATEWAY_HOST, hostIn } from './example.ts';
import { REPO } from './site.ts';

export const NETNS = `less install-netns.sh      # review it
sudo sh install-netns.sh   # undo: sudo sh install-netns.sh remove`;

export const INSTALL = `cd "$(mktemp -d)" && chmod 755 .   # a fresh directory: no old download is checked
uname -m                 # aarch64: arm64, armv7l: armv7, x86_64: amd64
PKG=fwcheck-linux-arm64.deb  # on Fedora the .rpm
curl -fLO "${REPO.latest}/$PKG"
curl -fLO "${REPO.latest}/checksums.txt"
sha256sum --check --ignore-missing checksums.txt
sudo apt install "./$PKG"    # on Fedora: sudo dnf install "./$PKG"
fwcheck version`;

// The same without a package, on the page Install by hand.
export const INSTALL_BY_HAND = `cd "$(mktemp -d)"        # a fresh directory: no old download is checked
uname -m                 # aarch64: arm64, armv7l: armv7, x86_64: amd64
ASSET=fwcheck-linux-arm64
curl -fLO "${REPO.latest}/$ASSET"
curl -fLO "${REPO.latest}/checksums.txt"
sha256sum --check --ignore-missing checksums.txt
sudo install -m 0755 "$ASSET" /usr/local/bin/fwcheck
sudo install -d /etc/fwcheck
fwcheck version`;

export const ARPING = `sudo apt install iproute2 iputils-arping   # Debian and the like
sudo dnf install iproute iputils           # Fedora and the like
sudo pacman -S iproute2 iputils            # Arch`;

export const EXPORT = `fwcheck export`;

export const CONFIG_UNIFI = `$ sudo fwcheck config unifi
UniFi console, e.g. https://192.168.1.1: https://${hostIn('Management', GATEWAY_HOST)}
API key of a view-only user:
Site [default]:
… the fingerprint of the console certificate, then: Trust this certificate and continue? [y/N] y
Testing the API key … ok (UniFi Network 10.1.84)
Saved FWCHECK_UNIFI_API_KEY, FWCHECK_UNIFI_CERT_FINGERPRINT, FWCHECK_UNIFI_URL in /etc/fwcheck/fwcheck.env.`;

export const RUN = `sudo fwcheck run fwcheck.yaml`;

export const CONFIG_INTERNET_CMD = `sudo fwcheck config internet`;

export const CONFIG_INTERNET = `$ sudo fwcheck config internet
Host for tests to the internet, or off [fwcheck.larmic.de]:
Testing the connection to fwcheck.larmic.de on tcp/443 … ok
Saved FWCHECK_INTERNET_HOST in /etc/fwcheck/fwcheck.env.
Every network now tests the internet on tcp/80 and tcp/443.`;

export const CONFIG_MQTT_CMD = `sudo fwcheck config mqtt`;

export const CONFIG_MQTT = `$ sudo fwcheck config mqtt
MQTT broker, e.g. mqtt://homeassistant.local:1883: mqtt://homeassistant.local
User name (empty for none): fwcheck
Password:
Testing the connection to homeassistant.local:1883 … ok
Saved FWCHECK_MQTT_PASSWORD, FWCHECK_MQTT_URL, FWCHECK_MQTT_USERNAME in /etc/fwcheck/fwcheck.env.
Home Assistant now shows the device fwcheck, without values yet: the timer of fwcheck run reports them.`;

// Without Home Assistant: systemd starts this unit when fwcheck.service fails. ntfy is one example.
export const NOTIFY_UNIT = `# /etc/systemd/system/fwcheck-notify.service
[Unit]
Description=fwcheck: tell someone that a run failed

[Service]
Type=oneshot
# an example with ntfy: pick a long topic name nobody guesses, or send a mail instead
ExecStart=/usr/bin/curl -fsS -H "Title: fwcheck found a problem" \\
  -d "See journalctl -u fwcheck.service" https://ntfy.sh/YOUR-TOPIC
`;

export const NOTIFY = `sudo systemctl edit fwcheck.service      # add the two lines below, then save
#   [Unit]
#   OnFailure=fwcheck-notify.service
sudo systemctl start fwcheck-notify.service   # try it once: the message arrives`;

// The units of the package (packaging/), for an install by hand: setup.test.ts keeps them equal.
export const FWCHECK_UNIT = `# /etc/systemd/system/fwcheck.service
[Unit]
Description=fwcheck: test the firewall against the desired state
Documentation=https://fwcheck.larmic.de
Requires=fwcheck-netns.service
After=fwcheck-netns.service

[Service]
Type=oneshot
# the settings come from /etc/fwcheck/fwcheck.env, which fwcheck reads itself
ExecStart=/usr/local/bin/fwcheck run /etc/fwcheck/fwcheck.yaml
# report to Home Assistant, if fwcheck config mqtt set it up; a run by hand does not
Environment=FWCHECK_MQTT_REPORT=on
# root, but only with what fwcheck needs: enter namespaces, open test ports below 1024, ask devices
# with ARP whether they are on (AF_PACKET)
CapabilityBoundingSet=CAP_SYS_ADMIN CAP_NET_BIND_SERVICE CAP_NET_RAW
NoNewPrivileges=yes
ProtectSystem=strict
# writable despite ProtectSystem: which networks the last report to Home Assistant had
StateDirectory=fwcheck
ProtectHome=yes
PrivateTmp=yes
RestrictNamespaces=net
RestrictAddressFamilies=AF_INET AF_INET6 AF_NETLINK AF_UNIX AF_PACKET
`;

export const FWCHECK_TIMER = `# /etc/systemd/system/fwcheck.timer
[Unit]
Description=Run fwcheck regularly
Documentation=https://fwcheck.larmic.de

[Timer]
OnBootSec=5min
OnUnitActiveSec=1h
RandomizedDelaySec=2min

[Install]
WantedBy=timers.target
`;

export const SCHEDULE = `sudo cp fwcheck.yaml /etc/fwcheck/fwcheck.yaml
sudo systemctl enable --now fwcheck.timer`;

// Without a package: the units of packaging/, with the binary in /usr/local/bin.
export const SCHEDULE_BY_HAND = `sudo systemctl daemon-reload`;

export const UPGRADE_FROM_HAND = `sudo systemctl disable --now fwcheck.timer
sudo rm /etc/systemd/system/fwcheck.service /etc/systemd/system/fwcheck.timer /usr/local/bin/fwcheck
sudo systemctl daemon-reload
sudo apt install ./fwcheck-linux-arm64.deb   # step 2 of the guide
hash -r                                      # the shell forgets /usr/local/bin/fwcheck
sudo systemctl enable --now fwcheck.timer`;

export const TRY_NOW = `sudo systemctl start fwcheck.service        # one run now instead of waiting for the timer
systemctl status fwcheck.service --no-pager   # status=0/SUCCESS: every test passed
systemctl list-timers fwcheck.timer           # when the next run is`;

export const RESULTS = `journalctl -u fwcheck.service --since yesterday   # the output of every run
journalctl -u fwcheck.service -g FAIL            # only the failed tests
systemctl --failed                               # fwcheck.service shows up here after a failed test`;

// A Home Assistant automation that sends a message when fwcheck finds a problem or stops reporting.
export const HA_AUTOMATION = `alias: fwcheck found a problem
triggers:
  - trigger: state
    entity_id: binary_sensor.fwcheck_firewall
    to: "on"
  - trigger: state
    entity_id: binary_sensor.fwcheck_firewall
    to: unavailable
    for: "00:10:00"
actions:
  - action: notify.mobile_app_your_phone   # your phone in the Home Assistant app
    data:
      title: fwcheck
      message: >
        {% if is_state('binary_sensor.fwcheck_firewall', 'unavailable') %}
          No result for two hours: is the checker still running?
        {% else %}
          {{ states('sensor.fwcheck_failed_tests') }} tests failed:
          {{ state_attr('binary_sensor.fwcheck_firewall', 'failures') | join(', ') }}
        {% endif %}`;
