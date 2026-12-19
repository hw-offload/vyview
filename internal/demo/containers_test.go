package demo

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hw-offload/vyview/internal/containers"
	"github.com/hw-offload/vyview/internal/vyosconfig"
)

func recordsByName(p Page) map[string]Record {
	out := map[string]Record{}
	for _, r := range p.Sections[0].Records {
		out[r.Name] = r
	}
	return out
}

func TestContainersPageFromSnapshot(t *testing.T) {
	page, ok := ContainersPage(fixtureContainers("warning"), nil, fixtureNow)
	if !ok || page.Path != ContainersPath || len(page.Sections) != 1 {
		t.Fatalf("unexpected page: ok=%v %+v", ok, page)
	}
	recs := recordsByName(page)
	for name, status := range map[string]string{
		"adguard": "Running", "homeassistant": "Unhealthy", "node-exporter": "Running", "speedtest": "Exited (1)", "unifi": "Running",
	} {
		if recs[name].Status != status {
			t.Errorf("%s status = %q, want %q", name, recs[name].Status, status)
		}
	}
	if got := page.Sections[0].Columns; len(got) != 7 || got[3] != "CPU" {
		t.Fatalf("stats columns missing: %v", got)
	}
	ad := recs["adguard"].Values
	if ad[2] != "2 d" || ad[3] != "0.4%" || ad[4] != "61 MiB" || ad[5] != "services · 172.16.10.2" || ad[6] != "53/udp" {
		t.Fatalf("unexpected adguard values: %q", ad)
	}
	if st := recs["speedtest"].Values; st[2] != "—" || st[3] != "—" {
		t.Fatalf("exited container must show no uptime or stats: %q", st)
	}
	if !strings.Contains(recs["homeassistant"].Detail, "failed 3 times") {
		t.Fatalf("health streak missing from detail: %q", recs["homeassistant"].Detail)
	}

	kpis := page.Summaries["containers"]
	want := []KPI{
		{Name: "Running", Value: "4 / 5", Status: "warning"},
		{Name: "Health checks", Value: "1 failing", Status: "warning"},
		{Name: "Exited with error", Value: "1", Status: "critical"},
		{Name: "CPU · memory", Value: "3.1% · 412 MiB", Status: "ok"},
	}
	if len(kpis) != len(want) {
		t.Fatalf("unexpected KPIs: %+v", kpis)
	}
	for i, w := range want {
		if kpis[i].Name != w.Name || kpis[i].Value != w.Value || kpis[i].Status != w.Status {
			t.Errorf("KPI %d = %+v, want %+v", i, kpis[i], w)
		}
	}

	m := page.ContainerMap
	if m == nil {
		t.Fatal("container map missing")
	}
	kinds := map[string][]string{}
	status := map[string]string{}
	for _, n := range m.Nodes {
		kinds[n.Kind] = append(kinds[n.Kind], n.Title)
		status[n.Title] = n.Status
		if n.X+n.W > m.Width || n.Y+n.H > m.Height {
			t.Errorf("node %s outside the %dx%d map", n.Title, m.Width, m.Height)
		}
	}
	if strings.Join(kinds["router"], ",") != "eth3,pod-services,host network" || strings.Join(kinds["network"], ",") != "iot,services" || len(kinds["container"]) != 5 {
		t.Fatalf("unexpected map nodes: %v", kinds)
	}
	if status["speedtest"] != "critical" || status["homeassistant"] != "warning" || status["unifi"] != "ok" {
		t.Fatalf("unexpected map statuses: %v", status)
	}
	dashed := 0
	for _, e := range m.Edges {
		if e.Dashed {
			dashed++
		}
	}
	if len(m.Edges) != 7 || dashed != 1 {
		t.Fatalf("want 2 uplinks + 4 network links + 1 dashed host link, got %d edges (%d dashed)", len(m.Edges), dashed)
	}
}

func TestContainersPageWithoutStats(t *testing.T) {
	snap := fixtureContainers("normal")
	snap.StatsAvailable = false
	for i := range snap.Containers {
		snap.Containers[i].Stats = nil
	}
	page, _ := ContainersPage(snap, nil, fixtureNow)
	if cols := page.Sections[0].Columns; len(cols) != 5 {
		t.Fatalf("unavailable stats must hide CPU and memory, got %v", cols)
	}
	for _, k := range page.Summaries["containers"] {
		if k.Name == "CPU · memory" {
			t.Fatal("CPU · memory KPI shown without stats")
		}
	}
}

