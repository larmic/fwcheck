#!/bin/sh
# install-netns.sh: sets up the network namespaces fwcheck run tests from.
# Written by fwcheck netns dev from export/2026-12-20T140405Z and fwcheck.yaml.
#
# Review it before you run it: it changes the network setup of this machine.
#
#   sudo sh install-netns.sh          install, start the namespaces and check them
#   sudo sh install-netns.sh remove   undo everything it installed
#
# What it does:
#   1. checks it runs on the machine it was made for: eth0 in Management (10.0.1.0/24),
#      and that arping is installed (to check addresses for conflicts and the gateways)
#   2. writes /usr/local/sbin/fwcheck-netns: creates one namespace per network (table below)
#   3. writes /etc/NetworkManager/conf.d/fwcheck.conf and reloads NetworkManager, if it runs:
#      NetworkManager leaves the test interfaces fwc* alone
#   4. writes and enables /etc/systemd/system/fwcheck-netns.service: the namespaces now and at every boot
#   5. checks every namespace sees its gateway (arping: the VLAN arrives, whatever the firewall allows)
#
# The namespaces, one per network of fwcheck.yaml:
#   VLAN  network           address             gateway          MAC                IPv6
#   1     Management *      10.0.1.5/24         10.0.1.1         02:12:34:56:00:01  -
#   10    Home              10.0.10.5/24        10.0.10.1        02:12:34:56:00:0a  -
#   30    Smart Home        10.0.30.5/24        10.0.30.1        02:12:34:56:00:1e  -
#   31    Media             10.0.31.5/24        10.0.31.1        02:12:34:56:00:1f  -
#   50    Guest             10.0.50.5/24        10.0.50.1        02:12:34:56:00:32  -
#   * untagged on eth0 (the network it is in): a macvlan, all others are VLAN interfaces
#
# fwcheck itself never changes this machine; to change the setup, run fwcheck netns again
# and run the new install-netns.sh.
set -eu

PARENT=eth0
PREFIX=fwcheck-vlan
# Management (VLAN 1): the network eth0 is in, untagged
NATIVE_SUBNET=10.0.1.0/24
NATIVE_GATEWAY=10.0.1.1

die() { echo "install-netns.sh: $*" >&2; exit 1; }

nm_running() { command -v systemctl >/dev/null && systemctl is-active --quiet NetworkManager; }

remove() {
  systemctl disable --now fwcheck-netns.service 2>/dev/null || true   # stopping runs fwcheck-netns down
  if [ -x /usr/local/sbin/fwcheck-netns ]; then /usr/local/sbin/fwcheck-netns down; fi
  rm -f /usr/local/sbin/fwcheck-netns /etc/systemd/system/fwcheck-netns.service /etc/NetworkManager/conf.d/fwcheck.conf
  systemctl daemon-reload
  if nm_running; then systemctl reload NetworkManager; fi
  echo "removed the namespaces, /usr/local/sbin/fwcheck-netns, /etc/systemd/system/fwcheck-netns.service and /etc/NetworkManager/conf.d/fwcheck.conf"
}

[ "$(id -u)" -eq 0 ] || die "run it as root: sudo sh $0"
case "${1:-install}" in
  install) ;;
  remove) remove; exit 0 ;;
  *) echo "usage: sh $0 [install|remove]" >&2; exit 2 ;;
esac

# 1. the machine this script was made for, with arping
ip link show dev "$PARENT" >/dev/null 2>&1 ||
  die "there is no interface $PARENT: was this script made on another machine?"
case "$(ip -4 route get "$NATIVE_GATEWAY" 2>/dev/null)" in
  *" via "* | "") die "$PARENT is not in $NATIVE_SUBNET: was this script made on another machine?" ;;
  *" dev $PARENT "*) ;;
  *) die "$PARENT is not in $NATIVE_SUBNET: was this script made on another machine?" ;;
esac
arping -V 2>&1 | grep -q iputils ||
  die "needs arping from iputils to check addresses and gateways: sudo apt install iputils-arping"

# 2. fwcheck-netns
mkdir -p /usr/local/sbin /etc/systemd/system
cat >/usr/local/sbin/fwcheck-netns.tmp <<'FWCHECK_NETNS'
#!/bin/sh
# fwcheck-netns: one network namespace per VLAN for fwcheck run.
# Written by install-netns.sh (fwcheck netns dev): to change it, run fwcheck netns again.
# Usage: fwcheck-netns up | down     (as root)
set -eu

PARENT=eth0
PREFIX=fwcheck-vlan

# Remove every namespace of fwcheck, and test interfaces an interrupted "up" left behind.
down() {
  for ns in $(ip netns list | awk '{print $1}'); do
    case "$ns" in "$PREFIX"[0-9]*) ip netns del "$ns" ;; esac
  done
  for dev in $(ip -o link show | awk -F': ' '{print $2}' | cut -d@ -f1); do
    case "$dev" in fwc[0-9]*) ip link del "$dev" 2>/dev/null || true ;; esac
  done
}

