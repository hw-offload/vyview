package demo

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
)

type Point struct {
	Label string
	RX    int
	TX    int
}

type Link struct {
	Name, Description, State, Speed, RX, TX string
	Address, SL, Parent, Fault              string
}

type KPI struct {
	Name, Value, Detail, Status string
}

type Talker struct {
	Name, Address, Received, Sent string
	ID, Flows                     string
}

type Event struct {
	At                                                       time.Time
	ID, Kind, Description, Severity, Status, Object, Related string
}

func (e Event) Time() string     { return EvidenceTime(e.At) }
func (e Event) DateTime() string { return e.At.UTC().Format(time.RFC3339) }

func EvidenceTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02 15:04:05 UTC")
}

// RecentEvents orders both the Overview and Log timeline; source IDs break timestamp ties.
func RecentEvents(events []Event, limit int) []Event {
	sort.Slice(events, func(i, j int) bool {
		if events[i].At.Equal(events[j].At) {
			return events[i].ID < events[j].ID
		}
		return events[i].At.After(events[j].At)
	})
	return events[:min(limit, len(events))]
}

type VerdictReason struct {
	Text, Object, Path, Observed string
}

type Verdict struct {
	State, Status, Detail string
	Reasons               []VerdictReason
}

type Overview struct {
	PromptHost                                          string
	Scenario, RangeID, RangeLabel                       string
	Alert                                               string
	Version, Kernel, Uptime, Refreshed, ConfigState, HA string
	ConfigDetail                                        string
	Verdict                                             Verdict
	FirewallCount                                       string
	FirewallCountAvailable, FirewallCountUnavailable    bool
	FirewallPending                                     bool
	WANRX, WANTX, CheckState                            string
	WANChecks                                           []KPI
	HostSummary, HostSource, EventsEmpty                string
	RootDetails                                         map[string]string
	WANName                                             string
	WANState, WANAddress                                string
	WANPrefix, WANGateway                               string
	WANLatency, WANLoss, WANLease                       string
	Links                                               []Link
	Clusters                                            []VitalGroup
	Health                                              []Vital // CPU, temperature, fans and power: grid cards that always state their health
	Ports                                               []PhysicalPort
	Talkers                                             []Talker
	Events                                              []Event
	Points                                              []Point
	HasThroughput                                       bool
	Ranges                                              []RangeOption
	RXPath, TXPath                                      string
	PeakRX, PeakTX                                      int
	ChartUnit                                           string
	ChartMax                                            int
	AxisLabels                                          [5]string
}

type RangeOption struct {
	ID, Label string
	Selected  bool
	Href      string
}

type OverviewView struct {
	Overview
	Shell         Shell
	EvidenceLinks map[string]string
	Attention     []AttentionItem
	Grid          OverviewGrid
	// VerdictHref is where the verdict card leads: the evidence of its first
	// reason, otherwise Health & Alerts.
	VerdictHref string
	// GridStore is "server" when the signed-in user's layout is saved in
	// settings.json, otherwise "local" (kept in this browser).
	GridStore string
}

// Overview cluster IDs, in the order the page shows them.
const (
	ClusterWAN      = "wan"
	ClusterLAN      = "lan"
	ClusterServices = "services"
	ClusterSecurity = "security"
	ClusterTunnels  = "tunnels"
	ClusterSystem   = "system"
)

// Overview grid groups that are not vital clusters: the router health cards and
// one card per physical port. They come first in the default grid and the card
// stack (docs/ui/pages/01-overview.md §6).
const (
	ClusterHealth = "health"
	ClusterPorts  = "ports"
)

var clusterTitles = map[string]string{
	ClusterWAN: "WAN & internet", ClusterLAN: "Interfaces & LAN", ClusterServices: "Network services",
	ClusterSecurity: "Security & firewall", ClusterTunnels: "Tunnels & routing", ClusterSystem: "System & hardware",
	ClusterHealth: "Router health", ClusterPorts: "Ports",
}

var clusterOrder = []string{ClusterWAN, ClusterLAN, ClusterServices, ClusterSecurity, ClusterTunnels, ClusterSystem}

// VitalGroup is one Overview cluster of vital cards.
type VitalGroup struct {
	ID, Title string
	Vitals    []Vital
}

// Attention counts cards whose reading crossed a warning or critical threshold.
func (g VitalGroup) Attention() int {
	n := 0
	for _, v := range g.Vitals {
		if v.Status == "warning" || v.Status == "critical" {
			n++
		}
	}
	return n
}