func TestContainersPageConfigFallback(t *testing.T) {
	page, ok := ContainersPage(nil, fixtureTree, fixtureNow)
	if !ok || !strings.Contains(page.Source, "config.boot") {
		t.Fatalf("unexpected fallback page: ok=%v source=%q", ok, page.Source)
	}
	recs := recordsByName(page)
	if len(recs) != 5 || recs["unifi"].Status != "Configured" || recs["unifi"].Values[3] != "services · 172.16.10.3" {
		t.Fatalf("unexpected configured containers: %+v", recs)
	}
	if recs["node-exporter"].Values[3] != "host" {
		t.Fatalf("allow-host-networks not read: %q", recs["node-exporter"].Values)
	}
	if k := page.Summaries["containers"]; len(k) != 1 || k[0].Value != "5" || k[0].Status != "unknown" {
		t.Fatalf("unexpected fallback KPIs: %+v", k)
	}
	routers := map[string]string{}
	for _, n := range page.ContainerMap.Nodes {
		if n.Kind == "router" {
			routers[n.Title] = n.Detail
		}
		if n.Kind == "container" && n.Status != "unknown" {
			t.Errorf("configured container %s must have unknown status, got %q", n.Title, n.Status)
		}
	}
	if routers["eth3"] != "macvlan parent" || routers["pod-services"] != "bridge" {
		t.Fatalf("unexpected router side from config: %v", routers)
	}
	if _, ok := ContainersPage(nil, vyosconfig.Parse("system {\n host-name r1\n}"), fixtureNow); ok {
		t.Fatal("page must be absent without containers in config or Podman")
	}
	if _, ok := ContainersPage(&containers.Snapshot{}, nil, fixtureNow); ok {
		t.Fatal("page must be absent when Podman reports nothing")
	}
}

func TestContainersRouteAndNavigation(t *testing.T) {
	handler, err := Handler()
	if err != nil {
		t.Fatal(err)
	}
	get := func(target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		return rec
	}
	rec := get("/containers")
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /containers: %d", rec.Code)
	}
	for _, text := range []string{"Container map", `class="cmap"`, "pod-services", "homeassistant", "Exited (1)", `href="#icon-container"`, `title="container"  class="nav-active" aria-current="page"`} {
		if !strings.Contains(body, text) {
			t.Errorf("/containers is missing %q", text)
		}
	}
	if strings.Contains(body, `aria-label="containers"`) {
		t.Error("the container root must be the Containers view, not a parent of it")
	}
	for _, verb := range []string{"Start", "Stop", "Restart", "Remove", "exec"} {
		if strings.Contains(body, ">"+verb+"<") || strings.Contains(body, `"`+verb+`"`) {
			t.Errorf("/containers exposes a %q control", verb)
		}
	}
	if !strings.Contains(get("/containers?scenario=normal").Body.String(), `href="/containers/adguard?scenario=normal" class="cmap-link"`) {
		t.Error("map links must keep the scenario and open the container page")
	}
	if rec := get("/containers?sel=c-speedtest"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "speedtest · details") {
		t.Fatalf("container details: %d", rec.Code)
	}
	if rec := get("/containers?sel=c-missing"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown container: got %d, want 404", rec.Code)
	}
	rec = get("/containers?scenario=unavailable")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `class="cmap"`) || !strings.Contains(rec.Body.String(), "Podman not answering") {
		t.Fatalf("unavailable scenario must drop the map and say why: %d", rec.Code)
	}
	if !strings.Contains(get("/config").Body.String(), `href="/containers">Open operational view`) {
		t.Error("saved container branch should link to the Containers view")
	}
}

// routerDefaultOnly is what a router with Podman but no containers reports:
// only Podman's own default network.
func routerDefaultOnly() *containers.Snapshot {
	return &containers.Snapshot{Version: "5.8.8", StatsAvailable: true, Networks: []containers.Network{
		{Name: "podman", Driver: "bridge", Interface: "podman0", Subnets: []containers.Subnet{{Subnet: "10.88.0.0/16", Gateway: "10.88.0.1"}}},
	}}
}

func TestContainersPageAbsentWithoutContainers(t *testing.T) {
	if _, ok := ContainersPage(routerDefaultOnly(), nil, fixtureNow); ok {
		t.Fatal("Podman's default network alone must not create a Containers page")
	}
}

