package demo

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
)

// Overview card IDs name each card in a saved Overview layout
// (docs/architecture/storage-format.md §8.2). They are stored in users'
// settings.json records, so an ID never changes once released.
const (
	CardWANLink       = "wan-link"
	CardWANIdentity   = "wan-identity"
	CardDHCPLease     = "dhcp-lease"
	CardDefaultRoute  = "default-route"
	CardReachability  = "reachability"
	CardWANLoad       = "wan-load"
	CardSpeedTest     = "speed-test"
	CardErrorsDrops   = "errors-drops"
	CardLANHosts      = "lan-hosts"
	CardTopTalker     = "top-talker"
	CardOptics        = "optics"
	CardDNS           = "dns"
	CardDHCPPools     = "dhcp-pools"
	CardNTP           = "ntp"
	CardDaemons       = "daemons"
	CardContainers    = "containers"
	CardFirewall      = "firewall"
	CardFirewallDrops = "firewall-drops"
	CardConntrack     = "conntrack"
	CardOffload       = "offload"
	CardFirewallLogs  = "firewall-logs"
	CardWireGuard     = "wireguard"
	CardRoutingPeers  = "routing-peers"
	CardQoS           = "qos"
	CardCPU           = "cpu"
	CardMemory        = "memory"
	CardDisk          = "disk"
	CardTemperature   = "temperature"
	CardFans          = "fans"
	CardPower         = "power"
	CardUptime        = "uptime"
)

// Overview grid bounds, in boxes.
const (
	OverviewGridMin = 5
	OverviewGridMax = 10
)

// overviewCard is one catalogue entry. Health cards are shown as router
// health above the grid and never placed on it. Optional cards depend on a
// feature being configured; the stack says so when they have no reading.
// page is the card's deep dive (a card that opens one host or interface names
// the page that lists them); covers lists other pages whose numbers the card
// already shows, so they need no card of their own.
type overviewCard struct {
	id, title, icon, cluster string
	span                     [2]int
	health, optional         bool
	page                     string
	covers                   []string
}

// overviewCards lists every card in page order.
var overviewCards = []overviewCard{
	{CardWANLink, "WAN link", "icon-internet", ClusterWAN, [2]int{1, 1}, false, false, "/internet", nil},
	{CardWANIdentity, "WAN identity", "icon-internet", ClusterWAN, [2]int{2, 1}, false, false, "/internet", nil},
	{CardDHCPLease, "DHCP lease", "icon-clock", ClusterWAN, [2]int{1, 1}, false, true, "/interfaces", nil},
	{CardDefaultRoute, "Default route", "icon-routing", ClusterWAN, [2]int{1, 1}, false, false, "/routing", nil},
	{CardReachability, "Reachability", "icon-diagnostics", ClusterWAN, [2]int{1, 1}, false, false, "/diagnostics", nil},
	{CardWANLoad, "WAN load", "icon-bandwidth", ClusterWAN, [2]int{1, 1}, false, false, "/internet", nil},
	{CardSpeedTest, "Speed test", "icon-history", ClusterWAN, [2]int{2, 1}, false, true, "/internet", nil},
	{CardErrorsDrops, "Errors & drops", "icon-counters", ClusterLAN, [2]int{1, 1}, false, false, "/interfaces", nil},
	{CardLANHosts, "LAN hosts", "icon-topology", ClusterLAN, [2]int{1, 1}, false, false, "/clients", nil},
	{CardTopTalker, "Top talker", "icon-clients", ClusterLAN, [2]int{2, 1}, false, false, "/clients", nil},
	{CardOptics, "Optics", "icon-link", ClusterLAN, [2]int{1, 1}, false, true, "/interfaces", nil},
	{CardDNS, "DNS", "icon-tree", ClusterServices, [2]int{1, 1}, false, false, "/diagnostics", nil},
	{CardDHCPPools, "DHCP pools", "icon-records", ClusterServices, [2]int{1, 1}, false, true, "/services", nil},
	{CardNTP, "NTP", "icon-clock", ClusterServices, [2]int{1, 1}, false, false, "/services", nil},
	{CardDaemons, "Daemons", "icon-services", ClusterServices, [2]int{1, 1}, false, false, "/services", nil},
	{CardContainers, "Containers", "icon-container", ClusterServices, [2]int{1, 1}, false, true, ContainersPath, nil},
	{CardFirewall, "Firewall", "icon-firewall", ClusterSecurity, [2]int{1, 1}, false, false, "/firewall", []string{"/nat"}},
	{CardFirewallDrops, "Firewall drops", "icon-shield", ClusterSecurity, [2]int{1, 1}, false, false, "/firewall", nil},
	{CardConntrack, "Conntrack", "icon-connections", ClusterSecurity, [2]int{1, 1}, false, false, "/conntrack", nil},
	{CardOffload, "Offload", "icon-acceleration", ClusterSecurity, [2]int{1, 1}, false, false, "/dataplane", nil},
	{CardFirewallLogs, "Firewall logs", "icon-logs", ClusterSecurity, [2]int{2, 2}, false, false, "/logs", nil},
	{CardWireGuard, "WireGuard", "icon-vpn", ClusterTunnels, [2]int{1, 1}, false, true, "/vpn/wireguard", nil},
	{CardRoutingPeers, "Routing peers", "icon-routing", ClusterTunnels, [2]int{1, 1}, false, true, "/routing", nil},
	{CardQoS, "QoS", "icon-qos", ClusterTunnels, [2]int{1, 1}, false, true, "/qos", nil},
	{CardCPU, "CPU", "icon-resources", ClusterSystem, [2]int{1, 1}, true, false, "/system", nil},
	{CardMemory, "Memory", "icon-resources", ClusterSystem, [2]int{1, 1}, false, false, "/system", nil},
	{CardDisk, "Disk", "icon-storage", ClusterSystem, [2]int{1, 1}, false, false, "/system", nil},
	{CardTemperature, "Temperature", "icon-system", ClusterSystem, [2]int{1, 1}, true, false, "/system", nil},
	{CardFans, "Fans", "icon-system", ClusterSystem, [2]int{1, 1}, true, false, "/system", nil},
	{CardPower, "Power", "icon-plug", ClusterSystem, [2]int{1, 1}, true, false, "/system", nil},
	{CardUptime, "Uptime", "icon-history", ClusterSystem, [2]int{1, 1}, false, false, "/system", nil},
}

