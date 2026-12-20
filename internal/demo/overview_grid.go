package demo

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
)

// Default Overview grid (docs/ui/pages/01-overview.md §6).
const (
	overviewDefaultCols = 6
	overviewDefaultRows = 8
	overviewDefaultDock = "side"
)

// OverviewGrid is one user's vital card grid as the page renders it.
type OverviewGrid struct {
	Cols, Rows int
	Dock       string
	Saved      bool       // a stored layout rather than the default
	Cards      []GridCard // placed cards with a reading, row by row
	Stack      []StackGroup
	Layout     OverviewLayout // what the page script edits and saves, parked cards included
}

// GridCard is a placed card; Col and Row are zero-based. Cluster and Order
// (position in the grid's card order) let the page script return it to the
// stack and rebuild the default layout. Health marks a router health card and
// Port the physical port a port card shows.
type GridCard struct {
	Vital
	Col, Row, W, H int
	Cluster        string
	Order          int
	Health         bool
	Port           *PhysicalPort
}

// StackGroup lists one group's cards that are not on the grid. Every group
// has one, empty or not, so a card can always return to it. Band is the
// number of rows the default layout gives the group, or 0 when it takes what
// it needs.
type StackGroup struct {
	ID, Title string
	Band      int
	Cards     []StackCard
}

// StackCard is a card in the stack. Locked names why it cannot be placed.
type StackCard struct {
	Vital
	W, H    int
	Cluster string
	Order   int
	Locked  string
	Health  bool
	Port    *PhysicalPort
}

// kindClasses marks a health card or a port card, whose look differs from
// the vital cards.
func kindClasses(health bool, port *PhysicalPort) string {
	switch {
	case health:
		return "ov-health"
	case port == nil:
		return ""
	}
	out := "ov-port port-idle"
	if port.Status == "Up" {
		out = "ov-port port-up"
	}
	if port.Fault != "" {
		out += " port-fault"
	}
	return out
}

// Kind is the card's kind classes in the card stack.
func (c StackCard) Kind() string { return kindClasses(c.Health, c.Port) }

// Classes marks the card's kind and positions it with the grid's CSS
// classes; the strict CSP allows no inline styles.
func (c GridCard) Classes() string {
	out := fmt.Sprintf("ovc-c%d ovc-r%d", c.Col+1, c.Row+1)
	if kind := kindClasses(c.Health, c.Port); kind != "" {
		out = kind + " " + out
	}
	if c.W > 1 {
		out += fmt.Sprintf(" ovc-w%d", c.W)
	}
	if c.H > 1 {
		out += fmt.Sprintf(" ovc-h%d", c.H)
	}
	return out
}

// LayoutJSON is the effective layout for the page script.
func (g OverviewGrid) LayoutJSON() string {
	b, _ := json.Marshal(g.Layout)
	return string(b)
}

// Slots lists every box index, for the grid's background boxes.
func (g OverviewGrid) Slots() []int {
	out := make([]int, g.Cols*g.Rows)
	for i := range out {
		out[i] = i
	}
	return out
}

// gridOrder is the order of the grid's groups in the default layout and the
// card stack; gridBands gives the groups with a fixed number of rows.
var (
	gridOrder = append([]string{ClusterHealth, ClusterPorts}, clusterOrder...)
	gridBands = map[string]int{ClusterHealth: 1, ClusterPorts: 2}
)

// gridEntry is one card the grid can hold: a catalogue card or a port.
type gridEntry struct {
	id, cluster string
	span        [2]int
	order       int
	health      bool
	port        *PhysicalPort
	card        overviewCard
}

// portVital is the reading a port card shows. A fault marks the card
// (port-fault) without a breach status: errors are reported by Errors & drops.
func portVital(p PhysicalPort) Vital {
	v := Vital{ID: PortCardID(p.Name), Title: p.Name, Icon: "icon-link", Href: p.Href, Status: "idle", Value: "No carrier"}
	if p.Status == "Up" {
		v.Status, v.Value = "ok", p.Speed
	} else if p.SL == "A/D" {
		v.Value = "Disabled"
	}
	return v
}