func TestContainersPageHidesUnusedNetworks(t *testing.T) {
	snap := routerDefaultOnly()
	snap.Networks = append(snap.Networks, containers.Network{Name: "services", Driver: "bridge", Interface: "pod-services"})
	cfg := vyosconfig.Parse("container {\n network services {\n  prefix 172.16.10.0/24\n }\n}")
	page, ok := ContainersPage(snap, cfg, fixtureNow)
	if !ok {
		t.Fatal("a configured container network should keep the page")
	}
	var nets []string
	for _, n := range page.ContainerMap.Nodes {
		if n.Kind == "network" {
			nets = append(nets, n.Title)
		}
	}
	if strings.Join(nets, ",") != "services" {
		t.Fatalf("map must show configured or used networks only, got %v", nets)
	}
	if k := page.Summaries["containers"]; len(k) != 0 {
		t.Fatalf("no containers must mean no summary cards, got %+v", k)
	}

	snap.Containers = []containers.Container{{Name: "probe", State: "running", Networks: []containers.Attachment{{Network: "podman"}}}}
	page, _ = ContainersPage(snap, cfg, fixtureNow)
	nets = nil
	for _, n := range page.ContainerMap.Nodes {
		if n.Kind == "network" {
			nets = append(nets, n.Title)
		}
	}
	if strings.Join(nets, ",") != "podman,services" {
		t.Fatalf("a used default network must stay on the map, got %v", nets)
	}
}

func TestContainersKPIsDoNotClaimUnmeasuredHealth(t *testing.T) {
	snap := &containers.Snapshot{StatsAvailable: true, Containers: []containers.Container{
		{Name: "a", State: "running", Stats: &containers.Stats{CPUPercent: 0.5, MemUsage: 1 << 20}},
		{Name: "b", State: "exited"},
	}}
	page, _ := ContainersPage(snap, nil, fixtureNow)
	kpis := map[string]KPI{}
	for _, k := range page.Summaries["containers"] {
		kpis[k.Name] = k
	}
	if h := kpis["Health checks"]; h.Value != "None defined" || h.Status != "unknown" {
		t.Fatalf("without health checks the card must not say passing: %+v", h)
	}

	snap.Containers = snap.Containers[1:]
	page, _ = ContainersPage(snap, nil, fixtureNow)
	for _, k := range page.Summaries["containers"] {
		if k.Name == "CPU · memory" {
			t.Fatalf("CPU · memory must be hidden with nothing running: %+v", k)
		}
	}
}

func TestContainersNormalScenarioHealth(t *testing.T) {
	page, _ := ContainersPage(fixtureContainers("normal"), nil, fixtureNow)
	for _, k := range page.Summaries["containers"] {
		if k.Name == "Health checks" && (k.Value != "Passing" || k.Detail != "2 of 2 passing" || k.Status != "ok") {
			t.Fatalf("unexpected health card: %+v", k)
		}
	}
}

func TestContainersPageDescription(t *testing.T) {
	page, _ := ContainersPage(fixtureContainers("normal"), nil, fixtureNow)
	if page.Description != "Podman containers from the VyOS container configuration, with their networks and published ports · read-only" {
		t.Fatalf("unexpected description: %q", page.Description)
	}
}

func TestContainersStateWithoutPodmanStatusText(t *testing.T) {
	// Podman 5.8 leaves Status empty in the container list.
	snap := &containers.Snapshot{Containers: []containers.Container{
		{Name: "hello", State: "running", StartedAt: fixtureNow.Add(-22 * time.Second)},
		{Name: "job", State: "exited", ExitCode: 2, ExitedAt: fixtureNow.Add(-3 * time.Hour)},
		{Name: "done", State: "exited", ExitedAt: fixtureNow.Add(-50 * time.Hour)},
		{Name: "web", State: "running", Status: "Up 2 days (healthy)", StartedAt: fixtureNow.Add(-49 * time.Hour)},
	}}
	page, _ := ContainersPage(snap, nil, fixtureNow)
	recs := recordsByName(page)
	for name, want := range map[string]string{
		"hello": "Up 22 s",
		"job":   "Exited (2) 3 h ago",
		"done":  "Exited (0) 2 d ago",
		"web":   "Up 2 days (healthy)",
	} {
		if got := recs[name].Values[1]; got != want {
			t.Errorf("%s state = %q, want %q", name, got, want)
		}
	}
}

func TestHasContainersMatchesPage(t *testing.T) {
	cfg := vyosconfig.Parse("container {\n network services {\n  prefix 172.16.10.0/24\n }\n}")
	for name, tc := range map[string]struct {
		snap *containers.Snapshot
		cfg  *vyosconfig.Node
	}{
		"default network only": {routerDefaultOnly(), nil},
		"configured network":   {routerDefaultOnly(), cfg},
		"fixture":              {fixtureContainers("warning"), nil},
		"config fallback":      {nil, fixtureTree},
		"nothing":              {nil, nil},
	} {
		_, page := ContainersPage(tc.snap, tc.cfg, fixtureNow)
		if got := HasContainers(tc.snap, tc.cfg); got != page {
			t.Errorf("%s: HasContainers = %v, ContainersPage = %v", name, got, page)
		}
	}
}