// Vital is one Overview card: a measured reading and the view that explains it.
// Path names the deep dive and Fallback replaces it when Path is hidden; Link, an
// Overview evidence key such as "host:<id>", overrides both. Href is set by the server.
// ID names the card in saved Overview layouts; see overview_layout.go.
type Vital struct {
	ID                                 string
	Title, Icon, Value, Detail, Status string
	Path, Fallback, Link, Href         string
}

// Clusters groups cards by cluster ID in page order, dropping empty clusters.
func Clusters(cards map[string][]Vital) []VitalGroup {
	var out []VitalGroup
	for _, id := range clusterOrder {
		if len(cards[id]) > 0 {
			out = append(out, VitalGroup{ID: id, Title: clusterTitles[id], Vitals: cards[id]})
		}
	}
	return out
}

// FirewallLogVital is the 24 h kernel-firewall line count; there is no card when
// the count is unavailable, rather than a zero.
func FirewallLogVital(o Overview) (Vital, bool) {
	v := Vital{ID: CardFirewallLogs, Title: "Firewall logs", Icon: "icon-logs", Link: "/logs-firewall"}
	switch {
	case o.FirewallCountAvailable:
		v.Value, v.Detail, v.Status = o.FirewallCount, "packet log lines · last 24\u00a0h", "ok"
	case o.FirewallPending:
		v.Value, v.Detail, v.Status = "Counting…", "last 24\u00a0h of kernel-firewall lines", "unknown"
	default:
		return Vital{}, false
	}
	return v, true
}

// resolveVitalLinks returns a copy of groups with every card's Href set. A card
// whose page is hidden and has no fallback keeps its reading but loses its link.
func resolveVitalLinks(groups []VitalGroup, hidden map[string]bool, link func(string, ...string) string, evidence map[string]string) []VitalGroup {
	out := make([]VitalGroup, len(groups))
	for i, g := range groups {
		out[i] = g
		out[i].Vitals = append([]Vital(nil), g.Vitals...)
		for j := range out[i].Vitals {
			v := &out[i].Vitals[j]
			switch {
			case v.Link != "":
				v.Href = evidence[v.Link]
			case v.Path == "":
			case !hidden[vitalPath(v.Path)]:
				v.Href = vitalLink(link, v.Path)
			case v.Fallback != "" && !hidden[vitalPath(v.Fallback)]:
				v.Href = vitalLink(link, v.Fallback)
			}
		}
	}
	return out
}

func vitalPath(p string) string {
	path, _, _ := strings.Cut(p, "?")
	return path
}

// vitalLink keeps a card's own query, such as a tab, next to the view state link adds.
func vitalLink(link func(string, ...string) string, p string) string {
	path, raw, _ := strings.Cut(p, "?")
	q, _ := url.ParseQuery(raw)
	var pairs []string
	for _, k := range slices.Sorted(maps.Keys(q)) {
		pairs = append(pairs, k, q.Get(k))
	}
	return link(path, pairs...)
}

func TimelineRecords(events []Event) []Record {
	records := make([]Record, 0, len(events))
	for _, e := range events {
		records = append(records, Record{ID: e.ID, Name: e.Kind, Status: e.Severity, Detail: e.Description, Related: e.Related, Values: []string{e.Time(), e.Object, e.Description}})
	}
	return records
}

// ChartPathWithMax builds an SVG polyline path scaled to ceiling inside the overview chart viewBox.
func ChartPathWithMax(points []Point, rx bool, ceiling int) string {
	if len(points) < 2 {
		return ""
	}
	if ceiling <= 0 {
		ceiling = 1
	}
	values := make([]int, len(points))
	for i, point := range points {
		values[i] = point.TX
		if rx {
			values[i] = point.RX
		}
	}
	return mirroredPath(values, ceiling, !rx)
}

func pathForValues(values []int, ceiling int) string {
	var path strings.Builder
	for i, value := range values {
		x := 40 + float64(i)*720/float64(len(values)-1)
		y := 200 - float64(value)*180/float64(ceiling)
		if i == 0 {
			fmt.Fprintf(&path, "M %.1f %.1f", x, y)
		} else {
			fmt.Fprintf(&path, " L %.1f %.1f", x, y)
		}
	}
	return path.String()
}
