package demo

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestAttentionListsBreachedCardsCriticalFirst(t *testing.T) {
	items := attentionItems(
		[]Vital{{Title: "CPU", Value: "91 %", Status: "warning", Href: "/system"}, {Title: "Power", Value: "9 W", Status: "info"}},
		[]VitalGroup{{Vitals: []Vital{
			{Title: "DNS", Value: "No answer", Detail: "192.0.2.1", Status: "critical"},
			{Title: "NTP", Value: "Synced", Status: "ok"},
			{Title: "Reachability", Value: "Not run", Status: "unknown"},
		}}})
	if len(items) != 2 || items[0].Title != "DNS" || items[0].Text != "No answer · 192.0.2.1" || items[1].Title != "CPU" || items[1].Href != "/system" {
		t.Fatalf("attention: %+v", items)
	}
}

func TestLiftVitals(t *testing.T) {
	groups := []VitalGroup{{ID: "system", Vitals: []Vital{{Title: "Power"}, {Title: "CPU"}}}, {ID: "lan", Vitals: []Vital{{Title: "LAN hosts"}}}}
	lifted, rest := LiftVitals(groups, "CPU", "Fans", "Power")
	if len(lifted) != 2 || lifted[0].Title != "CPU" || lifted[1].Title != "Power" || len(rest) != 1 || rest[0].ID != "lan" {
		t.Fatalf("lifted %+v, rest %+v", lifted, rest)
	}
	if len(groups[0].Vitals) != 2 {
		t.Fatal("lifting must not mutate the provider's clusters")
	}
}

func TestOverviewTopSections(t *testing.T) {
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
	last := -1
	for _, marker := range []string{`id="attention-title"`, `data-ov-grid`, `class="verdict-state"`, `data-key="ov-cpu"`} {
		i := strings.Index(body, marker)
		if i <= last {
			t.Fatalf("%s is missing or out of order", marker)
		}
		last = i
	}
	// Health and ports are grid cards now, not sections of their own.
	for _, marker := range []string{`id="health-title"`, `id="ports-title"`, `class="port-strip"`} {
		if strings.Contains(body, marker) {
			t.Errorf("%s still appears above the grid", marker)
		}
	}
	for _, title := range []string{"CPU", "Temperature", "Fans", "Power"} {
		if !regexp.MustCompile(`ov-health[^"]*" data-key="ov-[a-z]+"[^>]*>(?s:.)*?<a class="vital-link" href="/system[^"]*">` + title + `</a>`).MatchString(body) {
			t.Errorf("health card %q is not a grid card linking to System", title)
		}
	}
	if !regexp.MustCompile(`<span class="status-label">(?s:.)*?Healthy</span>`).MatchString(body) {
		t.Error("a healthy health card must say Healthy")
	}
	if !regexp.MustCompile(`ov-port port-up port-fault [^"]*" data-key="ov-port:eth3"(?s:.)*?href="/interfaces/eth3`).MatchString(body) {
		t.Error("a port with errors must be marked and link to its details")
	}
	if strings.Contains(get("normal"), `id="attention-title"`) {
		t.Error("a healthy router needs no attention section")
	}
	missing := get("unavailable")
	for _, marker := range []string{`id="attention-title"`, `data-key="ov-port:`} {
		if strings.Contains(missing, marker) {
			t.Errorf("%s must be hidden without a current sample", marker)
		}
	}
}
