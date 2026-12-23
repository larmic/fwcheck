package netns

import (
	"fmt"
	"io"
	"strings"
)

// Files the script installs.
const (
	ScriptFile = "install-netns.sh"
	NetnsBin   = "/usr/local/sbin/fwcheck-netns"
	UnitFile   = "/etc/systemd/system/fwcheck-netns.service"
	NMConfFile = "/etc/NetworkManager/conf.d/fwcheck.conf"
)

// Source names what a script was written from, for its header.
type Source struct {
	Version  string // of fwcheck
	Snapshot string // directory
	Spec     string // desired state file
}

// WriteScript writes install-netns.sh: a POSIX shell script, meant to be read before it runs,
// that installs fwcheck-netns, its systemd unit and (with NetworkManager) a setting that keeps
// NetworkManager away from the test interfaces, starts the namespaces and checks that every
// namespace sees its gateway.
// "sh install-netns.sh remove" undoes it.
func WriteScript(w io.Writer, s *Setup, src Source) error {
	data := networkData(s)
	r := strings.NewReplacer(
		"@VERSION@", src.Version,
		"@SNAPSHOT@", oneLine(src.Snapshot),
		"@SPEC@", oneLine(src.Spec),
		"@PARENT@", s.Parent,
		"@NATIVE@", oneLine(s.Native),
		"@NATIVE_VLAN@", fmt.Sprint(s.NativeVLAN),
		"@NATIVE_SUBNET@", s.NativeSubnet.String(),
		"@NATIVE_GATEWAY@", s.NativeGateway.String(),
		"@TABLE@", table(s),
		"@NETWORKS@", data,
		"@NETNS_BIN@", NetnsBin,
		"@UNIT_FILE@", UnitFile,
		"@NM_CONF@", NMConfFile,
		"@PREFIX@", s.Prefix,
		"@FWCHECK_NETNS@", inner(s, src, data),
	)
	_, err := io.WriteString(w, r.Replace(installScript))
	if err != nil {
		return fmt.Errorf("write %s: %w", ScriptFile, err)
	}
	return nil
}

// inner is fwcheck-netns with its placeholders filled; the outer script writes it as it is.
func inner(s *Setup, src Source, data string) string {
	return strings.NewReplacer(
		"@VERSION@", src.Version,
		"@PARENT@", s.Parent,
		"@PREFIX@", s.Prefix,
		"@NETWORKS@", data,
	).Replace(fwcheckNetns)
}

