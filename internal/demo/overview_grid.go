package demo

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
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
// (catalogue position) let the page script return it to the stack and rebuild
// the default layout.
type GridCard struct {
	Vital
	Col, Row, W, H int
	Cluster        string
	Order          int
}

// StackGroup lists one cluster's cards that are not on the grid. Every
// cluster has a group, empty or not, so a card can always return to it.
type StackGroup struct {
	ID, Title string
	Cards     []StackCard
}

// StackCard is a card in the stack. Locked names why it cannot be placed.
type StackCard struct {
	Vital
	W, H    int
	Cluster string
	Order   int
	Locked  string
}

// Classes positions the card with the grid's CSS classes; the strict CSP
// allows no inline styles.
func (c GridCard) Classes() string {
	out := fmt.Sprintf("ovc-c%d ovc-r%d", c.Col+1, c.Row+1)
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

// ArrangeOverviewGrid places the grid cards from groups by saved, or by the
// default layout when saved is nil. Cards without a reading never reach the
// grid; a saved card without one keeps its spot as parked.
func ArrangeOverviewGrid(groups []VitalGroup, saved *OverviewLayout) OverviewGrid {
	avail := map[string]Vital{}
	for _, g := range groups {
		for _, v := range g.Vitals {
			if c, ok := overviewCardEntry(v.ID); ok && !c.health {
				avail[v.ID] = v
			}
		}
	}
	grid := OverviewGrid{Cols: overviewDefaultCols, Rows: overviewDefaultRows, Dock: overviewDefaultDock}
	layout := OverviewLayout{Cards: map[string][2]int{}, Parked: map[string][2]int{}}
	used := map[[2]int]bool{}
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
	place := func(id string, at [2]int) {
		span, _ := OverviewCardSpan(id)
		for x := range span[0] {
			for y := range span[1] {
				used[[2]int{at[0] + x, at[1] + y}] = true
			}
		}
		layout.Cards[id] = at
	}

	if saved == nil {
		// Each cluster starts on a new row and fills boxes row by row, in
		// catalogue order.
		start := 0
		for _, cluster := range clusterOrder {
			next := start
			for _, c := range overviewCards {
				if _, ok := avail[c.id]; !ok || c.cluster != cluster {
					continue
				}
			search:
				for row := start; row < grid.Rows; row++ {
					for col := range grid.Cols {
						if fits(c.id, [2]int{col, row}) {
							place(c.id, [2]int{col, row})
							next = max(next, row+c.span[1])
							break search
						}
					}
				}
			}
			start = next
		}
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

	for i, c := range overviewCards {
		if at, ok := layout.Cards[c.id]; ok {
			grid.Cards = append(grid.Cards, GridCard{Vital: avail[c.id], Col: at[0], Row: at[1], W: c.span[0], H: c.span[1], Cluster: c.cluster, Order: i})
		}
	}
	slices.SortFunc(grid.Cards, func(a, b GridCard) int { return cmp.Or(cmp.Compare(a.Row, b.Row), cmp.Compare(a.Col, b.Col)) })

	stack := map[string][]StackCard{}
	for i, c := range overviewCards {
		if c.health {
			continue
		}
		if _, onGrid := layout.Cards[c.id]; onGrid {
			continue
		}
		card := StackCard{W: c.span[0], H: c.span[1], Cluster: c.cluster, Order: i}
		if v, ok := avail[c.id]; ok {
			card.Vital = v
		} else {
			card.Vital = Vital{ID: c.id, Title: c.title, Icon: c.icon, Status: "unknown"}
			card.Locked = lockedReason(c)
		}
		stack[c.cluster] = append(stack[c.cluster], card)
	}
	for _, id := range clusterOrder {
		cards := stack[id]
		// Cards that can be placed come first in each group.
		slices.SortStableFunc(cards, func(a, b StackCard) int {
			return cmp.Compare(lockedRank(a), lockedRank(b))
		})
		grid.Stack = append(grid.Stack, StackGroup{ID: id, Title: clusterTitles[id], Cards: cards})
	}
	return grid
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
