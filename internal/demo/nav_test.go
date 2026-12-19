package demo

import (
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/hw-offload/vyview/internal/vyosconfig"
)

func TestNativeNavigation(t *testing.T) {
	s := shell("/", "Overview", "normal", "1h", "")
	var rail, mobile []string
	for _, entry := range s.Rail {
		rail = append(rail, entry.Title)
	}
	for _, entry := range s.Mobile {
		mobile = append(mobile, entry.Title)
	}
	if len(rail) < 8 || !slices.Equal(rail[:4], []string{"overview", "wan", "hosts", "logs"}) ||
		!slices.IsSorted(rail[4:len(rail)-3]) || !slices.Equal(rail[len(rail)-4:], []string{"system", "configuration", "ai diagnostics", "settings"}) {
		t.Errorf("unexpected lens/root order: %v", rail)
	}
	if !slices.Equal(mobile, []string{"overview", "wan", "hosts", "logs", "more"}) {
		t.Errorf("mobile navigation: %v", mobile)
	}
	live := shellWithMeta("/", "Overview", "", "live", "", ShellMeta{Live: true})
	for _, entry := range live.Rail {
		if entry.Title == "firewall" || entry.Title == "service" {
			t.Errorf("fixture configuration leaked into live navigation: %+v", entry)
		}
	}
	if got := live.Rail; len(got) < 3 || got[len(got)-3].Title != "configuration" || got[len(got)-2].Title != "ai diagnostics" || got[len(got)-1].Title != "settings" {
		t.Errorf("dashboard destinations should remain available without System: %+v", got)
	}
}

func TestNavigationLabelsAreLowercaseAndConntrackNATAreSeparate(t *testing.T) {
	s := shellWithMeta("/system", "system", "", "live", "", ShellMeta{
		Live:         true,
		RuntimeRoots: map[string]bool{"system": true},
	})
	for _, entry := range s.Rail {
		if entry.Title != strings.ToLower(entry.Title) {
			t.Errorf("rail label %q is not lowercase", entry.Title)
		}
		for _, item := range entry.Items {
			if item.Title != strings.ToLower(item.Title) {
				t.Errorf("rail item %q is not lowercase", item.Title)
			}
		}
	}

	var system NavSection
	for _, entry := range s.Rail {
		if entry.Title == "system" {
			system = entry
			break
		}
	}
	var titles []string
	for _, item := range system.Items {
		titles = append(titles, item.Title)
	}
	if !slices.Contains(titles, "conntrack") || !slices.Contains(titles, "nat") {
		t.Errorf("system views should list conntrack and nat separately: %v", titles)
	}
}

func TestInterfacesNavigationUsesDetectedInterfaces(t *testing.T) {
	meta := ShellMeta{
		Live: true, RuntimeRoots: map[string]bool{"interfaces": true},
		Interfaces: map[string]bool{"tailscale0": true, "eth2.1": true, "eth2": true, "eth0": true, "gone0": false},
	}
	for _, route := range []string{"/", "/interfaces", "/interfaces/eth2.1", "/topology"} {
		s := shellWithMeta(route, "", "", "live", "", meta)
		var entry NavSection
		for _, section := range s.Rail {
			if section.Title == "interfaces" {
				entry = section
				break
			}
		}
		if entry.Href != "/interfaces" || entry.Primary != (route == "/interfaces") {
			t.Errorf("%s: interfaces root = %+v", route, entry)
		}
		var titles []string
		for _, item := range entry.Items {
			titles = append(titles, item.Title)
			want := "/interfaces/" + item.Title
			if item.Title == "topology" {
				want = "/topology"
			}
			if item.Href != want || item.Current != (route == want) {
				t.Errorf("%s: child = %+v, want href %s", route, item, want)
			}
		}
		if !slices.Equal(titles, []string{"topology", "eth0", "eth2", "eth2.1", "tailscale0"}) {
			t.Errorf("%s: interface children = %v", route, titles)
		}
		if route != "/" && !entry.Open {
			t.Errorf("%s: interfaces branch is closed", route)
		}
	}
	meta.HiddenPaths = map[string]bool{"/topology": true}
	meta.Interfaces = nil
	meta.Config = fixtureTree
	s := shellWithMeta("/interfaces", "", "", "live", "", meta)
	for _, entry := range s.Rail {
		if entry.Title == "interfaces" && len(entry.Items) != 0 {
			t.Errorf("unavailable interfaces must not be inferred from saved configuration: %+v", entry.Items)
		}
	}
}

func TestSavedBranchLinksAndScopedCommands(t *testing.T) {
	h, err := Handler()
	if err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{"/tree?node=interfaces+ethernet+eth0", "/config?node=interfaces+ethernet+eth0&tab=set"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, "/config?node=interfaces") {
			t.Fatalf("selected object links missing on %s (%d)", path, w.Code)
		}
		if strings.HasPrefix(path, "/config") && (!strings.Contains(body, "set interfaces ethernet eth0 address") || strings.Contains(body, "set system host-name")) {
			t.Fatalf("configuration inspector did not scope commands to selected branch")
		}
	}
}

func TestMissingConfigurationSelectsNearestSavedBranch(t *testing.T) {
	for _, tt := range []struct {
		meta ShellMeta
		want string
	}{
		{ShellMeta{Config: fixtureTree, SelectedNode: "interfaces ethernet eth0 vif 999"}, "interfaces ethernet eth0"},
		{ShellMeta{Live: true, RuntimeRoots: map[string]bool{"system": true}, SelectedNode: "system"}, ""},
	} {
		s := shellWithMeta("/config", "Configuration inspector", "normal", "1h", "", tt.meta)
		if !s.MissingNode || s.Node != tt.want {
			t.Errorf("missing branch %q -> %q, want %q", tt.meta.SelectedNode, s.Node, tt.want)
		}
	}
}

func TestSavedOnlyRootsStayInsideConfiguration(t *testing.T) {
	meta := ShellMeta{Live: true, Config: vyosconfig.Parse("nat {\n source {\n }\n}")}
	s := shellWithMeta("/config", "Configuration", "", "live", "", meta)
	for _, entry := range s.Rail {
		if entry.Title == "nat" {
			t.Error("configuration-only root leaked into the operational rail")
		}
	}
	meta.SelectedNode = "nat"
	s = shellWithMeta("/config", "Configuration", "", "live", "", meta)
	page, err := scopedConfigPage(s, meta)
	if err != nil || len(page.ConfigTree) != 1 || page.ConfigTree[0].Name != "source" || !page.ConfigTree[0].Block {
		t.Fatalf("saved branch missing from inspector: %+v (%v)", page.ConfigTree, err)
	}
}