// ArrangeOverviewGrid places the router health cards, one card per physical
// port and the vital cards by saved, or by the default layout when saved is
// nil. Cards without a reading never reach the grid; a saved card without one
// keeps its spot as parked.
func ArrangeOverviewGrid(groups []VitalGroup, ports []PhysicalPort, saved *OverviewLayout) OverviewGrid {
	avail := map[string]Vital{}
	for _, g := range groups {
		for _, v := range g.Vitals {
			if _, ok := overviewCardEntry(v.ID); ok {
				avail[v.ID] = v
			}
		}
	}
	var entries []gridEntry
	for i, c := range overviewCards {
		entries = append(entries, gridEntry{id: c.id, cluster: c.cluster, span: c.span, order: i, health: c.health, card: c})
	}
	for i := range ports {
		p := ports[i]
		id := PortCardID(p.Name)
		if _, ok := portOfCard(id); !ok {
			continue
		}
		avail[id] = portVital(p)
		entries = append(entries, gridEntry{id: id, cluster: ClusterPorts, span: [2]int{1, 1}, order: len(overviewCards) + i, port: &p})
	}

	grid := OverviewGrid{Cols: overviewDefaultCols, Rows: overviewDefaultRows, Dock: overviewDefaultDock}
	layout := OverviewLayout{Version: OverviewLayoutVersion, Cards: map[string][2]int{}, Parked: map[string][2]int{}}
	used := map[[2]int]bool{}
	for _, cell := range verdictCells {
		used[cell] = true
	}
	fits := func(id string, at [2]int) bool {
		span, _ := OverviewCardSpan(id)
		if at[0] < 0 || at[1] < 0 || at[0]+span[0] > grid.Cols || at[1]+span[1] > grid.Rows {
			return false
		}
		for x := range span[0] {
			for y := range span[1] {
				if used[[2]int{at[0] + x, at[1] + y}] {
					return false
				}
			}
		}
		return true
	}
	mark := func(id string, at [2]int, on bool) {
		span, _ := OverviewCardSpan(id)
		for x := range span[0] {
			for y := range span[1] {
				used[[2]int{at[0] + x, at[1] + y}] = on
			}
		}
	}
	place := func(id string, at [2]int) {
		mark(id, at, true)
		layout.Cards[id] = at
	}
	unplace := func(id string) {
		mark(id, layout.Cards[id], false)
		delete(layout.Cards, id)
	}
	// firstFit places id in the first free spot whose top row is in [from, to).
	firstFit := func(id string, from, to int) (int, bool) {
		for row := from; row < min(to, grid.Rows); row++ {
			for col := range grid.Cols {
				if fits(id, [2]int{col, row}) {
					place(id, [2]int{col, row})
					return row, true
				}
			}
		}
		return 0, false
	}

	if saved == nil {
		defaultLayout(entries, avail, firstFit, unplace)
	} else {
		grid.Cols, grid.Rows, grid.Dock, grid.Saved = saved.Cols, saved.Rows, saved.Dock, true
		for _, id := range sortedIDs(saved.Cards) {
			if _, ok := avail[id]; ok {
				place(id, saved.Cards[id])
			} else {
				layout.Parked[id] = saved.Cards[id]
			}
		}
		for _, id := range sortedIDs(saved.Parked) {
			at := saved.Parked[id]
			if _, ok := avail[id]; !ok {
				layout.Parked[id] = at
			} else if fits(id, at) {
				place(id, at)
			}
		}
	}
	layout.Cols, layout.Rows, layout.Dock = grid.Cols, grid.Rows, grid.Dock
	grid.Layout = layout

	for _, e := range entries {
		if at, ok := layout.Cards[e.id]; ok {
			grid.Cards = append(grid.Cards, GridCard{Vital: avail[e.id], Col: at[0], Row: at[1], W: e.span[0], H: e.span[1], Cluster: e.cluster, Order: e.order, Health: e.health, Port: e.port})
		}
	}
	slices.SortFunc(grid.Cards, func(a, b GridCard) int { return cmp.Or(cmp.Compare(a.Row, b.Row), cmp.Compare(a.Col, b.Col)) })

	stack := map[string][]StackCard{}
	for _, e := range entries {
		if _, onGrid := layout.Cards[e.id]; onGrid {
			continue
		}
		card := StackCard{W: e.span[0], H: e.span[1], Cluster: e.cluster, Order: e.order, Health: e.health, Port: e.port}
		if v, ok := avail[e.id]; ok {
			card.Vital = v
		} else {
			card.Vital = Vital{ID: e.id, Title: e.card.title, Icon: e.card.icon, Status: "unknown"}
			card.Locked = lockedReason(e.card)
		}
		stack[e.cluster] = append(stack[e.cluster], card)
	}
	for _, id := range gridOrder {
		cards := stack[id]
		// Cards that can be placed come first in each group.
		slices.SortStableFunc(cards, func(a, b StackCard) int {
			return cmp.Compare(lockedRank(a), lockedRank(b))
		})
		grid.Stack = append(grid.Stack, StackGroup{ID: id, Title: clusterTitles[id], Band: gridBands[id], Cards: cards})
	}
	return grid
}

// defaultLayout fills the default grid group by group, in gridOrder: the health
// row, two rows of ports, then the vital clusters. A cluster continues on the
// last row of the cluster before it when all its cards fit on that row;
// otherwise it starts on a new row. Cards that do not fit start in the stack.
// overview-grid.js builds the same layout for Reset to default.
func defaultLayout(entries []gridEntry, avail map[string]Vital, firstFit func(id string, from, to int) (int, bool), unplace func(string)) {
	start, lastRow := 0, -1
	for _, group := range gridOrder {
		var ids []string
		spans := map[string][2]int{}
		for _, e := range entries {
			if _, ok := avail[e.id]; ok && e.cluster == group {
				ids = append(ids, e.id)
				spans[e.id] = e.span
			}
		}
		if band := gridBands[group]; band > 0 {
			for _, id := range ids {
				firstFit(id, start, start+band)
			}
			start, lastRow = start+band, -1
			continue
		}
		if len(ids) == 0 {
			continue
		}
		end := start
		joined := lastRow >= 0
		if joined {
			var done []string
			for _, id := range ids {
				if _, ok := firstFit(id, lastRow, lastRow+1); !ok {
					joined = false
					break
				}
				done = append(done, id)
				end = max(end, lastRow+spans[id][1])
			}
			if !joined {
				for _, id := range done {
					unplace(id)
				}
				end = start
			}
		}
		if !joined {
			for _, id := range ids {
				if row, ok := firstFit(id, start, math.MaxInt); ok {
					end = max(end, row+spans[id][1])
				}
			}
		}
		start, lastRow = end, end-1
	}
}

func lockedRank(c StackCard) int {
	if c.Locked != "" {
		return 1
	}
	return 0
}

func lockedReason(c overviewCard) string {
	switch {
	case c.id == CardSpeedTest:
		return "Not enabled"
	case c.optional:
		return "Not configured"
	}
	return "No reading"
}

func sortedIDs(m map[string][2]int) []string {
	return slices.Sorted(maps.Keys(m))
}
