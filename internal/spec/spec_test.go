package spec

import "testing"

func TestZone(t *testing.T) {
	if got := Zone("IoT"); got != "zone:IoT" {
		t.Errorf("Zone(IoT) = %q", got)
	}
}
