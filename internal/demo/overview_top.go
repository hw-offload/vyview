package demo

import "slices"

// AttentionItem is one breached vital, repeated at the top of Overview.
type AttentionItem struct {
	Title, Text, Href string
	Status            string // warning or critical
}

// LiftVitals moves the named cards out of their clusters, in the order of
// titles, so Overview can show them larger at the top without repeating them.
// Clusters left without cards are dropped.
func LiftVitals(groups []VitalGroup, titles ...string) (lifted []Vital, rest []VitalGroup) {
	found := map[string]Vital{}
	for _, g := range groups {
		kept := make([]Vital, 0, len(g.Vitals))
		for _, v := range g.Vitals {
			if slices.Contains(titles, v.Title) {
				found[v.Title] = v
			} else {
				kept = append(kept, v)
			}
		}
		if len(kept) > 0 {
			g.Vitals = kept
			rest = append(rest, g)
		}
	}
	for _, t := range titles {
		if v, ok := found[t]; ok {
			lifted = append(lifted, v)
		}
	}
	return lifted, rest
}

// attentionItems lists every breached card, critical ones first.
func attentionItems(health []Vital, groups []VitalGroup) []AttentionItem {
	var critical, warning []AttentionItem
	for _, g := range append([]VitalGroup{{Vitals: health}}, groups...) {
		for _, v := range g.Vitals {
			item := AttentionItem{Title: v.Title, Text: v.Value, Href: v.Href, Status: v.Status}
			if v.Detail != "" {
				item.Text += " · " + v.Detail
			}
			switch v.Status {
			case "critical":
				critical = append(critical, item)
			case "warning":
				warning = append(warning, item)
			}
		}
	}
	return append(critical, warning...)
}
