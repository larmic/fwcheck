package netns

import (
	"net"
	"strings"
	"testing"
)

func TestDefaultRoute(t *testing.T) {
	const header = "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n"
	tests := []struct {
		name    string
		routes  string
		want    string
		wantErr string
	}{
		{
			name: "one default route",
			routes: header +
				"eth0\t00000000\t0105000A\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" +
				"eth0\t0005000A\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0\n",
			want: "eth0",
		},
		{
			name: "the lowest metric wins",
			routes: header +
				"wlan0\t00000000\t0105000A\t0003\t0\t0\t600\t00000000\t0\t0\t0\n" +
				"eth0\t00000000\t0105000A\t0003\t0\t0\t100\t00000000\t0\t0\t0\n",
			want: "eth0",
		},
		{
			name: "a route that is down does not count",
			routes: header +
				"eth0\t00000000\t0105000A\t0002\t0\t0\t100\t00000000\t0\t0\t0\n" +
				"eth1\t00000000\t0105000A\t0003\t0\t0\t200\t00000000\t0\t0\t0\n",
			want: "eth1",
		},
		{
			name:    "no default route",
			routes:  header + "eth0\t0005000A\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0\n",
			wantErr: "no IPv4 default route",
		},
		{
			name:    "lines that cannot be read are skipped",
			routes:  header + "eth0\t00000000\t0105000A\tzz\t0\t0\t100\t00000000\n" + "short line\n",
			wantErr: "no IPv4 default route",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := defaultRoute(strings.NewReader(tt.routes))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("defaultRoute = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestHostOf(t *testing.T) {
	mac := net.HardwareAddr{0xb8, 0x27, 0xeb, 0x12, 0x34, 0x56}
	addrs := []net.Addr{
		&net.IPNet{IP: net.ParseIP("10.0.1.100"), Mask: net.CIDRMask(24, 32)},
		&net.IPNet{IP: net.ParseIP("fe80::1"), Mask: net.CIDRMask(64, 128)},
		&net.IPAddr{IP: net.ParseIP("10.0.1.101")}, // no prefix: not usable
	}
	h := hostOf("eth0", mac, addrs)
	if h.Parent != "eth0" || h.MAC.String() != mac.String() || len(h.Addrs) != 1 || h.Addrs[0].String() != "10.0.1.100/24" {
		t.Errorf("host = %+v, want eth0 with only its IPv4 address and prefix", h)
	}
}
