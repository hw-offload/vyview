package demo

import (
	"encoding/json"
	"net/url"
	"testing"
)

func TestSystemThermalAveragesFollowConfiguredTemperatureUnit(t *testing.T) {
	card := RecordView{Record: Record{ThermalAveragesC: &[3]float64{0, 10, 20}}}
	for pref, want := range map[string]string{
		"":    "0 °C / 10 °C / 20 °C",
		`"c"`: "0 °C / 10 °C / 20 °C",
		`"f"`: "32 °F / 50 °F / 68 °F",
	} {
		if got := card.SystemTemperature(temperatureFahrenheit(json.RawMessage(pref))); got != want {
			t.Errorf("preference %s: got %q, want %q", pref, got, want)
		}
	}
}

func TestSystemStorageKeepsOnlySelectedHistoryPair(t *testing.T) {
	page := Page{
		Path: "/system/storage", Title: "Storage",
		Sections: []Section{{ID: "overview", Root: true, Records: []Record{
			{ID: "disk-/", Name: "/"},
			{ID: "wear-mmcblk0", Name: "eMMC wear", Status: "Warning"},
		}}},
		ResourceCharts: []Series{
			{Metric: "sys:disk:sda"}, {Metric: "sys:disk-busy:sda"},
			{Metric: "sys:disk:sdb"}, {Metric: "sys:disk-busy:sdb"},
		},
	}

	v, err := pageView(page, Shell{Live: true, RangeID: "7d"}, url.Values{"disk": {"sdb"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(v.SystemGroups) != 2 || v.SystemGroups[0].Name != "Needs attention" {
		t.Fatalf("group ordering: %+v", v.SystemGroups)
	}
	if len(v.ResourceCharts) != 2 || v.ResourceCharts[0].Metric != "sys:disk:sdb" || v.ResourceCharts[1].Metric != "sys:disk-busy:sdb" {
		t.Fatalf("selected charts: %+v", v.ResourceCharts)
	}
	if len(v.SystemDisks) != 2 || v.SystemDisks[0].Href != "/system/storage?disk=sda&range=7d" || !v.SystemDisks[1].Current {
		t.Fatalf("device navigation: %+v", v.SystemDisks)
	}
	if len(page.ResourceCharts) != 4 || page.ResourceCharts[0].Metric != "sys:disk:sda" {
		t.Fatalf("source charts were mutated: %+v", page.ResourceCharts)
	}
}

func TestSystemOSGroupsInstalledPackagesByPurpose(t *testing.T) {
	page := Page{
		Path: "/system/os", Title: "OS",
		Sections: []Section{{ID: "overview", Root: true, Records: []Record{
			{ID: "package-base-files", Name: "base-files", Category: "Linux base"},
			{ID: "package-linux-image", Name: "linux-image", Category: "Kernel"},
		}}},
	}
	v, err := pageView(page, Shell{Live: true}, url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	if len(v.SystemGroups) != 2 || v.SystemGroups[0].Name != "Linux base" || v.SystemGroups[1].Name != "Kernel" {
		t.Fatalf("OS evidence groups: %+v", v.SystemGroups)
	}
}
