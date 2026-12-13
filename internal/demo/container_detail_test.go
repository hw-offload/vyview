package demo

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mihakralj/vyview/internal/containers"
	"github.com/mihakralj/vyview/internal/vyosconfig"
)

func sectionByID(p Page, id string) Section {
	for _, s := range p.Sections {
		if s.ID == id {
			return s
		}
	}
	return Section{}
}

func recordNamed(s Section, name string) Record {
	for _, r := range s.Records {
		if r.Name == name {
			return r
		}
	}
	return Record{}
}

func TestContainerDetailTabs(t *testing.T) {
	page, ok := ContainerDetailPage(fixtureContainers("warning"), fixtureTree, "homeassistant", fixtureNow)
	if !ok {
		t.Fatal("homeassistant detail page missing")
	}
	if page.Path != "/containers/homeassistant" || page.Title != "homeassistant" {
		t.Fatalf("unexpected page identity: %q %q", page.Path, page.Title)
	}
	var tabs []string
	for _, s := range page.Sections {
		tabs = append(tabs, s.ID)
	}
	if got := strings.Join(tabs, ","); got != "overview,network,storage,security,config,logs" {
		t.Fatalf("tabs = %s", got)
	}

	overview := sectionByID(page, "overview")
	if r := recordNamed(overview, "State"); r.Status != "Unhealthy" {
		t.Errorf("state row: %+v", r)
	}
	if r := recordNamed(overview, "Health"); r.Status != "Unhealthy" || !strings.Contains(r.Values[0], "3 times") {
		t.Errorf("health row: %+v", r)
	}
	if r := recordNamed(overview, "Memory"); r.Values[0] != "287 MiB of 8 GiB" {
		t.Errorf("memory row: %+v", r)
	}
	if kpis := page.Summaries["overview"]; len(kpis) != 4 || kpis[0].Value != "Unhealthy" || kpis[0].Status != "warning" {
		t.Errorf("overview KPIs: %+v", kpis)
	}

	if r := recordNamed(sectionByID(page, "network"), "iot"); r.Status != "Attached" || r.Values[0] != "192.168.50.20" || !strings.Contains(r.Values[1], "macvlan on eth3") {
		t.Errorf("network row: %+v", r)
	}

	storage := sectionByID(page, "storage")
	if r := recordNamed(storage, "/media"); r.Status != "Read-only" || r.Values[0] != "volume" || r.Values[1] != "ha-media" {
		t.Errorf("storage row: %+v", r)
	}
	if r := recordNamed(storage, "/config"); r.Status != "Read-write" || r.Values[1] != "—" {
		t.Errorf("bind mount row: %+v", r)
	}

	security := sectionByID(page, "security")
	if r := recordNamed(security, "Privileged mode"); r.Status != "Off" {
		t.Errorf("privileged row: %+v", r)
	}
	if r := recordNamed(security, "Added capabilities"); r.Status != "1" || r.Values[0] != "CAP_NET_RAW" {
		t.Errorf("capabilities row: %+v", r)
	}
	if r := recordNamed(security, "User"); r.Status != "Image default" {
		t.Errorf("user row: %+v", r)
	}

	config := sectionByID(page, "config")
	if r := recordNamed(config, "image"); r.Status != "Set" || r.Values[0] != "ghcr.io/home-assistant/home-assistant:2026.1" {
		t.Errorf("config image row: %+v", r)
	}
	secret := recordNamed(config, "environment MQTT_PASSWORD value")
	if secret.Status != "Redacted" || secret.Values[0] != vyosconfig.RedactedValue {
		t.Errorf("secret environment value must be redacted: %+v", secret)
	}
	if r := recordNamed(config, "environment TZ value"); r.Values[0] != "Europe/Amsterdam" {
		t.Errorf("plain environment value: %+v", r)
	}

	logs := sectionByID(page, "logs")
	if len(logs.Records) != 3 || logs.Records[2].Status != "stderr" || !strings.Contains(logs.Records[2].Values[0], "health check") {
		t.Errorf("logs: %+v", logs.Records)
	}
	for _, s := range page.Sections {
		for _, r := range s.Records {
			if strings.Contains(r.Detail+strings.Join(r.Values, " "), "SUPER-SECRET") {
				t.Fatalf("secret leaked in %s/%s", s.ID, r.Name)
			}
		}
	}
}

func TestContainerDetailFallbacks(t *testing.T) {
	if _, ok := ContainerDetailPage(fixtureContainers("normal"), fixtureTree, "missing", fixtureNow); ok {
		t.Fatal("unknown container must have no page")
	}
	page, ok := ContainerDetailPage(nil, fixtureTree, "adguard", fixtureNow)
	if !ok {
		t.Fatal("configured container must have a page while Podman is not answering")
	}
	if r := recordNamed(sectionByID(page, "overview"), "State"); r.Status != "Configured" {
		t.Errorf("configured state: %+v", r)
	}
	for _, id := range []string{"storage", "security", "logs"} {
		if n := len(sectionByID(page, id).Records); n != 0 {
			t.Errorf("%s must be empty without Podman, got %d rows", id, n)
		}
	}
	if len(sectionByID(page, "config").Records) == 0 {
		t.Error("config tab must still show the saved configuration")
	}

	snap := fixtureContainers("normal")
	snap.Containers[0].Logs, snap.Containers[0].LogsAvailable = nil, true
	page, _ = ContainerDetailPage(snap, nil, "adguard", fixtureNow)
	if len(sectionByID(page, "logs").Records) != 0 || len(sectionByID(page, "config").Records) != 0 {
		t.Error("empty logs and missing configuration must give empty tabs")
	}
	if !strings.Contains(page.Description, "cannot start, stop or change") {
		t.Errorf("read-only notice missing: %q", page.Description)
	}
	exited := containers.Container{Name: "x", State: "exited", ExitCode: 1, ExitedAt: fixtureNow.Add(-time.Hour)}
	page, _ = ContainerDetailPage(&containers.Snapshot{CollectedAt: fixtureNow, Containers: []containers.Container{exited}}, nil, "x", fixtureNow)
	if r := recordNamed(sectionByID(page, "overview"), "Exit code"); r.Values[0] != "1" {
		t.Errorf("exit code row: %+v", r)
	}
}

func TestContainerDetailRoutes(t *testing.T) {
	handler, err := Handler()
	if err != nil {
		t.Fatal(err)
	}
	get := func(target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		return rec
	}
	rec := get("/containers/homeassistant?tab=logs")
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("GET detail: %d", rec.Code)
	}
	for _, text := range []string{">Overview<", ">Network<", ">Storage<", ">Security<", ">Config<", ">Logs<", "Health check failed", `aria-current="page"><span class="nav-label">containers</span>`} {
		if !strings.Contains(body, text) {
			t.Errorf("detail page is missing %q", text)
		}
	}
	if rec := get("/containers/missing"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown container: %d", rec.Code)
	}
	list := get("/containers?scenario=normal").Body.String()
	for _, href := range []string{`href="/containers/adguard?scenario=normal"`} {
		if !strings.Contains(list, href) {
			t.Errorf("/containers must link to %s", href)
		}
	}
}
