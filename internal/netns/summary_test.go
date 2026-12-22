package netns

import (
	"bytes"
	"strings"
	"testing"
)

func summary(t *testing.T, change func(*Input)) string {
	t.Helper()
	s, problems := Build(input(change))
	if problems != nil {
		t.Fatalf("problems: %v", problems)
	}
	var b bytes.Buffer
	if err := WriteSummary(&b, s, source, "eth0 has 10.0.1.100/24 in it"); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestWriteSummaryAutoScale(t *testing.T) {
	const once = "UniFi may grow these subnets (auto scale, on by default): run fwcheck netns again when one changes."
	autoScale := func(names ...string) func(*Input) {
		return func(in *Input) {
			for i, n := range in.Snapshot.Networks {
				for _, name := range names {
					if n.Name == name {
						cfg := *n.IPv4
						cfg.AutoScaleEnabled = true
						in.Snapshot.Networks[i].IPv4 = &cfg
					}
				}
			}
		}
	}
	tests := []struct {
		name       string
		change     func(*Input)
		wantPerNet int
		wantOnce   bool
	}{
		{name: "every network: said once", change: autoScale("Management", "Home", "Smart Home"), wantOnce: true},
		{name: "some networks: said per network", change: autoScale("Home"), wantPerNet: 1},
		{name: "no network: not said", change: autoScale()},
		{
			name: "a single network: said for it",
			change: func(in *Input) {
				autoScale("Management")(in)
				in.Networks = in.Networks[1:2] // Management only
			},
			wantPerNet: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := summary(t, tt.change)
			if n := strings.Count(got, autoScaleNote); n != tt.wantPerNet {
				t.Errorf("note per network %d times, want %d:\n%s", n, tt.wantPerNet, got)
			}
			if strings.Contains(got, once) != tt.wantOnce {
				t.Errorf("summary line present = %v, want %v:\n%s", !tt.wantOnce, tt.wantOnce, got)
			}
		})
	}
}
