package demo

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hw-offload/vyview/internal/auth"
	"github.com/hw-offload/vyview/internal/settings"
)

func card(id string) Vital {
	c, _ := overviewCardEntry(id)
	return Vital{ID: id, Title: c.title, Icon: c.icon, Value: "v", Status: "ok"}
}

func groupsOf(byCluster map[string][]string) []VitalGroup {
	cards := map[string][]Vital{}
	for cluster, ids := range byCluster {
		for _, id := range ids {
			cards[cluster] = append(cards[cluster], card(id))
		}
	}
	return Clusters(cards)
}

func placed(g OverviewGrid) map[string][2]int {
	out := map[string][2]int{}
	for _, c := range g.Cards {
		out[c.ID] = [2]int{c.Col, c.Row}
	}
	return out
}

func stacked(g OverviewGrid) (open, locked []string) {
	for _, grp := range g.Stack {
		for _, c := range grp.Cards {
			if c.Locked != "" {
				locked = append(locked, c.ID)
			} else {
				open = append(open, c.ID)
			}
		}
	}
	return open, locked
}

func TestDefaultGridJoinsOrStartsClusterRows(t *testing.T) {
	g := ArrangeOverviewGrid(groupsOf(map[string][]string{
		ClusterWAN:      {CardWANLink, CardWANIdentity, CardDefaultRoute, CardReachability, CardWANLoad, CardSpeedTest},
		ClusterLAN:      {CardErrorsDrops, CardLANHosts, CardTopTalker},
		ClusterSecurity: {CardFirewall, CardFirewallLogs, CardConntrack},
		ClusterSystem:   {CardMemory, CardDisk, CardUptime},
	}), nil, nil)
	if g.Cols != 6 || g.Rows != 8 || g.Dock != "side" || g.Saved {
		t.Fatalf("default grid = %dx%d %s saved=%v", g.Cols, g.Rows, g.Dock, g.Saved)
	}
	// Rows 0 to 2 belong to the health cards and ports, which this router lacks.
	want := map[string][2]int{
		CardWANLink: {0, 3}, CardWANIdentity: {1, 3}, CardDefaultRoute: {3, 3}, CardReachability: {4, 3}, CardWANLoad: {5, 3},
		CardSpeedTest:   {0, 4},
		CardErrorsDrops: {2, 4}, CardLANHosts: {3, 4}, CardTopTalker: {4, 4},
		CardFirewall: {0, 5}, CardConntrack: {1, 5}, CardFirewallLogs: {2, 5},
		CardMemory: {0, 6}, CardDisk: {1, 6}, CardUptime: {4, 6},
	}
	got := placed(g)
	for id, at := range want {
		if got[id] != at {
			t.Errorf("%s at %v, want %v", id, got[id], at)
		}
	}
	for i := 1; i < len(g.Cards); i++ {
		a, b := g.Cards[i-1], g.Cards[i]
		if a.Row > b.Row || (a.Row == b.Row && a.Col > b.Col) {
			t.Fatalf("cards not in row order: %s before %s", a.ID, b.ID)
		}
	}
	if w, h := g.Cards[0].W, g.Cards[0].H; w != 1 || h != 1 {
		t.Errorf("wan-link span %dx%d", w, h)
	}
	open, locked := stacked(g)
	if len(open) != 0 {
		t.Errorf("open stack cards in a default grid: %v", open)
	}
	for _, id := range []string{CardWireGuard, CardContainers, CardSpeedTest} {
		if id == CardSpeedTest {
			continue
		}
		if !strings.Contains(strings.Join(locked, ","), id) {
			t.Errorf("unavailable %s not locked in the stack: %v", id, locked)
		}
	}
	if !strings.Contains(strings.Join(locked, ","), CardCPU) {
		t.Errorf("a health card without a reading is not locked in the stack: %v", locked)
	}
}

func TestDefaultGridSendsOverflowToTheStack(t *testing.T) {
	var many []string
	for _, c := range overviewCards {
		if !c.health {
			many = append(many, c.id)
		}
	}
	g := ArrangeOverviewGrid([]VitalGroup{{ID: ClusterWAN, Title: "All", Vitals: func() []Vital {
		var v []Vital
		for _, id := range many {
			v = append(v, card(id))
		}
		return v
	}()}}, nil, nil)
	open, _ := stacked(g)
	if len(g.Cards)+len(open) != len(many) {
		t.Fatalf("placed %d + stacked %d, want %d", len(g.Cards), len(open), len(many))
	}
	if len(placed(g)) != len(g.Cards) {
		t.Fatal("a card placed twice")
	}
}

