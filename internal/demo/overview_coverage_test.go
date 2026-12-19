package demo

import (
	"strings"
	"testing"
)

// TestEveryPageHasAnOverviewCardDecision fails when a page is added without
// deciding its Overview card (docs/ui/pages/01-overview.md §6): its own card,
// a card that also covers it, or no card with a reason.
func TestEveryPageHasAnOverviewCardDecision(t *testing.T) {
	var pages []string
	for _, l := range lenses {
		if l.Path != "/" {
			pages = append(pages, l.Path)
		}
	}
	for _, paths := range rootPages {
		pages = append(pages, paths...)
	}
	for _, page := range pages {
		cards := OverviewCardsFor(page)
		reason, skipped := noOverviewCard[page]
		switch {
		case len(cards) == 0 && !skipped:
			t.Errorf("%s has no Overview card: give a catalogue card its page or also-covers entry, or list it in noOverviewCard with a reason", page)
		case len(cards) > 0 && skipped:
			t.Errorf("%s is both covered by %v and listed in noOverviewCard", page, cards)
		case skipped && strings.TrimSpace(reason) == "":
			t.Errorf("%s is listed in noOverviewCard without a reason", page)
		}
	}
	for page := range noOverviewCard {
		found := false
		for _, p := range pages {
			found = found || p == page
		}
		if !found {
			t.Errorf("noOverviewCard lists %s, which is not a page", page)
		}
	}
	if got := OverviewCardsFor("/nat"); len(got) != 1 || got[0] != CardFirewall {
		t.Errorf("/nat covered by %v, want the Firewall card", got)
	}
	if got := OverviewCardsFor("/dataplane"); len(got) != 1 || got[0] != CardOffload {
		t.Errorf("/dataplane covered by %v, want the Offload card", got)
	}
}

func TestEveryCatalogueCardNamesItsPage(t *testing.T) {
	for _, c := range overviewCards {
		if !strings.HasPrefix(OverviewCardPage(c.id), "/") {
			t.Errorf("%s has no deep-dive page", c.id)
		}
	}
	if OverviewCardPage("nope") != "" {
		t.Error("unknown card has a page")
	}
}
