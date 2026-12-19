package demo

import (
	"regexp"
	"strings"
	"testing"
)

func TestOverviewCardCatalogue(t *testing.T) {
	idPattern := regexp.MustCompile(`^[a-z][a-z0-9-]{1,23}$`)
	seen := map[string]bool{}
	for _, id := range OverviewCardIDs() {
		if !idPattern.MatchString(id) || seen[id] {
			t.Errorf("card ID %q is malformed or repeated", id)
		}
		seen[id] = true
	}
	for id, want := range map[string][2]int{
		CardWANIdentity: {2, 1}, CardSpeedTest: {2, 1}, CardTopTalker: {2, 1}, CardFirewallLogs: {2, 2}, CardDNS: {1, 1},
	} {
		if got, ok := OverviewCardSpan(id); !ok || got != want {
			t.Errorf("span(%s) = %v, %v; want %v", id, got, ok, want)
		}
	}
	if _, ok := OverviewCardSpan("nope"); ok {
		t.Error("unknown card has a span")
	}
}

func TestParseOverviewLayoutAcceptsValidGrids(t *testing.T) {
	for name, body := range map[string]string{
		"default-ish": `{"cols":6,"rows":8,"dock":"side","cards":{"wan-link":[0,0],"wan-identity":[1,0],"firewall-logs":[4,3]},"parked":{"containers":[3,2]}}`,
		"cleared":     `{"cols":5,"rows":5,"dock":"bottom","cards":{},"parked":{}}`,
		"max corner":  `{"cols":10,"rows":10,"dock":"side","cards":{"firewall-logs":[8,8]},"parked":{"optics":[9,9],"qos":[9,9]}}`,
	} {
		l, err := ParseOverviewLayout([]byte(body))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if l.Cols < 5 || l.Rows < 5 || l.Cards == nil || l.Parked == nil {
			t.Errorf("%s: parsed %+v", name, l)
		}
	}
}

func TestParseOverviewLayoutRejects(t *testing.T) {
	ok := `"cols":6,"rows":8,"dock":"side"`
	for name, body := range map[string]string{
		"not object":        `[]`,
		"missing cols":      `{"rows":8,"dock":"side","cards":{},"parked":{}}`,
		"cols too small":    `{"cols":4,"rows":8,"dock":"side","cards":{},"parked":{}}`,
		"rows too large":    `{"cols":6,"rows":11,"dock":"side","cards":{},"parked":{}}`,
		"fractional cols":   `{"cols":6.5,"rows":8,"dock":"side","cards":{},"parked":{}}`,
		"bad dock":          `{"cols":6,"rows":8,"dock":"top","cards":{},"parked":{}}`,
		"missing cards":     `{` + ok + `,"parked":{}}`,
		"unknown field":     `{` + ok + `,"cards":{},"parked":{},"x":1}`,
		"unknown card":      `{` + ok + `,"cards":{"nope":[0,0]},"parked":{}}`,
		"short coord":       `{` + ok + `,"cards":{"dns":[0]},"parked":{}}`,
		"long coord":        `{` + ok + `,"cards":{"dns":[0,0,0]},"parked":{}}`,
		"negative coord":    `{` + ok + `,"cards":{"dns":[-1,0]},"parked":{}}`,
		"string coord":      `{` + ok + `,"cards":{"dns":["0",0]},"parked":{}}`,
		"outside cols":      `{` + ok + `,"cards":{"dns":[6,0]},"parked":{}}`,
		"span past edge":    `{` + ok + `,"cards":{"wan-identity":[5,0]},"parked":{}}`,
		"tall span past":    `{` + ok + `,"cards":{"firewall-logs":[0,7]},"parked":{}}`,
		"overlap":           `{` + ok + `,"cards":{"wan-identity":[0,0],"dns":[1,0]},"parked":{}}`,
		"placed and parked": `{` + ok + `,"cards":{"dns":[0,0]},"parked":{"dns":[1,1]}}`,
		"parked past max":   `{` + ok + `,"cards":{},"parked":{"dns":[10,0]}}`,
		"trailing data":     `{` + ok + `,"cards":{},"parked":{}} {}`,
		"health card":       `{` + ok + `,"cards":{"cpu":[0,0]},"parked":{}}`,
		"parked health":     `{` + ok + `,"cards":{},"parked":{"fans":[0,0]}}`,
		"null":              `null`,
	} {
		if _, err := ParseOverviewLayout([]byte(body)); err == nil {
			t.Errorf("%s: accepted %s", name, body)
		}
	}
}

func TestOverviewLayoutFitsInOneKiB(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"cols":10,"rows":10,"dock":"bottom","cards":{`)
	ids := OverviewCardIDs()
	col, row := 0, 0
	for i, id := range ids {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`"` + id + `":[` + string(rune('0'+col)) + `,` + string(rune('0'+row)) + `]`)
		w, _ := OverviewCardSpan(id)
		col += w[0]
		if col >= 9 {
			col, row = 0, row+2
		}
	}
	b.WriteString(`},"parked":{}}`)
	if b.Len() > 1024 {
		t.Errorf("a full layout is %d bytes, want at most 1 KiB", b.Len())
	}
}
