#!/bin/sh
# A trunk port for TestInstallScript (make integration, as root). The checker's interface trunk0
# is in this namespace, its peer sw0 in the namespace fwtest-gw, which plays switch and UniFi
# gateway: VLAN 1 untagged (10.0.1.1/24, the checker has 10.0.1.100 there), VLAN 10 and
# VLAN 30 tagged (10.0.10.1/24, 10.0.30.1/24).
#
# Usage: trunk-setup.sh up | down | conflict-on | conflict-off | show
#   conflict-on/off  another device takes 10.0.30.5, the address the checker wants in VLAN 30
#   show             the test interfaces in the namespaces fwtest-ns*, and what the gateway sees
set -eu

down() {
  ip netns del fwtest-gw 2>/dev/null || true
  ip link del trunk0 2>/dev/null || true
}

up() {
  down
  ip netns add fwtest-gw
  ip link add trunk0 type veth peer name sw0
  ip link set sw0 netns fwtest-gw
  ip link set trunk0 up
  ip addr add 10.0.1.100/24 dev trunk0

  ip -n fwtest-gw link set lo up
  ip -n fwtest-gw link set sw0 up
  ip -n fwtest-gw addr add 10.0.1.1/24 dev sw0
  for vlan in 10 30; do
    ip -n fwtest-gw link add link sw0 name "sw0.$vlan" type vlan id "$vlan"
    ip -n fwtest-gw link set "sw0.$vlan" up
    ip -n fwtest-gw addr add "10.0.$vlan.1/24" dev "sw0.$vlan"
  done
}

show() {
  for ns in $(ip netns list | awk '{print $1}' | sort); do
    case "$ns" in fwtest-ns[0-9]*) ;; *) continue ;; esac
    echo "namespace $ns"
    ip -n "$ns" -o link show | grep fwc || true
    ip -n "$ns" -4 -o addr show | grep fwc || true
    ip -n "$ns" -6 -o addr show | sed 's/^/ipv6 /'
  done
  ip -n fwtest-gw neigh show | sed 's/^/gateway sees /'
}

case "${1:-}" in
  up) up ;;
  down) down ;;
  conflict-on) ip -n fwtest-gw addr add 10.0.30.5/24 dev sw0.30 ;;
  conflict-off) ip -n fwtest-gw addr del 10.0.30.5/24 dev sw0.30 ;;
  show) show ;;
  *) echo "usage: $0 up|down|conflict-on|conflict-off|show" >&2; exit 2 ;;
esac
