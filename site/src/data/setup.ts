// The files and commands of the setup steps, written for the example network (example.ts). They are examples to
// adapt: fwcheck itself never creates namespaces, interfaces or routes, and never schedules itself.
import { CHECKER_HOST, GATEWAY_HOST, NATIVE_NETWORK, SUBNET, desired, hostIn } from './example.ts';
import { REPO } from './site.ts';

const networks = desired.networks.toSorted((a, b) => a.vlan - b.vlan);
const prefix = (network: string) => (SUBNET[network] ?? '').split('/')[1] ?? '24';
const native = networks.find((n) => n.name === NATIVE_NETWORK);

const rows = networks
  .map(
    (n) =>
      `${String(n.vlan).padEnd(3)} ${`${hostIn(n.name, CHECKER_HOST)}/${prefix(n.name)}`.padEnd(14)} ${hostIn(n.name, GATEWAY_HOST).padEnd(10)}  # ${n.name}`,
  )
  .join('\n');

export const NETNS_SCRIPT = `#!/bin/sh
# One network namespace per VLAN for fwcheck: fwcheck-vlan<VLAN ID>, each with an interface in
# that VLAN, the checker's address and a default route to the UniFi gateway.
# Usage: fwcheck-netns up | down        (as root; values of the example network, adapt them)
set -eu

PARENT=eth0       # the wired interface on the trunk port
NATIVE=${native?.vlan ?? 1}          # the VLAN the switch port sends untagged (native network)
NATIVE_MAC=02:00:00:00:00:01   # fixed MAC of the native interface: pick your own (02:... is locally administered)

# VLAN  address of the checker  gateway
NETWORKS="
${rows}
"

down() {
  echo "$NETWORKS" | while read -r vlan addr gw rest; do
    [ -n "$vlan" ] || continue
    ip -n "fwcheck-vlan$vlan" link del "fwc$vlan" 2>/dev/null || true
    ip link del "fwc$vlan" 2>/dev/null || true    # left over by an interrupted up
    ip netns del "fwcheck-vlan$vlan" 2>/dev/null || true
  done
}

up() {
  down
  echo "$NETWORKS" | while read -r vlan addr gw rest; do
    [ -n "$vlan" ] || continue
    ns="fwcheck-vlan$vlan"
    dev="fwc$vlan"
    ip netns add "$ns"
    if [ "$vlan" = "$NATIVE" ]; then
      # untagged: a second interface on eth0 with its own, fixed MAC address
      ip link add link "$PARENT" name "$dev" address "$NATIVE_MAC" type macvlan mode bridge
    else
      # tagged with the VLAN ID
      ip link add link "$PARENT" name "$dev" type vlan id "$vlan"
    fi
    ip link set dev "$dev" netns "$ns"
    ip -n "$ns" link set lo up
    ip -n "$ns" link set "$dev" up
    ip -n "$ns" addr add "$addr" dev "$dev"
    ip -n "$ns" route add default via "$gw"
  done
}

case "\${1:-}" in
  up) up ;;
  down) down ;;
  *) echo "usage: $0 up|down" >&2; exit 2 ;;
esac
`;

export const NETNS_INSTALL = `sudo install -m 0755 fwcheck-netns /usr/local/sbin/fwcheck-netns
sudo fwcheck-netns up`;

export const NM_RELOAD = `sudo systemctl reload NetworkManager`;

export const NM_CONF = `# /etc/NetworkManager/conf.d/fwcheck.conf: leave the interfaces of fwcheck alone
[keyfile]
unmanaged-devices=interface-name:fwc*
`;

export const NETNS_UNIT = `# /etc/systemd/system/fwcheck-netns.service
[Unit]
Description=Network namespaces for fwcheck
Wants=network-online.target
After=network-online.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/local/sbin/fwcheck-netns up
ExecStop=/usr/local/sbin/fwcheck-netns down

[Install]
WantedBy=multi-user.target
`;

const from = networks.find((n) => n.name === 'Smart Home') ?? networks[0]!;
export const NETNS_VERIFY = `sudo systemctl enable --now fwcheck-netns.service
ip netns list                                         # fwcheck-vlan1, fwcheck-vlan10, ...
sudo ip -n fwcheck-vlan${from.vlan} addr show                     # ${hostIn(from.name, CHECKER_HOST)} on fwc${from.vlan}
sudo ip netns exec fwcheck-vlan${from.vlan} ping -c 3 ${hostIn(from.name, GATEWAY_HOST)}     # the gateway answers`;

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
