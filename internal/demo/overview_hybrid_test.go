package demo

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/hw-offload/vyview/internal/auth"
	"github.com/hw-offload/vyview/internal/settings"
)

// monoGroups is the mono gateway's Overview: health cards first, then every
// vital it has a reading for.
func monoGroups() []VitalGroup {
	return append([]VitalGroup{{ID: ClusterHealth, Vitals: []Vital{card(CardCPU), card(CardTemperature), card(CardFans), card(CardPower)}}},
		groupsOf(map[string][]string{
			ClusterWAN:      {CardWANLink, CardWANIdentity, CardDefaultRoute, CardReachability, CardWANLoad, CardSpeedTest},
			ClusterLAN:      {CardErrorsDrops, CardLANHosts, CardTopTalker},
			ClusterServices: {CardDNS, CardNTP, CardDaemons, CardContainers},
			ClusterSecurity: {CardFirewall, CardFirewallDrops, CardConntrack, CardOffload, CardFirewallLogs},
			ClusterSystem:   {CardMemory, CardDisk, CardUptime},
		})...)
}

func ports(n int) []PhysicalPort {
	out := make([]PhysicalPort, n)
	for i := range out {
		out[i] = PhysicalPort{Name: fmt.Sprintf("eth%d", i), Status: "Down", SL: "u/D", Href: fmt.Sprintf("/interfaces/eth%d", i)}
	}
	return out
}

func TestDefaultGridIsHealthThenPortsThenVitals(t *testing.T) {
	g := ArrangeOverviewGrid(monoGroups(), ports(5), nil)
	if g.Cols != 6 || g.Rows != 8 {
		t.Fatalf("default grid = %dx%d", g.Cols, g.Rows)
	}
	want := map[string][2]int{
		// Boxes 1 and 2 of row 1 belong to the fixed verdict card.
		CardCPU: {2, 0}, CardTemperature: {3, 0}, CardFans: {4, 0}, CardPower: {5, 0},
		PortCardID("eth0"): {0, 1}, PortCardID("eth4"): {4, 1},
		// Row 2 stays free for a second row of ports.
		CardWANLink: {0, 3}, CardWANIdentity: {1, 3}, CardDefaultRoute: {3, 3}, CardReachability: {4, 3}, CardWANLoad: {5, 3},
		// A cluster continues on the last row before it when all its cards fit there.
		CardSpeedTest: {0, 4}, CardErrorsDrops: {2, 4}, CardLANHosts: {3, 4}, CardTopTalker: {4, 4},
		CardDNS: {0, 5}, CardNTP: {1, 5}, CardDaemons: {2, 5}, CardContainers: {3, 5},
		CardFirewall: {0, 6}, CardFirewallDrops: {1, 6}, CardConntrack: {2, 6}, CardOffload: {3, 6}, CardFirewallLogs: {4, 6},
		CardMemory: {0, 7}, CardDisk: {1, 7}, CardUptime: {2, 7},
	}
	got := placed(g)
	for id, at := range want {
		if at2, ok := got[id]; !ok || at2 != at {
			t.Errorf("%s at %v (placed %v), want %v", id, at2, ok, at)
		}
	}
	for id, at := range got {
		if at[1] == 2 {
			t.Errorf("%s on row 3, which the default keeps for ports", id)
		}
		if at[1] == 0 && at[0] < 2 {
			t.Errorf("%s on the verdict's boxes", id)
		}
	}
	if open, _ := stacked(g); len(open) != 0 {
		t.Errorf("open stack cards in the mono default: %v", open)
	}
	if g.Stack[0].ID != ClusterHealth || g.Stack[1].ID != ClusterPorts || g.Stack[0].Title != "Router health" || g.Stack[1].Title != "Ports" {
		t.Errorf("stack groups start %+v %+v", g.Stack[0], g.Stack[1])
	}
	if _, err := ParseOverviewLayout(mustJSON(t, g.Layout)); err != nil {
		t.Errorf("effective layout does not validate: %v", err)
	}
}