func TestSavedGridParksAndReturnsCards(t *testing.T) {
	saved := &OverviewLayout{Version: OverviewLayoutVersion, Cols: 5, Rows: 6, Dock: "bottom",
		Cards:  map[string][2]int{CardWANLink: {0, 1}, CardContainers: {1, 1}, CardDNS: {4, 5}},
		Parked: map[string][2]int{CardWireGuard: {2, 0}, CardQoS: {0, 0}, CardOptics: {3, 3}},
	}
	g := ArrangeOverviewGrid(groupsOf(map[string][]string{
		ClusterWAN:      {CardWANLink, CardReachability},
		ClusterServices: {CardDNS},
		ClusterTunnels:  {CardWireGuard, CardQoS},
	}), nil, saved)
	if !g.Saved || g.Cols != 5 || g.Rows != 6 || g.Dock != "bottom" {
		t.Fatalf("saved grid = %+v", g)
	}
	got := placed(g)
	want := map[string][2]int{CardWANLink: {0, 1}, CardDNS: {4, 5}, CardWireGuard: {2, 0}}
	if len(got) != len(want) {
		t.Fatalf("placed %v, want %v", got, want)
	}
	for id, at := range want {
		if got[id] != at {
			t.Errorf("%s at %v, want %v", id, got[id], at)
		}
	}
	open, locked := stacked(g)
	if strings.Join(open, ",") != CardReachability+","+CardQoS {
		t.Errorf("open stack = %v: a new card and a parked card whose spot is taken belong there", open)
	}
	if !strings.Contains(strings.Join(locked, ","), CardContainers) {
		t.Errorf("unavailable placed card not locked: %v", locked)
	}
	if g.Layout.Parked[CardContainers] != [2]int{1, 1} || g.Layout.Parked[CardOptics] != [2]int{3, 3} {
		t.Errorf("unavailable cards lost their spots: %v", g.Layout.Parked)
	}
	if _, ok := g.Layout.Parked[CardWireGuard]; ok || g.Layout.Cards[CardWireGuard] != [2]int{2, 0} {
		t.Errorf("returned card still parked: %+v", g.Layout)
	}
	if _, ok := g.Layout.Parked[CardQoS]; ok {
		t.Errorf("available card left parked: %+v", g.Layout.Parked)
	}
	if _, err := ParseOverviewLayout(mustJSON(t, g.Layout)); err != nil {
		t.Errorf("effective layout does not validate: %v", err)
	}
}

func TestGridLockedReasons(t *testing.T) {
	g := ArrangeOverviewGrid(nil, nil, nil)
	reasons := map[string]string{}
	for _, grp := range g.Stack {
		for _, c := range grp.Cards {
			reasons[c.ID] = c.Locked
		}
	}
	for id, want := range map[string]string{CardSpeedTest: "Not enabled", CardWireGuard: "Not configured", CardDNS: "No reading"} {
		if reasons[id] != want {
			t.Errorf("%s locked as %q, want %q", id, reasons[id], want)
		}
	}
	if len(g.Stack) != 8 || g.Stack[2].Title != "WAN & internet" || g.Stack[2].ID != ClusterWAN || g.Stack[1].Band != 2 || g.Stack[2].Band != 0 {
		t.Errorf("stack groups = %+v", g.Stack)
	}
	full := ArrangeOverviewGrid(groupsOf(map[string][]string{ClusterTunnels: {CardWireGuard, CardRoutingPeers, CardQoS}}), nil, nil)
	if len(full.Stack) != 8 || len(full.Stack[6].Cards) != 0 {
		t.Errorf("an empty cluster lost its stack group: %+v", full.Stack)
	}
	if c := full.Cards[0]; c.Cluster != ClusterTunnels || c.ID != CardWireGuard || c.Order == 0 {
		t.Errorf("placed card = %+v", c)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSignedInUsersSeeTheirOwnSavedGrid(t *testing.T) {
	store := settings.Memory()
	layout := `{"version":2,"cols":5,"rows":6,"dock":"bottom","cards":{"memory":[0,1],"wan-link":[4,5]},"parked":{}}`
	if err := store.SetUserPref("alice", "overview", json.RawMessage(layout)); err != nil {
		t.Fatal(err)
	}
	inner, err := newHandler(Fixtures{}, Options{Preferences: store}, fixtureScenario)
	if err != nil {
		t.Fatal(err)
	}
	h := auth.NewManager(auth.Config{Mode: "mtls", TrustProxy: true}).Wrap(inner)
	get := func(user string) string {
		req := httptest.NewRequest("GET", "/", nil)
		req.Header.Set("X-Client-Verify", "SUCCESS")
		req.Header.Set("X-Client-DN", "CN="+user)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("GET / as %s: %d", user, rec.Code)
		}
		return rec.Body.String()
	}
	alice := get("alice")
	for _, want := range []string{`data-store="server"`, `class="ov-grid ov-cols-5 ov-rows-6"`, `ov-card ovc-c1 ovc-r2" data-key="ov-memory"`, `ov-card ovc-c5 ovc-r6" data-key="ov-wan-link"`, `aria-pressed="true">Bottom`} {
		if !strings.Contains(alice, want) {
			t.Errorf("alice's page lacks %s", want)
		}
	}
	if strings.Count(alice, `class="vital vital-`) <= 2 || strings.Contains(alice, `ovc-r1" data-key="ov-wan-identity"`) {
		t.Error("cards outside alice's layout must be in her stack, not on the grid")
	}
	bob := get("bob")
	if !strings.Contains(bob, `class="ov-grid ov-cols-6 ov-rows-8"`) || !strings.Contains(bob, `ovc-c1 ovc-r4" data-key="ov-wan-link"`) {
		t.Error("another user must get the default grid")
	}
	if err := store.SetUserPref("bob", "overview", json.RawMessage(`{"cols":99}`)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(get("bob"), `class="ov-grid ov-cols-6 ov-rows-8"`) {
		t.Error("an invalid stored layout must fall back to the default")
	}
}
