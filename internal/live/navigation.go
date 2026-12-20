package live

import "github.com/hw-offload/vyview/internal/demo"

// These sections are also used by the collapsed rail before a page is opened.
// Page builders copy them before attaching readings to keep browsing collector-free.
var (
	configSections = []demo.Section{
		{ID: "tree", Title: "Tree", Columns: []string{"Value"}},
		{ID: "set", Title: "Set commands", Columns: []string{"Command"}},
		{ID: "diff", Title: "Diff", Columns: []string{"Before", "After"}},
		{ID: "history", Title: "History", Columns: []string{"Timestamp", "User", "Source", "Comment"}},
	}
	logSections = []demo.Section{
		{ID: "journal", Title: "Journal", Root: true, Columns: []string{"Timestamp", "Unit", "Message"}},
		{ID: "events", Title: "Timeline", Columns: []string{"Timestamp", "Category", "Detail"}},
	}
	hostSections = []demo.Section{
		{ID: "talkers", Title: "Top talkers", Columns: []string{"Address", "Interface", "Flows", "Received", "Sent", "Offload"}},
		{ID: "map", Title: "Host map"},
		{ID: "neighbors", Title: "Neighbors & clients", Columns: []string{"Hostname", "Interface", "MAC", "Identity", "Family"}},
	}
	probeSections = []demo.Section{
		{ID: "chain", Title: "Connectivity chain", Columns: []string{"Target / Check", "Reading", "Detail"}},
		{ID: "targets", Title: "Probe targets", Columns: []string{"Target", "Method", "Avg RTT", "Min / Max", "Loss", "Probe detail"}},
		{ID: "history", Title: "Probe history", Columns: []string{"Time (UTC)", "Summary"}},
	}
	routingSections = []demo.Section{
		{ID: "routes", Title: "RIB / FIB", Columns: []string{"Next hop", "Protocol", "Interface", "VRF"}},
		{ID: "neighbors", Title: "Neighbors", Columns: []string{"Protocol", "ASN / Info", "Prefixes / Uptime"}},
	}
	serviceSections = []demo.Section{
		{ID: "status", Title: "Daemons & NTP", Columns: []string{"Reading", "Detail"}},
		{ID: "dhcp", Title: "DHCP pools", Columns: []string{"Subnet", "Leases", "Utilization"}},
		{ID: "containers", Title: "Containers", Columns: []string{"Image", "State", "Network", "Source"}},
		{ID: "ha", Title: "IPsec & VRRP", Columns: []string{"Type", "Interface / Peer", "Detail"}},
		{ID: "dns", Title: "Local DNS", Columns: []string{"Addresses", "Aliases"}},
	}
	bandwidthHeader = demo.Section{ID: "bandwidth", Title: "Bandwidth", Columns: []string{"Download", "Upload", "Ping", "Jitter", "Last test", "Next test", "Run", "History"}}
)

func wanSections(probes []demo.Section, hasWAN bool) []demo.Section {
	sections := append([]demo.Section{{ID: "vitals", Title: "Vitals", Root: true}, bandwidthHeader}, probes...)
	if hasWAN {
		sections = append(sections, demo.Section{ID: "link", Title: "WAN link", Columns: []string{"RX", "TX"}})
	}
	return sections
}
