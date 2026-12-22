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

export const BUILD = `git clone ${REPO.url}.git && cd fwcheck
make go-build-dist        # dist/fwcheck-linux-{amd64,arm64,armv7} and checksums.txt
make go-build-binary      # or ./bin/fwcheck for this machine, e.g. macOS for export and plan`;

export const EXPORT = `export FWCHECK_UNIFI_URL=https://${hostIn('Management', GATEWAY_HOST)}
export FWCHECK_UNIFI_API_KEY=...          # the key of the view-only user
fwcheck export`;

export const FINGERPRINT = `openssl s_client -connect ${hostIn('Management', GATEWAY_HOST)}:443 </dev/null 2>/dev/null \\
  | openssl x509 -noout -fingerprint -sha256 | cut -d= -f2    # only the hex digits after "Fingerprint="`;

export const RUN = `sudo --preserve-env=FWCHECK_NETNS_PREFIX,FWCHECK_INTERNET_HOST,FWCHECK_RUN_TIMEOUT,FWCHECK_RUN_PARALLEL \\
  fwcheck run fwcheck.yaml`;

export const FWCHECK_ENV = `# /etc/fwcheck/fwcheck.env: the configuration of fwcheck run (no API key needed)
# Tests to internet need a host that answers on every port they test, by accepting or refusing:
# a host that silently drops a port makes an allow test fail. Give the internet lines of your
# fwcheck.yaml ports the host serves, e.g. ports: [tcp/80, tcp/443], before you set it.
#FWCHECK_INTERNET_HOST=www.example.com
FWCHECK_RUN_TIMEOUT=3s
FWCHECK_RUN_PARALLEL=16
`;

export const FWCHECK_UNIT = `# /etc/systemd/system/fwcheck.service
[Unit]
Description=fwcheck: test the firewall against the desired state
Requires=fwcheck-netns.service
After=fwcheck-netns.service

[Service]
Type=oneshot
EnvironmentFile=/etc/fwcheck/fwcheck.env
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