// networkData is one line per namespace, read by the scripts: VLAN, kind, address, gateway, MAC,
// ipv6 or ipv4, and the network's name as the rest of the line.
func networkData(s *Setup) string {
	var b strings.Builder
	for _, n := range s.Namespaces {
		kind := "tagged"
		if n.Native {
			kind = "native"
		}
		fmt.Fprintf(&b, "%-4d %-6s %-18s %-15s %s %s %s\n", n.VLAN, kind, n.Addr, n.Gateway, n.MAC, family(n), oneLine(n.Network))
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func family(n Namespace) string {
	if n.IPv6 {
		return "ipv6"
	}
	return "ipv4"
}

// table is the overview at the top of the script, as comment lines.
func table(s *Setup) string {
	var b strings.Builder
	fmt.Fprintf(&b, "#   %-4s  %-16s  %-18s  %-15s  %-17s  %s\n", "VLAN", "network", "address", "gateway", "MAC", "IPv6")
	for _, n := range s.Namespaces {
		name := oneLine(n.Network)
		if n.Native {
			name += " *"
		}
		ipv6 := "-"
		if n.IPv6 {
			ipv6 = "SLAAC"
		}
		fmt.Fprintf(&b, "#   %-4d  %-16s  %-18s  %-15s  %-17s  %s\n", n.VLAN, name, n.Addr, n.Gateway, n.MAC, ipv6)
	}
	fmt.Fprintf(&b, "#   * untagged on %s (the network it is in): a macvlan, all others are VLAN interfaces", s.Parent)
	for _, l := range s.Left {
		fmt.Fprintf(&b, "\n#   not joined: VLAN %d %s: %s", l.VLAN, oneLine(l.Network), l.Why)
	}
	return b.String()
}

// oneLine keeps a name from breaking out of a comment or a data line.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
}

// installScript is the outer script. Its data comes in quoted here-documents only, so no name
// of a network is ever expanded or run by the shell.
const installScript = `#!/bin/sh
# install-netns.sh: sets up the network namespaces fwcheck run tests from.
# Written by fwcheck netns @VERSION@ from @SNAPSHOT@ and @SPEC@.
#
# Review it before you run it: it changes the network setup of this machine.
#
#   sudo sh install-netns.sh          install, start the namespaces and check them
#   sudo sh install-netns.sh remove   undo everything it installed
#
# What it does:
#   1. checks it runs on the machine it was made for: @PARENT@ in @NATIVE@ (@NATIVE_SUBNET@),
#      and that arping is installed (to check addresses for conflicts and the gateways)
#   2. writes @NETNS_BIN@: creates one namespace per network (table below)
#   3. writes @NM_CONF@ and reloads NetworkManager, if it runs:
#      NetworkManager leaves the test interfaces fwc* alone
#   4. writes and enables @UNIT_FILE@: the namespaces now and at every boot
#   5. checks every namespace sees its gateway (arping: the VLAN arrives, whatever the firewall allows)
#
# The namespaces, one per network of @SPEC@:
@TABLE@
#
# fwcheck itself never changes this machine; to change the setup, run fwcheck netns again
# and run the new install-netns.sh.
set -eu

PARENT=@PARENT@
PREFIX=@PREFIX@
# @NATIVE@ (VLAN @NATIVE_VLAN@): the network @PARENT@ is in, untagged
NATIVE_SUBNET=@NATIVE_SUBNET@
NATIVE_GATEWAY=@NATIVE_GATEWAY@

die() { echo "install-netns.sh: $*" >&2; exit 1; }

nm_running() { command -v systemctl >/dev/null && systemctl is-active --quiet NetworkManager; }

remove() {
  systemctl disable --now fwcheck-netns.service 2>/dev/null || true   # stopping runs fwcheck-netns down
  if [ -x @NETNS_BIN@ ]; then @NETNS_BIN@ down; fi
  rm -f @NETNS_BIN@ @UNIT_FILE@ @NM_CONF@
  systemctl daemon-reload
  if nm_running; then systemctl reload NetworkManager; fi
  echo "removed the namespaces, @NETNS_BIN@, @UNIT_FILE@ and @NM_CONF@"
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
cat >@NETNS_BIN@.tmp <<'FWCHECK_NETNS'
@FWCHECK_NETNS@
FWCHECK_NETNS
chmod 0755 @NETNS_BIN@.tmp
mv @NETNS_BIN@.tmp @NETNS_BIN@

# 3. NetworkManager, only if it runs
if nm_running; then
  mkdir -p /etc/NetworkManager/conf.d
  cat >@NM_CONF@ <<'NM_CONF'
# @NM_CONF@: written by install-netns.sh (fwcheck netns)
# NetworkManager leaves the test interfaces of fwcheck alone.
[keyfile]
unmanaged-devices=interface-name:fwc*
NM_CONF
  systemctl reload NetworkManager
fi

# 4. the systemd unit: the namespaces now and at every boot
cat >@UNIT_FILE@ <<'UNIT'
# @UNIT_FILE@: written by install-netns.sh (fwcheck netns)
[Unit]
Description=Network namespaces for fwcheck
Wants=network-online.target
After=network-online.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=@NETNS_BIN@ up
ExecStop=@NETNS_BIN@ down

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
@NETWORKS@
NETWORKS
if [ "$status" -ne 0 ]; then
  die "not every namespace works yet, see above. A VLAN that is not tagged on the switch port fails like this."
fi
echo "Done. Name the test clients in UniFi once, see the output of fwcheck netns."
`

// fwcheckNetns is the script install-netns.sh installs as /usr/local/sbin/fwcheck-netns.
const fwcheckNetns = `#!/bin/sh
# fwcheck-netns: one network namespace per VLAN for fwcheck run.
# Written by install-netns.sh (fwcheck netns @VERSION@): to change it, run fwcheck netns again.
# Usage: fwcheck-netns up | down     (as root)
set -eu

PARENT=@PARENT@
PREFIX=@PREFIX@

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
@NETWORKS@
NETWORKS
  return "$failed"
}

case "${1:-}" in
  up) up ;;
  down) down ;;
  *) echo "usage: $0 up|down" >&2; exit 2 ;;
esac`