func TestDefaultGridCapsPortsAtTwoRows(t *testing.T) {
	g := ArrangeOverviewGrid(monoGroups(), ports(24), nil)
	got := placed(g)
	for i := range 24 {
		at, ok := got[PortCardID(fmt.Sprintf("eth%d", i))]
		switch {
		case i < 12 && (!ok || at != [2]int{i % 6, 1 + i/6}):
			t.Errorf("eth%d at %v (placed %v), want %v", i, at, ok, [2]int{i % 6, 1 + i/6})
		case i >= 12 && ok:
			t.Errorf("eth%d placed at %v; ports past two rows start in the stack", i, at)
		}
	}
	if got[CardWANLink] != [2]int{0, 3} || got[CardUptime] != [2]int{2, 7} {
		t.Errorf("vitals moved: wan-link %v, uptime %v", got[CardWANLink], got[CardUptime])
	}
	var stackPorts []string
	for _, c := range g.Stack[1].Cards {
		if c.Locked != "" || c.Port == nil {
			t.Errorf("stacked port %s locked %q port %v", c.ID, c.Locked, c.Port)
		}
		stackPorts = append(stackPorts, c.ID)
	}
	if len(stackPorts) != 12 || stackPorts[0] != PortCardID("eth12") || stackPorts[11] != PortCardID("eth23") {
		t.Errorf("ports stack = %v", stackPorts)
	}
}

func TestGridCardsKnowTheirKind(t *testing.T) {
	g := ArrangeOverviewGrid(monoGroups(), []PhysicalPort{{Name: "eth3", Status: "Up", Speed: "10G", SL: "u/u", Href: "/interfaces/eth3"}}, nil)
	kinds := map[string]GridCard{}
	for _, c := range g.Cards {
		kinds[c.ID] = c
	}
	if c := kinds[CardCPU]; !c.Health || c.Port != nil || c.Cluster != ClusterHealth {
		t.Errorf("cpu card = %+v", c)
	}
	if c := kinds[PortCardID("eth3")]; c.Health || c.Port == nil || c.Port.Name != "eth3" || c.Cluster != ClusterPorts || c.Title != "eth3" || c.Href != "/interfaces/eth3" {
		t.Errorf("port card = %+v", c)
	}
	if c := kinds[CardMemory]; c.Health || c.Port != nil {
		t.Errorf("memory card = %+v", c)
	}
}

func TestSavedGridParksAMissingPort(t *testing.T) {
	saved := &OverviewLayout{Version: OverviewLayoutVersion, Cols: 6, Rows: 8, Dock: "side",
		Cards: map[string][2]int{PortCardID("eth0"): {0, 1}, PortCardID("eth1"): {1, 1}, CardCPU: {5, 7}},
		// A parked card on the verdict's boxes cannot come back there.
		Parked: map[string][2]int{CardMemory: {1, 0}},
	}
	g := ArrangeOverviewGrid(monoGroups(), ports(1), saved)
	got := placed(g)
	if got[PortCardID("eth0")] != [2]int{0, 1} || got[CardCPU] != [2]int{5, 7} {
		t.Errorf("placed %v", got)
	}
	if _, ok := got[CardMemory]; ok {
		t.Errorf("memory returned onto the verdict at %v", got[CardMemory])
	}
	if g.Layout.Parked[PortCardID("eth1")] != [2]int{1, 1} {
		t.Errorf("a port without a reading lost its spot: %v", g.Layout.Parked)
	}
	for _, grp := range g.Stack {
		for _, c := range grp.Cards {
			if c.ID == PortCardID("eth1") {
				t.Error("a port this router does not report is listed in the stack")
			}
		}
	}
}

