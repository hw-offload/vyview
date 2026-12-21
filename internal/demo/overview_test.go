package demo

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestOverviewClustersLinkToDeepDives(t *testing.T) {
	h, err := Handler()
	if err != nil {
		t.Fatal(err)
	}
	get := func(scenario string) string {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/?scenario="+scenario, nil))
		return rec.Body.String()
	}
	body := get("warning")
	for _, marker := range []string{`class="overview-grid"`, `class="overview-roots"`} {
		if strings.Contains(body, marker) {
			t.Errorf("legacy panels still appear after the vital clusters: %s", marker)
		}
	}
	// Without a saved layout the grid starts with the verdict and health row and two rows
	// of ports; then each cluster starts a new row unless it fits on the last one.
	var ids []string
	for _, m := range regexp.MustCompile(`class="vital vital-[a-z]+ ov-card[^"]* (ovc-c\d+ ovc-r\d+)[^"]*" data-key="ov-([a-z0-9:-]+)"`).FindAllStringSubmatch(body, -1) {
		ids = append(ids, m[2]+"@"+m[1])
	}
	if got := strings.Join(ids[:6], " "); got != "cpu@ovc-c3 ovc-r1 temperature@ovc-c4 ovc-r1 fans@ovc-c5 ovc-r1 power@ovc-c6 ovc-r1 port:eth0@ovc-c1 ovc-r2 port:eth1@ovc-c2 ovc-r2" {
		t.Fatalf("grid starts %q", got)
	}
	if !strings.Contains(body, `ovc-c1 ovc-r4" data-key="ov-wan-link"`) {
		t.Error("the vitals do not start below the two port rows")
	}
	if !strings.Contains(body, `ovc-c1 ovc-r6" data-key="ov-errors-drops"`) {
		t.Error("Interfaces & LAN does not start its own row when it does not fit on the last one")
	}
	if !strings.Contains(body, `data-store="local"`) {
		t.Error("an anonymous view must keep its layout in the browser")
	}
	for title, path := range map[string]string{
		"WAN link": "/internet", "WAN identity": "/internet", "DHCP lease": "/interfaces/eth0", "Default route": "/routing", "Reachability": "/diagnostics", "WAN load": "/internet", "Speed test": "/internet",
		"Errors &amp; drops": "/interfaces", "LAN hosts": "/clients", "Top talker": "/clients",
		"DNS": "/internet", "DHCP pools": "/clients", "NTP": "/services", "Daemons": "/services", "Containers": "/containers",
		"Firewall": "/firewall", "Firewall drops": "/firewall", "Conntrack": "/conntrack", "Offload": "/dataplane", "Firewall logs": "/logs",
		"WireGuard": "/vpn/wireguard", "Routing peers": "/routing", "QoS": "/qos",
		"Memory": "/system", "Disk": "/system",
	} {
		re := regexp.MustCompile(`<a class="vital-link" href="` + regexp.QuoteMeta(path) + `(\?[^"]*)?(#[a-z]+)?">` + regexp.QuoteMeta(title) + `</a>`)
		if !re.MatchString(body) {
			t.Errorf("vital %q does not link to %s", title, path)
		}
	}
	if !regexp.MustCompile(`<a class="vital-link" href="/clients\?[^"]*tab=leases[^"]*">DHCP pools`).MatchString(body) {
		t.Error("DHCP pools vital does not open the Leases tab")
	}
	if !regexp.MustCompile(`<a class="vital-link" href="/logs\?[^"]*sources=kernel-firewall`).MatchString(body) {
		t.Error("firewall-log vital does not open the kernel-firewall log filter")
	}
	if !regexp.MustCompile(`<a class="vital-link" href="/clients\?[^"]*sel=[^"]*#details">Top talker`).MatchString(body) {
		t.Error("top talker does not open that host")
	}
	if !strings.Contains(body, `class="attention-card status-warning"`) {
		t.Error("breached cards must still be listed under Needs attention")
	}
	missing := get("unavailable")
	if strings.Contains(missing, `class="vital-value">Unavailable`) || !strings.Contains(missing, `ov-card is-locked" data-key="ov-memory"`) {
		t.Error("unavailable readings must stay off the grid and be locked in the stack")
	}
	if !regexp.MustCompile(`<a class="vital-link" href="/internet[^"]*">WAN link</a>`).MatchString(missing) {
		t.Error("the WAN link card must explain an unidentified WAN rather than disappear")
	}
}

func TestResolveVitalLinksHonoursHiddenPages(t *testing.T) {
	groups := []VitalGroup{{ID: "security", Vitals: []Vital{
		{Title: "Conntrack", Path: "/conntrack", Fallback: "/system"},
		{Title: "Offload", Path: "/dataplane"},
		{Title: "Firewall logs", Link: "/logs-firewall"},
	}}}
	out := resolveVitalLinks(groups, map[string]bool{"/conntrack": true, "/dataplane": true},
		func(p string, _ ...string) string { return p + "?x" }, map[string]string{"/logs-firewall": "/logs?sources=kernel-firewall"})
	got := []string{out[0].Vitals[0].Href, out[0].Vitals[1].Href, out[0].Vitals[2].Href}
	if strings.Join(got, " ") != "/system?x  /logs?sources=kernel-firewall" {
		t.Fatalf("hrefs = %q: hidden pages fall back or drop the link", got)
	}
	if groups[0].Vitals[0].Href != "" {
		t.Fatal("resolving links must not mutate the provider's clusters")
	}
}

func TestOverviewFixtureEvidence(t *testing.T) {
	h, err := Handler()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		scenario, verdict string
	}{{"warning", "Degraded"}, {"normal", "Healthy"}, {"unavailable", "Unknown"}} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/?scenario="+tc.scenario, nil))
		body := rec.Body.String()
		if !strings.Contains(body, `<strong class="verdict-state">`+tc.verdict+`</strong>`) {
			t.Errorf("%s: expected a %s verdict", tc.scenario, tc.verdict)
		}
		if tc.scenario == "unavailable" {
			if !strings.Contains(body, `href="/diagnostics`) || !strings.Contains(body, "No current fixture sample is available.") {
				t.Errorf("unknown verdict lacks an actionable reason: %s", body)
			}
		} else if !strings.Contains(body, `class="vital-value">12,400</p>`) || !strings.Contains(body, `sources=kernel-firewall`) {
			t.Errorf("%s: missing linked firewall summary", tc.scenario)
		}
	}
}
