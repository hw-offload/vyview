package live

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hw-offload/vyview/internal/demo"
	"github.com/hw-offload/vyview/internal/probe"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/system"
)

// TestEveryOverviewCardLiteralNamesItsID keeps saved layouts working: a card
// built without a catalogue ID could never be placed on the user's grid.
func TestEveryOverviewCardLiteralNamesItsID(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name) //nolint:gosec // G304: package source file found by Glob
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok || !isDemoVital(lit.Type) || len(lit.Elts) == 0 {
				return true
			}
			for _, e := range lit.Elts {
				if kv, ok := e.(*ast.KeyValueExpr); ok {
					if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "ID" {
						return true
					}
				}
			}
			t.Errorf("%s: demo.Vital literal has no ID", fset.Position(lit.Pos()))
			return true
		})
	}
}

func isDemoVital(e ast.Expr) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "demo" && sel.Sel.Name == "Vital"
}

func TestBuiltOverviewCardsCarryCatalogueIDs(t *testing.T) {
	up := 600.0
	snap := ring.Snapshot{
		HasCPU: true, CPUTotal: 10,
		System: system.Snapshot{
			Memory:        &system.Memory{TotalBytes: 100, AvailableBytes: 50},
			PowerRails:    []system.PowerSensor{{Name: "USB Power Delivery", Watts: 9.7}},
			UptimeSeconds: &up,
		},
	}
	in := clusterInputs{
		now: time.Now(), snap: snap, live: true,
		conntrack: &probe.ConntrackSnapshot{Total: 10, Offloaded: 1},
	}
	want := map[string]string{
		"WAN link": demo.CardWANLink, "Default route": demo.CardDefaultRoute, "Reachability": demo.CardReachability,
		"CPU": demo.CardCPU, "Memory": demo.CardMemory, "Power": demo.CardPower, "Uptime": demo.CardUptime,
		"Offload": demo.CardOffload,
	}
	seen := map[string]bool{}
	for _, group := range buildClusterCards(in) {
		for _, v := range group {
			if id, ok := want[v.Title]; ok && v.ID != id {
				t.Errorf("%s card ID = %q, want %q", v.Title, v.ID, id)
			}
			if _, ok := demo.OverviewCardSpan(v.ID); !ok {
				t.Errorf("%s card ID %q is not in the catalogue", v.Title, v.ID)
			}
			if seen[v.ID] {
				t.Errorf("card ID %q used twice", v.ID)
			}
			seen[v.ID] = true
		}
	}
	for title := range want {
		if !seen[want[title]] {
			t.Errorf("fixture built no %s card", title)
		}
	}
	if v, ok := demo.FirewallLogVital(demo.Overview{FirewallCountAvailable: true, FirewallCount: "0"}); !ok || v.ID != demo.CardFirewallLogs {
		t.Errorf("firewall log card = %+v, %v", v, ok)
	}
}

func TestUptimeCardStaysAfterADay(t *testing.T) {
	for _, c := range []struct {
		up             float64
		status, detail string
	}{{600, "info", "Recent reboot"}, {3 * 86400, "ok", ""}} {
		up := c.up
		var got *demo.Vital
		for _, v := range systemVitals(ring.Snapshot{System: system.Snapshot{UptimeSeconds: &up}}, nil) {
			if v.ID == demo.CardUptime {
				got = &v
			}
		}
		if got == nil || got.Status != c.status || got.Detail != c.detail {
			t.Errorf("uptime %.0f s card = %+v, want status %q detail %q", c.up, got, c.status, c.detail)
		}
	}
}
