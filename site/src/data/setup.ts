// The files and commands of the setup steps, written for the example network (example.ts). They are examples to
// adapt: fwcheck itself never creates namespaces, interfaces or routes (fwcheck netns only writes a script), and
// never schedules itself.
import { GATEWAY_HOST, hostIn } from './example.ts';
import { REPO } from './site.ts';

export const NETNS = `sudo apt install iputils-arping   # once: arping checks every address before it is used
less install-netns.sh             # review it
sudo sh install-netns.sh          # undo: sudo sh install-netns.sh remove`;

export const INSTALL = `uname -m                 # aarch64: arm64, armv7l: armv7, x86_64: amd64
ASSET=fwcheck-linux-arm64
curl -fLO "${REPO.latest}/$ASSET"
curl -fLO "${REPO.latest}/checksums.txt"
sha256sum --check --ignore-missing checksums.txt
sudo install -m 0755 "$ASSET" /usr/local/bin/fwcheck
fwcheck version`;

export const EXPORT = `sudo fwcheck config unifi    # asks for console and API key, checks both, saves them
fwcheck export`;

export const CONFIG_UNIFI = `$ sudo fwcheck config unifi
UniFi console, e.g. https://192.168.1.1: https://${hostIn('Management', GATEWAY_HOST)}
API key of a view-only user:
Site [default]:
… the fingerprint of the console certificate, then: Trust this certificate and continue? [y/N] y
Testing the API key … ok (UniFi Network 10.1.84)
Saved FWCHECK_UNIFI_API_KEY, FWCHECK_UNIFI_CERT_FINGERPRINT, FWCHECK_UNIFI_URL in /etc/fwcheck/fwcheck.env.`;

export const FINGERPRINT = `openssl s_client -connect ${hostIn('Management', GATEWAY_HOST)}:443 </dev/null 2>/dev/null \\
  | openssl x509 -noout -fingerprint -sha256 | cut -d= -f2    # only the hex digits after "Fingerprint="`;

export const RUN = `sudo fwcheck run fwcheck.yaml`;

export const CONFIG_RUN = `sudo fwcheck config set FWCHECK_INTERNET_HOST www.example.com   # optional, see the box above
sudo fwcheck config show                                          # every setting and where it comes from`;

export const CONFIG_MQTT = `$ sudo fwcheck config mqtt
MQTT broker, e.g. mqtt://homeassistant.local:1883: mqtt://homeassistant.local
User name (empty for none): fwcheck
Password:
Testing the connection to homeassistant.local:1883 … ok
Saved FWCHECK_MQTT_PASSWORD, FWCHECK_MQTT_URL, FWCHECK_MQTT_USERNAME in /etc/fwcheck/fwcheck.env.`;

export const FWCHECK_UNIT = `# /etc/systemd/system/fwcheck.service
[Unit]
Description=fwcheck: test the firewall against the desired state
Requires=fwcheck-netns.service
After=fwcheck-netns.service

[Service]
Type=oneshot
# the settings come from /etc/fwcheck/fwcheck.env, which fwcheck reads itself
ExecStart=/usr/local/bin/fwcheck run /etc/fwcheck/fwcheck.yaml
# root, but only with what fwcheck needs: enter namespaces, open test ports below 1024
CapabilityBoundingSet=CAP_SYS_ADMIN CAP_NET_BIND_SERVICE
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
RestrictNamespaces=net
RestrictAddressFamilies=AF_INET AF_INET6 AF_NETLINK AF_UNIX
`;

export const FWCHECK_TIMER = `# /etc/systemd/system/fwcheck.timer
[Unit]
Description=Run fwcheck regularly

[Timer]
OnBootSec=5min
OnUnitActiveSec=1h
RandomizedDelaySec=2min

[Install]
WantedBy=timers.target
`;

export const SCHEDULE = `sudo install -d /etc/fwcheck
sudo cp fwcheck.yaml /etc/fwcheck/fwcheck.yaml
sudo systemctl daemon-reload
sudo systemctl enable --now fwcheck.timer
journalctl -u fwcheck.service           # the results of every run
systemctl --failed                      # fwcheck.service shows up here after a failed test`;
