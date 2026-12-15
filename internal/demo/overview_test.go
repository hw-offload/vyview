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
	order := regexp.MustCompile(`<section class="overview-cluster[^"]*" id="cluster-([a-z]+)"`).FindAllStringSubmatch(body, -1)
	var ids []string
	for _, m := range order {
		ids = append(ids, m[1])
	}
	if got := strings.Join(ids, " "); got != "wan lan services security tunnels system" {
		t.Fatalf("clusters = %q, want the six clusters in brief order", got)
	}
	for title, path := range map[string]string{
		"WAN link": "/internet", "WAN identity": "/internet", "DHCP lease": "/interfaces/eth0", "Default route": "/routing", "Reachability": "/diagnostics", "WAN load": "/internet", "Speed test": "/internet",
		"Ports": "/interfaces", "Errors &amp; drops": "/interfaces", "LAN hosts": "/clients", "Top talker": "/clients",
		"DNS": "/internet", "DHCP pools": "/services", "NTP": "/services", "Daemons": "/services", "Containers": "/containers",
		"Firewall": "/firewall", "Firewall drops": "/firewall", "Conntrack": "/conntrack", "Offload": "/dataplane", "Firewall logs": "/logs",
		"WireGuard": "/vpn/wireguard", "Routing peers": "/routing", "QoS": "/qos",
		"CPU": "/system", "Memory": "/system", "Disk": "/system", "Temperature": "/system",
	} {
		re := regexp.MustCompile(`<a class="vital-link" href="` + regexp.QuoteMeta(path) + `(\?[^"]*)?(#[a-z]+)?">` + regexp.QuoteMeta(title) + `</a>`)
		if !re.MatchString(body) {
			t.Errorf("vital %q does not link to %s", title, path)
		}
	}
	if !regexp.MustCompile(`<a class="vital-link" href="/logs\?[^"]*sources=kernel-firewall`).MatchString(body) {
		t.Error("firewall-log vital does not open the kernel-firewall log filter")
	}
	if !regexp.MustCompile(`<a class="vital-link" href="/clients\?[^"]*sel=[^"]*#details">Top talker`).MatchString(body) {
		t.Error("top talker does not open that host")
	}
	// Management by exception: only clusters with a breached card announce it.
	for _, id := range []string{"services", "tunnels"} {
		if !regexp.MustCompile(`id="cluster-` + id + `-title">[^<]*<span class="cluster-attention">1 needs attention</span>`).MatchString(body) {
			t.Errorf("cluster %s does not announce its breached card", id)
		}
	}
	if regexp.MustCompile(`id="cluster-system-title">[^<]*<span class="cluster-attention">`).MatchString(body) {
		t.Error("a healthy cluster must stay quiet")
	}
	if normal := get("normal"); strings.Contains(normal, `class="cluster-attention"`) {
		t.Error("the healthy scenario still flags a cluster")
	}
	missing := get("unavailable")
	if strings.Contains(missing, `class="vital-value">Unavailable`) || strings.Contains(missing, `id="cluster-system"`) {
		t.Error("unavailable readings must be hidden, not rendered as cards")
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
