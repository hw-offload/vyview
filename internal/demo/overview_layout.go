package demo

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

// overviewCards lists every card in page order with its fixed [columns, rows] span.
var overviewCards = []struct {
	id   string
	span [2]int
}{
	{CardWANLink, [2]int{1, 1}}, {CardWANIdentity, [2]int{2, 1}}, {CardDHCPLease, [2]int{1, 1}},
	{CardDefaultRoute, [2]int{1, 1}}, {CardReachability, [2]int{1, 1}}, {CardWANLoad, [2]int{1, 1}},
	{CardSpeedTest, [2]int{2, 1}}, {CardErrorsDrops, [2]int{1, 1}}, {CardLANHosts, [2]int{1, 1}},
	{CardTopTalker, [2]int{2, 1}}, {CardOptics, [2]int{1, 1}}, {CardDNS, [2]int{1, 1}},
	{CardDHCPPools, [2]int{1, 1}}, {CardNTP, [2]int{1, 1}}, {CardDaemons, [2]int{1, 1}},
	{CardContainers, [2]int{1, 1}}, {CardFirewall, [2]int{1, 1}}, {CardFirewallDrops, [2]int{1, 1}},
	{CardConntrack, [2]int{1, 1}}, {CardOffload, [2]int{1, 1}}, {CardFirewallLogs, [2]int{2, 2}},
	{CardWireGuard, [2]int{1, 1}}, {CardRoutingPeers, [2]int{1, 1}}, {CardQoS, [2]int{1, 1}},
	{CardCPU, [2]int{1, 1}}, {CardMemory, [2]int{1, 1}}, {CardDisk, [2]int{1, 1}},
	{CardTemperature, [2]int{1, 1}}, {CardFans, [2]int{1, 1}}, {CardPower, [2]int{1, 1}},
	{CardUptime, [2]int{1, 1}},
}

// OverviewCardIDs returns every Overview card ID in page order.
func OverviewCardIDs() []string {
	out := make([]string, len(overviewCards))
	for i, c := range overviewCards {
		out[i] = c.id
	}
	return out
}

// OverviewCardSpan returns a card's fixed [columns, rows] span.
func OverviewCardSpan(id string) ([2]int, bool) {
	for _, c := range overviewCards {
		if c.id == id {
			return c.span, true
		}
	}
	return [2]int{}, false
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
	span, ok := OverviewCardSpan(id)
	if !ok {
		return [2]int{}, [2]int{}, errors.New("overview: unknown card")
	}
	if len(pos) != 2 || pos[0] < 0 || pos[1] < 0 || pos[0] >= OverviewGridMax || pos[1] >= OverviewGridMax {
		return [2]int{}, [2]int{}, fmt.Errorf("overview: %s needs a [column, row] from 0 to %d", id, OverviewGridMax-1)
	}
	return [2]int{pos[0], pos[1]}, span, nil
}
