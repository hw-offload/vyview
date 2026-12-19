package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hw-offload/vyview/internal/collect"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/system"
)

func TestPrometheusExposition(t *testing.T) {
	store := ring.NewStore(10)
	up := 3600.0
	store.Record(time.Now(), system.Snapshot{
		UptimeSeconds: &up,
		Memory:        &system.Memory{TotalBytes: 8 << 30, AvailableBytes: 6 << 30},
		Thermals:      []system.ThermalSensor{{Name: "CPU Cluster", TempC: 51.5}},
		PowerRails:    []system.PowerSensor{{Name: "USB Power Delivery", Watts: 9.75}},
		Conntrack:     &system.ConntrackCount{Count: 42, Max: 262144},
	}, collect.InterfaceSnapshot{
		Interfaces: []collect.Interface{
			{Name: "eth0", Kind: "Ethernet", LinkUp: true, HasStats: true, Counters: collect.Counters{RxBytes: 12345, TxBytes: 6789}},
		},
	})

	rec := httptest.NewRecorder()
	Handler(store, nil).ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`vyview_thermal_celsius{sensor="CPU Cluster"} 51.50`,
		`vyview_power_watts{rail="USB Power Delivery"} 9.750`,
		`vyview_interface_up{interface="eth0",kind="Ethernet"} 1`,
		`vyview_interface_rx_bytes_total{interface="eth0"} 12345`,
		`vyview_conntrack_entries 42`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing metric %q in:\n%s", want, body)
		}
	}
}

func TestPrometheusExpositionValidFamiliesAndNoUnderflow(t *testing.T) {
	store := ring.NewStore(10)
	store.Record(time.Now(), system.Snapshot{
		Memory: &system.Memory{TotalBytes: 4 << 30, AvailableBytes: 5 << 30}, // anomalous available > total
		Thermals: []system.ThermalSensor{
			{Name: "CPU \"core\" \\0\nline", TempC: 48.0},
		},
	}, collect.InterfaceSnapshot{
		Interfaces: []collect.Interface{
			{Name: "eth0", Kind: "Ethernet", LinkUp: true, HasStats: true, Counters: collect.Counters{RxBytes: 100, TxBytes: 200}},
			{Name: "eth1", Kind: "Ethernet", LinkUp: true, HasStats: true, Counters: collect.Counters{RxBytes: 300, TxBytes: 400}},
		},
	})

	rec := httptest.NewRecorder()
	Handler(store, nil).ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	body := rec.Body.String()

	if !strings.Contains(body, `vyview_memory_bytes{state="used"} 0`) {
		t.Fatalf("memory used underflowed:\n%s", body)
	}
	// Verify metric families are contiguous (not interleaved across interfaces).
	rx0 := strings.Index(body, `vyview_interface_rx_bytes_total{interface="eth0"}`)
	rx1 := strings.Index(body, `vyview_interface_rx_bytes_total{interface="eth1"}`)
	tx0 := strings.Index(body, `vyview_interface_tx_bytes_total{interface="eth0"}`)
	if rx0 < 0 || rx1 < 0 || tx0 < 0 || !(rx0 < rx1 && rx1 < tx0) {
		t.Fatalf("metric families are interleaved (rx0=%d rx1=%d tx0=%d):\n%s", rx0, rx1, tx0, body)
	}
}