up() {
  down
  failed=0
  while read -r vlan kind addr gw mac family name; do
    ns="$PREFIX$vlan"
    dev="fwc$vlan"
    ip netns add "$ns"
    if [ "$kind" = native ]; then
      # untagged: a second interface on $PARENT with its own MAC address
      ip link add link "$PARENT" name "$dev" address "$mac" type macvlan mode bridge
    else
      # tagged with the VLAN ID, with its own MAC address
      ip link add link "$PARENT" name "$dev" address "$mac" type vlan id "$vlan"
    fi
    ip link set dev "$dev" netns "$ns"
    if [ "$family" = ipv6 ]; then
      # IPv6 by SLAAC: address and default route from the gateway's router advertisements. A stable
      # address from the fixed MAC, no temporary ones that would show up as more clients in UniFi
      ip netns exec "$ns" sysctl -q -w net.ipv6.conf.all.disable_ipv6=0 net.ipv6.conf.default.disable_ipv6=0 \
        "net.ipv6.conf.$dev.disable_ipv6=0" "net.ipv6.conf.$dev.accept_ra=1" "net.ipv6.conf.$dev.autoconf=1" \
        "net.ipv6.conf.$dev.use_tempaddr=0" "net.ipv6.conf.$dev.addr_gen_mode=0"
    else
      # no IPv6 in this network: no IPv6 addresses that would show up as more clients in UniFi
      ip netns exec "$ns" sysctl -q -w net.ipv6.conf.all.disable_ipv6=1 net.ipv6.conf.default.disable_ipv6=1
    fi
    ip -n "$ns" link set lo up
    ip -n "$ns" link set "$dev" up
    # duplicate address detection: does another device answer for this address already?
    if ! ip netns exec "$ns" arping -q -D -c 2 -w 3 -I "$dev" "${addr%/*}"; then
      echo "fwcheck-netns: ${addr%/*} in VLAN $vlan ($name) is used by another device; $ns left out" >&2
      ip netns del "$ns"
      failed=1
      continue
    fi
    ip -n "$ns" addr add "$addr" dev "$dev"
    ip -n "$ns" route add default via "$gw"
  done <<'NETWORKS'
1    native 10.0.1.5/24        10.0.1.1        02:12:34:56:00:01 ipv4 Management
10   tagged 10.0.10.5/24       10.0.10.1       02:12:34:56:00:0a ipv4 Home
30   tagged 10.0.30.5/24       10.0.30.1       02:12:34:56:00:1e ipv4 Smart Home
31   tagged 10.0.31.5/24       10.0.31.1       02:12:34:56:00:1f ipv4 Media
50   tagged 10.0.50.5/24       10.0.50.1       02:12:34:56:00:32 ipv4 Guest
NETWORKS
  return "$failed"
}

case "${1:-}" in
  up) up ;;
  down) down ;;
  *) echo "usage: $0 up|down" >&2; exit 2 ;;
esac
FWCHECK_NETNS
chmod 0755 /usr/local/sbin/fwcheck-netns.tmp
mv /usr/local/sbin/fwcheck-netns.tmp /usr/local/sbin/fwcheck-netns

# 3. NetworkManager, only if it runs
if nm_running; then
  mkdir -p /etc/NetworkManager/conf.d
  cat >/etc/NetworkManager/conf.d/fwcheck.conf <<'NM_CONF'
# /etc/NetworkManager/conf.d/fwcheck.conf: written by install-netns.sh (fwcheck netns)
# NetworkManager leaves the test interfaces of fwcheck alone.
[keyfile]
unmanaged-devices=interface-name:fwc*
NM_CONF
  systemctl reload NetworkManager
fi

# 4. the systemd unit: the namespaces now and at every boot
cat >/etc/systemd/system/fwcheck-netns.service <<'UNIT'
# /etc/systemd/system/fwcheck-netns.service: written by install-netns.sh (fwcheck netns)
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
UNIT
systemctl daemon-reload
systemctl enable fwcheck-netns.service
status=0
systemctl restart fwcheck-netns.service || {
  echo "install-netns.sh: fwcheck-netns.service failed, see: journalctl -u fwcheck-netns.service" >&2
  status=1
}

# 5. every namespace sees its gateway. ARP, not ping: the firewall may block ping to the gateway
# (a guest network usually does), but the gateway answers ARP whenever the VLAN arrives.
echo "Checking every namespace sees its gateway (arping):"
while read -r vlan _ addr gw _ family name; do
  if ip netns exec "$PREFIX$vlan" arping -q -c 2 -w 3 -I "fwc$vlan" "$gw" >/dev/null 2>&1; then
    echo "  ok    VLAN $vlan $name: $addr sees $gw"
  else
    echo "  FAIL  VLAN $vlan $name: $addr does not see $gw"
    status=1
  fi
  if [ "$family" = ipv6 ]; then
    # SLAAC needs a router advertisement, which the gateway sends every few seconds
    addr6=""
    for _ in 1 2 3 4 5 6 7 8 9 10; do
      addr6=$(ip -n "$PREFIX$vlan" -6 -o addr show dev "fwc$vlan" scope global | awk '{print $4; exit}')
      [ -z "$addr6" ] || break
      sleep 1
    done
    if [ -n "$addr6" ]; then
      echo "  ok    VLAN $vlan $name: IPv6 $addr6"
    else
      echo "  warn  VLAN $vlan $name: no IPv6 address yet (no router advertisement); its IPv6 tests are skipped until it has one"
    fi
  fi
done <<'NETWORKS'
1    native 10.0.1.5/24        10.0.1.1        02:12:34:56:00:01 ipv4 Management
10   tagged 10.0.10.5/24       10.0.10.1       02:12:34:56:00:0a ipv4 Home
30   tagged 10.0.30.5/24       10.0.30.1       02:12:34:56:00:1e ipv4 Smart Home
31   tagged 10.0.31.5/24       10.0.31.1       02:12:34:56:00:1f ipv4 Media
50   tagged 10.0.50.5/24       10.0.50.1       02:12:34:56:00:32 ipv4 Guest
NETWORKS
if [ "$status" -ne 0 ]; then
  die "not every namespace works yet, see above. A VLAN that is not tagged on the switch port fails like this."
fi
echo "Done. Name the test clients in UniFi once, see the output of fwcheck netns."
