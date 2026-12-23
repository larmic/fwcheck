#!/bin/sh
# Sets up the network namespaces TestLinuxSystem runs against: two "VLANs" (fwtest-vlan10,
# fwtest-vlan30) connected through a router namespace whose nftables rules play the UniFi
# gateway. Needs root, iproute2 and nftables; used by `make integration` in a container.
set -eu

ip netns add fwtest-vlan10
ip netns add fwtest-vlan30
ip netns add fwtest-router
ip link add v10 netns fwtest-vlan10 type veth peer name r10 netns fwtest-router
ip link add v30 netns fwtest-vlan30 type veth peer name r30 netns fwtest-router
ip -n fwtest-vlan10 addr add 10.10.0.2/24 dev v10
ip -n fwtest-vlan30 addr add 10.30.0.2/24 dev v30
ip -n fwtest-router addr add 10.10.0.1/24 dev r10
ip -n fwtest-router addr add 10.30.0.1/24 dev r30
for ns in fwtest-vlan10 fwtest-vlan30 fwtest-router; do ip -n "$ns" link set lo up; done
ip -n fwtest-vlan10 link set v10 up
ip -n fwtest-vlan30 link set v30 up
ip -n fwtest-router link set r10 up
ip -n fwtest-router link set r30 up
ip -n fwtest-vlan10 route add default via 10.10.0.1
ip -n fwtest-vlan30 route add default via 10.30.0.1
ip netns exec fwtest-router sysctl -q -w net.ipv4.ip_forward=1
# IPv6 as well; static and without duplicate address detection, so it is usable at once. A
# container may start new namespaces with IPv6 off.
for ns in fwtest-vlan10 fwtest-vlan30 fwtest-router; do
  ip netns exec "$ns" sysctl -q -w net.ipv6.conf.all.disable_ipv6=0 net.ipv6.conf.default.disable_ipv6=0
done
ip -n fwtest-vlan10 addr add 2001:db8:10::2/64 dev v10 nodad
ip -n fwtest-vlan30 addr add 2001:db8:30::2/64 dev v30 nodad
ip -n fwtest-router addr add 2001:db8:10::1/64 dev r10 nodad
ip -n fwtest-router addr add 2001:db8:30::1/64 dev r30 nodad
ip -n fwtest-vlan10 -6 route add default via 2001:db8:10::1
ip -n fwtest-vlan30 -6 route add default via 2001:db8:30::1
ip netns exec fwtest-router sysctl -q -w net.ipv6.conf.all.forwarding=1
ip netns exec fwtest-router nft -f - <<'NFT'
table inet fw {
  chain forward {
    type filter hook forward priority 0; policy accept;
    tcp dport 443 reject with tcp reset
    tcp dport 22 drop
    udp dport 5354 drop
    meta nfproto ipv6 tcp dport 8081 drop
  }
}
NFT