func overviewCardEntry(id string) (overviewCard, bool) {
	for _, c := range overviewCards {
		if c.id == id {
			return c, true
		}
	}
	return overviewCard{}, false
}

// OverviewCardIDs returns every Overview card ID in page order.
func OverviewCardIDs() []string {
	out := make([]string, len(overviewCards))
	for i, c := range overviewCards {
		out[i] = c.id
	}
	return out
}

// noOverviewCard lists the pages that deliberately have no Overview card,
// each with the reason. A page needs its own card when it has its own
// measured value with a breach rule.
var noOverviewCard = map[string]string{
	"/topology": "a structure view; its counts are the LAN hosts and Routing peers cards",
}

// OverviewCardPage returns the deep-dive page of a card, or "".
func OverviewCardPage(id string) string {
	c, _ := overviewCardEntry(id)
	return c.page
}

// OverviewCardsFor lists the cards whose deep dive is page or that cover it.
func OverviewCardsFor(page string) []string {
	var out []string
	for _, c := range overviewCards {
		if c.page == page || slices.Contains(c.covers, page) {
			out = append(out, c.id)
		}
	}
	return out
}

// OverviewCardSpan returns a card's fixed [columns, rows] span.
func OverviewCardSpan(id string) ([2]int, bool) {
	c, ok := overviewCardEntry(id)
	return c.span, ok
}

// OverviewLayout is one user's saved Overview grid. Cards and Parked map a
// card ID to its zero-based [column, row].
type OverviewLayout struct {
	Cols   int               `json:"cols"`
	Rows   int               `json:"rows"`
	Dock   string            `json:"dock"`
	Cards  map[string][2]int `json:"cards"`
	Parked map[string][2]int `json:"parked"`
}

// ParseOverviewLayout decodes and validates a stored or submitted layout;
// nothing partly valid is returned.
func ParseOverviewLayout(raw []byte) (OverviewLayout, error) {
	var in struct {
		Cols   *int             `json:"cols"`
		Rows   *int             `json:"rows"`
		Dock   string           `json:"dock"`
		Cards  map[string][]int `json:"cards"`
		Parked map[string][]int `json:"parked"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return OverviewLayout{}, errors.New("overview: not a layout object")
	}
	if dec.Decode(new(any)) != io.EOF {
		return OverviewLayout{}, errors.New("overview: trailing data")
	}
	if in.Cols == nil || in.Rows == nil || in.Cards == nil || in.Parked == nil {
		return OverviewLayout{}, errors.New("overview: cols, rows, dock, cards and parked are required")
	}
	l := OverviewLayout{Cols: *in.Cols, Rows: *in.Rows, Dock: in.Dock, Cards: map[string][2]int{}, Parked: map[string][2]int{}}
	if l.Cols < OverviewGridMin || l.Cols > OverviewGridMax || l.Rows < OverviewGridMin || l.Rows > OverviewGridMax {
		return OverviewLayout{}, fmt.Errorf("overview: cols and rows must be %d to %d", OverviewGridMin, OverviewGridMax)
	}
	if l.Dock != "side" && l.Dock != "bottom" {
		return OverviewLayout{}, errors.New("overview: dock must be side or bottom")
	}
	used := map[[2]int]bool{}
	for id, pos := range in.Cards {
		at, span, err := cardPos(id, pos)
		if err != nil {
			return OverviewLayout{}, err
		}
		if at[0]+span[0] > l.Cols || at[1]+span[1] > l.Rows {
			return OverviewLayout{}, fmt.Errorf("overview: %s does not fit the grid", id)
		}
		for x := range span[0] {
			for y := range span[1] {
				cell := [2]int{at[0] + x, at[1] + y}
				if used[cell] {
					return OverviewLayout{}, fmt.Errorf("overview: %s overlaps another card", id)
				}
				used[cell] = true
			}
		}
		l.Cards[id] = at
	}
	for id, pos := range in.Parked {
		at, _, err := cardPos(id, pos)
		if err != nil {
			return OverviewLayout{}, err
		}
		if _, placed := l.Cards[id]; placed {
			return OverviewLayout{}, fmt.Errorf("overview: %s is both placed and parked", id)
		}
		l.Parked[id] = at
	}
	return l, nil
}

// cardPos checks one [column, row] entry against the catalogue and the largest grid.
func cardPos(id string, pos []int) ([2]int, [2]int, error) {
	c, ok := overviewCardEntry(id)
	if !ok {
		return [2]int{}, [2]int{}, errors.New("overview: unknown card")
	}
	if c.health {
		return [2]int{}, [2]int{}, fmt.Errorf("overview: %s is a router health card, not a grid card", id)
	}
	span := c.span
	if len(pos) != 2 || pos[0] < 0 || pos[1] < 0 || pos[0] >= OverviewGridMax || pos[1] >= OverviewGridMax {
		return [2]int{}, [2]int{}, fmt.Errorf("overview: %s needs a [column, row] from 0 to %d", id, OverviewGridMax-1)
	}
	return [2]int{pos[0], pos[1]}, span, nil
}