func TestParseOverviewLayoutVersionTwo(t *testing.T) {
	head := `"version":2,"cols":6,"rows":8,"dock":"side"`
	good := `{` + head + `,"cards":{"cpu":[2,0],"port:eth0":[0,1],"port:lan1.br_0":[1,1]},"parked":{"port:eth9":[2,1],"fans":[0,0]}}`
	l, err := ParseOverviewLayout([]byte(good))
	if err != nil {
		t.Fatalf("version 2 layout with health and port cards: %v", err)
	}
	if l.Version != OverviewLayoutVersion || l.Cards[PortCardID("eth0")] != [2]int{0, 1} {
		t.Errorf("parsed %+v", l)
	}
	for name, body := range map[string]string{
		"version 1 layout":   `{"cols":6,"rows":8,"dock":"side","cards":{"wan-link":[0,0]},"parked":{}}`,
		"old version":        `{"version":1,"cols":6,"rows":8,"dock":"side","cards":{},"parked":{}}`,
		"newer version":      `{"version":3,"cols":6,"rows":8,"dock":"side","cards":{},"parked":{}}`,
		"empty port name":    `{` + head + `,"cards":{"port:":[0,0]},"parked":{}}`,
		"port name slash":    `{` + head + `,"cards":{"port:eth0/1":[0,0]},"parked":{}}`,
		"port name too long": `{` + head + `,"cards":{"port:abcdefghijklmnop":[0,0]},"parked":{}}`,
		"port overlap":       `{` + head + `,"cards":{"port:eth0":[2,0],"cpu":[2,0]},"parked":{}}`,
		"on the verdict":     `{` + head + `,"cards":{"cpu":[1,0]},"parked":{}}`,
		"span onto verdict":  `{` + head + `,"cards":{"speed-test":[0,0]},"parked":{}}`,
		"verdict as a card":  `{` + head + `,"cards":{"verdict":[0,0]},"parked":{}}`,
	} {
		if _, err := ParseOverviewLayout([]byte(body)); err == nil {
			t.Errorf("%s: accepted %s", name, body)
		}
	}
}

// An earlier release saved layouts without health and port cards; each user
// gets the new default once instead of a grid where those never appear.
func TestOlderSavedLayoutsFallBackToTheNewDefault(t *testing.T) {
	store := settings.Memory()
	old := `{"cols":5,"rows":6,"dock":"bottom","cards":{"memory":[0,0],"wan-link":[4,5]},"parked":{}}`
	if err := store.SetUserPref("alice", "overview", json.RawMessage(old)); err != nil {
		t.Fatal(err)
	}
	inner, err := newHandler(Fixtures{}, Options{Preferences: store}, fixtureScenario)
	if err != nil {
		t.Fatal(err)
	}
	h := auth.NewManager(auth.Config{Mode: "mtls", TrustProxy: true}).Wrap(inner)
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-Client-Verify", "SUCCESS")
	req.Header.Set("X-Client-DN", "CN=alice")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body := rec.Body.String()
	if !strings.Contains(body, `class="ov-grid ov-cols-6 ov-rows-8"`) || strings.Contains(body, `aria-pressed="true">Bottom`) {
		t.Error("a layout saved by an older release must give the new default grid")
	}
	if !strings.Contains(body, `&#34;version&#34;:2`) {
		t.Error("the page script must get a version 2 layout")
	}
}

func TestVerdictIsAFixedCardFirstInTheGrid(t *testing.T) {
	h, err := Handler()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ scenario, status, state, href string }{
		{"normal", "ok", "Healthy", "/health"},
		{"warning", "warning", "Degraded", "/services"},
		{"unavailable", "unknown", "Unknown", "/diagnostics"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/?scenario="+tc.scenario, nil))
		body := rec.Body.String()
		grid := body[strings.Index(body, "data-ov-grid"):]
		card := regexp.MustCompile(`<li class="vital vital-` + tc.status + ` ov-verdict ovc-c1 ovc-r1 ovc-w2" data-key="ov-verdict" data-fixed(?s:.*?)</li>`).FindString(grid)
		if card == "" {
			t.Errorf("%s: no fixed %s verdict card at boxes 1 and 2 of row 1", tc.scenario, tc.status)
			continue
		}
		if strings.Index(grid, card) > strings.Index(grid, "ov-card") {
			t.Errorf("%s: the verdict card is not first in the grid", tc.scenario)
		}
		if !strings.Contains(card, `<strong class="verdict-state">`+tc.state+`</strong>`) || !regexp.MustCompile(`<a class="vital-link" href="`+tc.href+`[?"]`).MatchString(card) {
			t.Errorf("%s: verdict card = %s", tc.scenario, card)
		}
		if strings.Contains(card, "ov-card") || strings.Contains(card, "data-id=") {
			t.Errorf("%s: the verdict card must not be movable", tc.scenario)
		}
		if strings.Contains(body, `class="overview-verdict`) {
			t.Errorf("%s: the verdict banner is still shown above the grid", tc.scenario)
		}
	}
}
