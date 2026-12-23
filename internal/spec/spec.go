// Package spec is the desired state of the firewall: which traffic is expected to be
// allowed or blocked. It is what fwcheck.yaml contains and knows nothing about files or the network.
package spec

// Special names in From and To besides network and device names.
const (
	ZonePrefix = "zone:"    // ZonePrefix + zone name refers to all networks of a zone
	Gateway    = "gateway"  // the UniFi gateway itself
	Internet   = "internet" // anything outside the site
)

// DefaultPorts are tested where an expectation names no ports.
var DefaultPorts = []string{"tcp/22", "tcp/80", "tcp/443", "tcp/random"}

// Spec is the desired state.
type Spec struct {
	Header    []string // comment lines at the top of the file
	Ports     []string
	Networks  []Network
	Devices   []Device
	Expect    []Expectation
	NotTested []string // policies the checker cannot test, kept as comments for the review
	Notes     []string // further hints for the review
}

// Network is a network (VLAN) and the zone it belongs to.
type Network struct {
	Name string
	VLAN int
	Zone string
	IPv6 bool // UniFi gives it IPv6: tested over IPv6 as well
	Line int  // line in the file it was read from, 0 if not read from a file
}

// Device is a named device; its addresses are resolved via the UniFi client list at run time.
type Device struct {
	Name      string
	Addresses []string
	Comment   string
	Line      int
}

// Expectation is one testable statement: traffic From → To on Ports is allowed or not.
// The most specific expectation wins: device before network before zone, with ports before without.
type Expectation struct {
	Group   string // heading of the block the expectation belongs to, e.g. "from zone IoT"
	From    []string
	To      []string
	Ports   []string
	Allow   bool
	IP      int    // 4 or 6: the line is about that IP version only; 0: both
	Why     string // the description of the UniFi policy the line comes from; empty if it has none
	Comment string
	Line    int
}

// IP versions of Expectation.IP.
const (
	IPv4 = 4
	IPv6 = 6
)

// Zone returns the name that refers to all networks of zone.
func Zone(zone string) string { return ZonePrefix + zone }
