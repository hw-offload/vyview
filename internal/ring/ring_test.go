package ring

import (
	"encoding/json"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hw-offload/vyview/internal/collect"
	"github.com/hw-offload/vyview/internal/smooth"
	"github.com/hw-offload/vyview/internal/storage"
	"github.com/hw-offload/vyview/internal/system"
)

func TestThermalAveragesUseWindowedPeakSamplesAndMissingFlags(t *testing.T) {
	store := NewStore(6)
	now := time.Now()
	record := func(age time.Duration, sensors ...system.ThermalSensor) {
		store.Record(now.Add(-age), system.Snapshot{Thermals: sensors}, collect.InterfaceSnapshot{})
	}
	record(20*time.Minute, system.ThermalSensor{TempC: 100})
	record(16*time.Minute, system.ThermalSensor{TempC: 100})
	record(15*time.Minute, system.ThermalSensor{TempC: 20})
	record(5*time.Minute, system.ThermalSensor{TempC: 10})
	record(time.Minute, system.ThermalSensor{TempC: 2}, system.ThermalSensor{TempC: 6})
	record(30 * time.Second)
	record(0, system.ThermalSensor{TempC: 0})

	if avg, ok := store.ThermalAverages(now); !ok || avg != [3]float64{3, 16.0 / 3, 9} {
		t.Fatalf("thermal averages = %v, %v", avg, ok)
	}
	record(-time.Second)
	if _, ok := store.ThermalAverages(now.Add(time.Second)); ok {
		t.Fatal("historical averages remained visible after losing the current sensors")
	}
}

func TestCurrentReadingsDisappearAndRequireFreshBaseline(t *testing.T) {
	store := NewStore(10)
	start := time.Now()
	for i, available := range []bool{true, true, false, true, true} {
		var sys system.Snapshot
		var net collect.InterfaceSnapshot
		if available {
			sys.CPUs = []system.CPUStat{{Name: "cpu", Idle: uint64(100 + i*10)}}
			net.Interfaces = []collect.Interface{{Name: "eth0", Kind: "Ethernet", HasStats: true}}
		}
		store.Record(start.Add(time.Duration(i)*time.Second), sys, net)
		snap, _ := store.Latest()
		want := i == 1 || i == 4
		if snap.HasCPU != want || snap.Rates["eth0"].HasRate != want || snap.HasThroughput != want {
			t.Errorf("sample %d: CPU=%v, interface=%v, aggregate=%v; want %v", i, snap.HasCPU, snap.Rates["eth0"].HasRate, snap.HasThroughput, want)
		}
		tick, _ := store.LatestTick()
		_, hasInterface := tick.Metrics["iface:eth0"]
		if hasInterface != want {
			t.Errorf("sample %d: stale streaming interface reading: %v", i, hasInterface)
		}
	}
}

func TestStoreRatesDeltasWrapAndSpark(t *testing.T) {
	store := NewStore(10)
	t0 := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

	makeSys := func(cpuIdle, core0Idle, core1Idle uint64) system.Snapshot {
		return system.Snapshot{
			Hostname: "vyos-test",
			Memory:   &system.Memory{TotalBytes: 8 << 30, AvailableBytes: 6 << 30},
			CPUs: []system.CPUStat{
				{Name: "cpu", User: 100, Idle: cpuIdle},
				{Name: "cpu0", User: 50, Idle: core0Idle},
				{Name: "cpu1", User: 50, Idle: core1Idle},
			},
		}
	}
	makeNet := func(rxB, txB, rxP, txP, rxE, rxD uint64) collect.InterfaceSnapshot {
		return collect.InterfaceSnapshot{
			Interfaces: []collect.Interface{
				{
					Name:     "eth3",
					HasStats: true,
					Counters: collect.Counters{
						RxBytes:   rxB,
						TxBytes:   txB,
						RxPackets: rxP,
						TxPackets: txP,
						RxErrors:  rxE,
						RxDropped: rxD,
					},
				},
			},
		}
	}

	// First sample establishes baseline (no rate yet).
	store.Record(t0, makeSys(900, 450, 450), makeNet(1000, 500, 10, 5, 0, 0))
	snap, ok := store.Latest()
	if !ok || snap.Rates["eth3"].HasRate {
		t.Fatalf("expected baseline without rate yet: ok=%v rates=%+v", ok, snap.Rates)
	}

	// Second sample 1s later: +125,000 bytes RX = 1,000,000 bps (1 Mb/s), +2 rx errors.
	sys1 := system.Snapshot{
		Hostname: "vyos-test",
		Memory:   &system.Memory{TotalBytes: 8 << 30, AvailableBytes: 6 << 30},
		CPUs: []system.CPUStat{
			{Name: "cpu", User: 120, Idle: 980},
			{Name: "cpu0", User: 65, Idle: 485},
			{Name: "cpu1", User: 55, Idle: 495},
		},
	}
	store.Record(t0.Add(time.Second), sys1, makeNet(126000, 25500, 110, 55, 2, 1))
	snap, ok = store.Latest()
	if !ok {
		t.Fatal("expected snapshot")
	}
	r := snap.Rates["eth3"]
	if !r.HasRate || math.Abs(r.RxBps-1_000_000) > 1 || math.Abs(r.TxBps-200_000) > 1 {
		t.Fatalf("unexpected rates: %+v", r)
	}
	if r.RxErrWin != 2 || r.RxDropWin != 1 {
		t.Fatalf("unexpected window faults: %+v", r)
	}
	if !snap.HasCPU || math.Abs(snap.CPUTotal-20.0) > 0.1 || len(snap.CPUCores) != 2 {
		t.Fatalf("unexpected CPU: has=%v total=%.2f cores=%v", snap.HasCPU, snap.CPUTotal, snap.CPUCores)
	}

	// Counter reset (curr < prev) must yield 0 delta without underflow.
	store.Record(t0.Add(2*time.Second), sys1, makeNet(100, 100, 1, 1, 0, 0))
	snap, _ = store.Latest()
	if snap.Rates["eth3"].RxBps != 0 || snap.Rates["eth3"].TxBps != 0 {
		t.Fatalf("expected 0 bps on counter reset, got %+v", snap.Rates["eth3"])
	}

	// Push more samples past ring capacity (10) and verify downsampling to 4 buckets.
	rxB := uint64(100)
	for i := 3; i <= 15; i++ {
		rxB += 50000
		store.Record(t0.Add(time.Duration(i)*time.Second), sys1, makeNet(rxB, rxB/2, uint64(i*10), uint64(i*5), 0, 0))
	}
	rxBars, txBars := store.InterfaceSpark("eth3", 4)
	if len(rxBars) != 4 || len(txBars) != 4 {
		t.Fatalf("expected 4 spark bars, got rx=%v tx=%v", rxBars, txBars)
	}
	if rxBars[3] != 400 || txBars[3] != 200 { // 50kB/s = 400 kbps
		t.Fatalf("expected 400/200 kbps bars, got %d/%d", rxBars[3], txBars[3])
	}
}

func TestLatestCarriesRollingRatesFaultWindowAndCoreSoftIRQ(t *testing.T) {
	store := NewStore(100)
	t0 := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	var rx, softirq, total uint64
	for i := 0; i <= 40; i++ {
		// Ten seconds at 8 Mb/s follow thirty at 0.8 Mb/s, so the two windows differ.
		if i > 30 {
			rx += 1_000_000
		} else if i > 0 {
			rx += 100_000
		}
		softirq += 60
		total += 100
		sys := system.Snapshot{CPUs: []system.CPUStat{
			{Name: "cpu", SoftIRQ: softirq / 2, Idle: total - softirq/2},
			{Name: "cpu0", SoftIRQ: softirq, Idle: total - softirq},
			{Name: "cpu1", Idle: total},
		}}
		net := collect.InterfaceSnapshot{Interfaces: []collect.Interface{{Name: "eth0", HasStats: true, Counters: collect.Counters{RxBytes: rx}}}}
		store.Record(t0.Add(time.Duration(i)*time.Second), sys, net)
	}
	snap, _ := store.Latest()
	r := snap.Rates["eth0"]
	if math.Abs(r.RxBps10-8_000_000) > 1 || math.Abs(r.RxBps30-(10*8_000_000+20*800_000)/30.0) > 1 {
		t.Fatalf("rolling RX = %.0f (10 s), %.0f (30 s)", r.RxBps10, r.RxBps30)
	}
	if r.Window != 40*time.Second {
		t.Fatalf("fault window = %v, want the time covered by rated samples (40s)", r.Window)
	}
	if len(snap.CoreSoftIRQ) != 2 || math.Abs(snap.CoreSoftIRQ[0]-60) > 0.1 || snap.CoreSoftIRQ[1] != 0 {
		t.Fatalf("per-core softirq = %v, want [60 0]", snap.CoreSoftIRQ)
	}
}

func TestStorePersistsMinuteRollupsAcrossRestart(t *testing.T) {
	ringPath := filepath.Join(t.TempDir(), "vyview.ring")
	rf, err := storage.Open(storage.Options{Path: ringPath, Profile: storage.ProfileLean, T2Slots: 16, SkipSpaceCheck: true})
	if err != nil {
		t.Fatal(err)
	}

	store := NewStore(60)
	store.AttachStorage(rf, "")

	now := time.Now().UTC().Truncate(time.Minute)
	t0 := now.Add(-2 * time.Minute)
	makeNet := func(rxB, txB uint64) collect.InterfaceSnapshot {
		return collect.InterfaceSnapshot{
			Interfaces: []collect.Interface{{
				Name: "eth3", HasStats: true,
				Counters: collect.Counters{RxBytes: rxB, TxBytes: txB},
			}},
		}
	}
	sys := system.Snapshot{Memory: &system.Memory{TotalBytes: 8 << 30, AvailableBytes: 6 << 30}}

	// Minute 1 baseline + rate
	store.Record(t0, sys, makeNet(0, 0))
	store.Record(t0.Add(time.Second), sys, makeNet(125_000, 62_500))
	// Minute 2 triggers flush of Minute 1
	store.Record(t0.Add(time.Minute), sys, makeNet(250_000, 125_000))
	store.Record(t0.Add(time.Minute+time.Second), sys, makeNet(500_000, 250_000))
	if err := store.FlushStorage(); err != nil {
		t.Fatal(err)
	}
	if err := rf.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen in a brand new empty RAM Store and confirm persisted 24h series is available immediately!
	rf2, err := storage.Open(storage.Options{Path: ringPath, Profile: storage.ProfileLean, T2Slots: 16, SkipSpaceCheck: true})
	if err != nil {
		t.Fatal(err)
	}
	defer rf2.Close()

	store2 := NewStore(60)
	store2.AttachStorage(rf2, "")
	pts := store2.InterfaceSeriesRange("eth3", "24h", 12)
	if len(pts) < 2 {
		t.Fatalf("expected >= 2 persisted points after restart, got %d", len(pts))
	}
}

func TestTotalInterfacesSumNoDoubleCount(t *testing.T) {
	store := NewStore(60)
	t0 := time.Now().UTC().Add(-4 * time.Second)

	snapAt := func(rx0, tx0, rx3, tx3 uint64) collect.InterfaceSnapshot {
		return collect.InterfaceSnapshot{
			Interfaces: []collect.Interface{
				{Name: "eth0", Kind: "Ethernet", HasStats: true, Counters: collect.Counters{RxBytes: rx0, TxBytes: tx0}},
				{Name: "eth3", Kind: "Ethernet", HasStats: true, Counters: collect.Counters{RxBytes: rx3, TxBytes: tx3}},
				// VLAN subinterface, bridge, WireGuard overlay, and loopback must NOT double-count physical NICs.
				{Name: "eth3.10", Kind: "VLAN", Parent: "eth3", HasStats: true, Counters: collect.Counters{RxBytes: rx3, TxBytes: tx3}},
				{Name: "br0", Kind: "Bridge", HasStats: true, Counters: collect.Counters{RxBytes: rx0 + rx3, TxBytes: tx0 + tx3}},
				{Name: "wg0", Kind: "WireGuard", HasStats: true, Counters: collect.Counters{RxBytes: rx3 / 2, TxBytes: tx3 / 2}},
				{Name: "lo", Kind: "Loopback", HasStats: true, Counters: collect.Counters{RxBytes: 999999, TxBytes: 999999}},
			},
		}
	}

	store.Record(t0, system.Snapshot{}, snapAt(0, 0, 0, 0))
	// +1s: eth0 rx=1000B (8000 bps), tx=2000B (16000 bps); eth3 rx=3000B (24000 bps), tx=4000B (32000 bps)
	store.Record(t0.Add(1*time.Second), system.Snapshot{}, snapAt(1000, 2000, 3000, 4000))
	store.Record(t0.Add(2*time.Second), system.Snapshot{}, snapAt(2000, 4000, 6000, 8000))

	tick, ok := store.LatestTick()
	if !ok {
		t.Fatal("expected LatestTick")
	}
	got, ok := tick.Metrics["iface:all"]
	if !ok || len(got) != 2 {
		t.Fatalf("expected iface:all in LatestTick, got %#v", tick.Metrics["iface:all"])
	}
	// Order is [TX, RX]: TX = 16000 + 32000 = 48000 bps, RX = 8000 + 24000 = 32000 bps.
	if got[0] != 48000 || got[1] != 32000 {
		t.Fatalf("iface:all tick mismatch: got TX=%v RX=%v, want TX=48000 RX=32000", got[0], got[1])
	}

	col, ok := store.QueryColumnar("iface:all", "live")
	if !ok || col.Mode != "btop" || len(col.Timestamps) != 2 || len(col.Values) != 2 {
		t.Fatalf("unexpected QueryColumnar(iface:all): ok=%v %#v", ok, col)
	}
	if col.Values[0][1] != 48000 || col.Values[1][1] != 32000 {
		t.Fatalf("iface:all columnar mismatch: got TX=%v RX=%v, want TX=48000 RX=32000", col.Values[0][1], col.Values[1][1])
	}
}

func TestSpeedtestSeriesJoinsProviderTestsAndJMAAverages(t *testing.T) {
	store := NewStore(10)
	nan := math.NaN()
	now := time.Now().UTC().Truncate(time.Minute)
	at := func(h int) time.Time { return now.Add(time.Duration(h) * time.Hour) }
	// Before the 24 h window: feeds the averages, but is not drawn as a dot.
	store.RecordSpeedtest(SpeedPoint{At: at(-30), Providers: []ProviderSpeed{{Name: "ookla", DownBps: 2e9, UpBps: 1e9, LatencyMs: 6, JitterMs: 1}}})
	store.RecordSpeedtest(SpeedPoint{At: at(-20), Providers: []ProviderSpeed{{Name: "ookla", DownBps: 4e9, UpBps: 3e9, LatencyMs: 4, JitterMs: 0.5}}})
	store.RecordSpeedtest(SpeedPoint{At: at(-2), Providers: []ProviderSpeed{{Name: "fast", DownBps: 5e9, UpBps: nan, LatencyMs: 8, JitterMs: nan}}})

	col := store.SpeedtestSeries("live")
	if col.Metric != "wan:speedtest" || col.Mode != "speed" || col.WindowSec != 86400 {
		t.Fatalf("series = %+v", col)
	}
	if len(col.Timestamps) != 2 || col.Timestamps[0] != float64(at(-20).Unix()) || col.Timestamps[1] != float64(at(-2).Unix()) {
		t.Fatalf("one row per test in the window: %v", col.Timestamps)
	}
	idx := map[string]int{}
	for i, m := range col.Series {
		idx[m.Label] = i
	}
	val := func(label string, row int) *float64 {
		i, ok := idx[label]
		if !ok {
			t.Fatalf("no series %q in %+v", label, col.Series)
		}
		return col.Values[i][row]
	}
	// Each average is JMA(10) over every usable reading up to its test, oldest
	// first, so the -30 h test still feeds it after leaving the 24 h window.
	jma := func(values ...float64) [2]float64 {
		j, err := smooth.NewJMA(10, 0)
		if err != nil {
			t.Fatal(err)
		}
		var out [2]float64
		for i, v := range values {
			got, err := j.Update(v)
			if err != nil {
				t.Fatal(err)
			}
			if i >= len(values)-2 {
				out[i-(len(values)-2)] = got
			}
		}
		return out
	}
	for label, want := range map[string][2]float64{
		"Download average": jma(2e9, 4e9, 5e9),
		"Upload average":   {jma(1e9, 3e9)[1], jma(1e9, 3e9)[1]}, // fast reported no upload
		"Ping average":     jma(6, 4, 8),
		"Jitter average":   {jma(1, 0.5)[1], jma(1, 0.5)[1]},
	} {
		for row := range 2 {
			if v := val(label, row); v == nil || math.Abs(*v-want[row]) > 1e-6*math.Max(1, math.Abs(want[row])) {
				t.Fatalf("%s row %d = %v, want %v", label, row, v, want[row])
			}
		}
	}
	if v := val("Download average", 1); math.Abs(*v-4.5e9) < 1 {
		t.Fatal("download average is still the arithmetic mean of the trailing 24 h")
	}
	if v := val("ookla download", 0); v == nil || *v != 4e9 || val("ookla download", 1) != nil {
		t.Fatalf("a provider's dot sits only on its own test row")
	}
	if v := val("fast ping", 1); v == nil || *v != 8 {
		t.Fatalf("fast ping = %v", v)
	}
	if _, ok := idx["fast upload"]; ok {
		t.Fatal("a provider series with no value in the window is omitted")
	}
	ookla, ping := col.Series[idx["ookla upload"]], col.Series[idx["Ping average"]]
	if ookla.Style != "markers" || ookla.Legend != "ookla" || ookla.Unit != "bps" {
		t.Fatalf("upload dot meta = %+v", ookla)
	}
	if ping.Scale != "ms" || ping.Unit != "ms" || !ping.Headline || ping.Style != "" {
		t.Fatalf("ping average meta = %+v", ping)
	}
	// Every provider reading is drawn as the same filled circle.
	if meta, _ := json.Marshal(col.Series); strings.Contains(string(meta), `"shape"`) || strings.Contains(string(meta), `"hollow"`) {
		t.Fatalf("provider dots must not vary by shape or fill: %s", meta)
	}
}

func TestSpeedtestSeriesWithoutTests(t *testing.T) {
	store := NewStore(10)
	col := store.SpeedtestSeries("7d")
	if col.WindowSec != 7*86400 || len(col.Timestamps) != 0 || len(col.Values) != 4 || col.EmptyText == "" {
		t.Fatalf("empty series = %+v", col)
	}
}

func TestProviderSpeedHistoryKeepsNewestAvailablePoints(t *testing.T) {
	store := NewStore(10)
	base := time.Now().UTC().Add(-10 * time.Hour)
	for i := 0; i < 5; i++ {
		run := SpeedPoint{At: base.Add(time.Duration(i) * time.Hour), DownBps: math.NaN(), UpBps: math.NaN(), LatencyMs: math.NaN()}
		run.Providers = []ProviderSpeed{{Name: "ookla", DownBps: float64(i+1) * 1e8, UpBps: 5e7}}
		if i%2 == 0 {
			run.Providers = append(run.Providers, ProviderSpeed{Name: "fast", DownBps: 9e8, UpBps: math.NaN()})
		}
		store.RecordSpeedtest(run)
	}

	hist := store.ProviderSpeedHistory([]string{"ookla", "fast", "mlab"}, 3)
	ookla := hist["ookla"]
	if len(ookla) != 3 || ookla[0].DownBps != 3e8 || ookla[2].DownBps != 5e8 || ookla[2].UpBps != 5e7 {
		t.Fatalf("ookla must keep its newest 3 points, oldest first: %+v", ookla)
	}
	fast := hist["fast"]
	if len(fast) != 3 || !math.IsNaN(fast[0].UpBps) || fast[0].DownBps != 9e8 {
		t.Fatalf("fast has a download only, runs without it are skipped: %+v", fast)
	}
	if len(hist["mlab"]) != 0 {
		t.Fatalf("provider without results = %+v", hist["mlab"])
	}
}

func TestLoadSpeedHistoryRestoresEveryProviderMetric(t *testing.T) {
	ringPath := filepath.Join(t.TempDir(), "vyview.ring")
	open := func() *storage.RingFile {
		rf, err := storage.Open(storage.Options{Path: ringPath, Profile: storage.ProfileLean, T2Slots: 64, SkipSpaceCheck: true})
		if err != nil {
			t.Fatal(err)
		}
		return rf
	}
	rf := open()
	store := NewStore(60)
	store.AttachStorage(rf, "")
	now := time.Now().UTC().Truncate(time.Minute)
	record := func(s *Store, at time.Time, down, up float64) {
		s.RecordSpeedtest(SpeedPoint{At: at, DownBps: down, UpBps: up, LatencyMs: 4,
			Providers: []ProviderSpeed{
				{Name: "cloudflare", DownBps: down, UpBps: up, LatencyMs: 4.5, JitterMs: 0.25},
				{Name: "fast", DownBps: down, UpBps: math.NaN(), LatencyMs: 8, JitterMs: math.NaN()},
			}})
		if err := s.FlushStorage(); err != nil {
			t.Fatal(err)
		}
	}
	record(store, now.Add(-2*time.Hour), 9e8, math.NaN())
	record(store, now.Add(-time.Hour), 8e8, 3e8)
	if err := rf.Close(); err != nil {
		t.Fatal(err)
	}

	rf2 := open()
	defer rf2.Close()
	store2 := NewStore(60)
	store2.AttachStorage(rf2, "")
	if _, ok := store2.LatestSpeed(); ok {
		t.Fatal("nothing is in RAM before the load")
	}
	if n := store2.LoadSpeedHistory([]string{"cloudflare", "fast", "mlab"}); n != 2 {
		t.Fatalf("loaded %d runs, want 2", n)
	}
	last, ok := store2.LatestSpeed()
	// Restored runs carry the time of their ring bucket, at most five minutes early.
	if at := now.Add(-time.Hour); !ok || last.At.After(at) || !last.At.After(at.Add(-5*time.Minute)) || last.DownBps != 8e8 || last.UpBps != 3e8 || last.LatencyMs != 4 || len(last.Providers) != 2 {
		t.Fatalf("latest stored run = %+v", last)
	}
	record(store2, now, 7e8, 2e8)

	hist := store2.ProviderSpeedHistory([]string{"cloudflare", "fast", "mlab"}, 10)
	cf := hist["cloudflare"]
	if len(cf) != 3 || cf[0].DownBps != 9e8 || !math.IsNaN(cf[0].UpBps) || cf[1].UpBps != 3e8 || cf[2].DownBps != 7e8 {
		t.Fatalf("cloudflare history = %+v", cf)
	}
	if cf[0].LatencyMs != 4.5 || cf[0].JitterMs != 0.25 {
		t.Fatalf("latency and jitter must survive a restart: %+v", cf[0])
	}
	if f := hist["fast"]; len(f) != 3 || f[0].LatencyMs != 8 || !math.IsNaN(f[0].UpBps) || !math.IsNaN(f[0].JitterMs) {
		t.Fatalf("fast history = %+v", f)
	}
	if len(hist["mlab"]) != 0 {
		t.Fatalf("a provider with nothing stored has no history: %+v", hist["mlab"])
	}
}

func TestTemperatureSeriesCarriesHottestSensorWarningPoint(t *testing.T) {
	store := NewStore(60)
	crit := 95.0
	t0 := time.Now().UTC().Add(-2 * time.Second)
	sys := system.Snapshot{Thermals: []system.ThermalSensor{
		{Name: "cool", TempC: 40},
		{Name: "hot", TempC: 70, CritC: &crit},
	}}
	store.Record(t0, sys, collect.InterfaceSnapshot{})
	store.Record(t0.Add(time.Second), sys, collect.InterfaceSnapshot{})

	col, ok := store.QueryColumnar("sys:temp", "live")
	if !ok || len(col.Thresholds) != 1 || col.Thresholds[0].Value != 85 {
		t.Fatalf("thresholds = %#v, want hottest sensor's warning point 85 °C", col.Thresholds)
	}

	sys.Thermals = []system.ThermalSensor{{Name: "no crit", TempC: 50}}
	store.Record(t0.Add(2*time.Second), sys, collect.InterfaceSnapshot{})
	if col, _ := store.QueryColumnar("sys:temp", "live"); len(col.Thresholds) != 1 || col.Thresholds[0].Value != 80 {
		t.Fatalf("thresholds = %#v, want the 80 °C default without a critical point", col.Thresholds)
	}
	if col, _ := store.QueryColumnar("sys:power", "live"); len(col.Thresholds) != 0 {
		t.Fatalf("power thresholds = %#v, want none", col.Thresholds)
	}
}

func TestSystemActivityRatesUseCounterDeltas(t *testing.T) {
	store := NewStore(10)
	t0 := time.Now().UTC()
	first := system.Snapshot{
		Memory: &system.Memory{Activity: system.MemoryActivity{
			SwapInPages: 10, SwapOutPages: 20, MajorFaults: 30, OOMKills: 1,
			ReclaimScan: 40, ReclaimSteal: 35, HasCounters: true,
			HasSwapIn: true, HasSwapOut: true, HasMajorFaults: true,
			HasReclaimScan: true, HasReclaimSteal: true, HasOOMKills: true,
		}},
		Devices: []system.BlockDevice{{Name: "nvme0n1", Counters: system.DiskCounters{
			Reads: 100, SectorsRead: 200, ReadMS: 30,
			Writes: 50, SectorsWritten: 400, WriteMS: 40, IOMS: 70, HasCounters: true,
		}}},
		CPUs: []system.CPUStat{{Name: "cpu", User: 100, Idle: 900}},
	}
	second := system.Snapshot{
		Memory: &system.Memory{Activity: system.MemoryActivity{
			SwapInPages: 14, SwapOutPages: 26, MajorFaults: 36, OOMKills: 3,
			ReclaimScan: 52, ReclaimSteal: 41, HasCounters: true,
			HasSwapIn: true, HasSwapOut: true, HasMajorFaults: true,
			HasReclaimScan: true, HasReclaimSteal: true, HasOOMKills: true,
		}},
		Devices: []system.BlockDevice{{Name: "nvme0n1", Counters: system.DiskCounters{
			Reads: 104, SectorsRead: 220, ReadMS: 42,
			Writes: 52, SectorsWritten: 430, WriteMS: 46, IOMS: 90, HasCounters: true,
		}}},
		CPUs: []system.CPUStat{{Name: "cpu", User: 120, Idle: 980}},
	}
	store.Record(t0, first, collect.InterfaceSnapshot{})
	store.Record(t0.Add(2*time.Second), second, collect.InterfaceSnapshot{})

	latest, ok := store.Latest()
	if !ok {
		t.Fatal("latest snapshot missing")
	}
	activity := latest.System.Memory.Activity
	if !activity.HasRates || activity.SwapInPerSecond != 2 || activity.SwapOutPerSecond != 3 ||
		activity.MajorFaultsPerSecond != 3 || activity.ReclaimScanPerSecond != 6 ||
		activity.ReclaimStealPerSecond != 3 || !activity.HasOOMDelta || activity.OOMKillDelta != 2 {
		t.Fatalf("memory rates = %+v", activity)
	}
	device := latest.System.Devices[0]
	if !device.IO.HasRate || device.IO.ReadBytesPerSecond != 5120 || device.IO.WriteBytesPerSecond != 7680 ||
		device.IO.AverageLatencyMS != 3 || device.IO.BusyPercent != 1 {
		t.Fatalf("disk rates = %+v", device.IO)
	}
	if latest.System.CPUModes["User"] != 20 || latest.System.CPUModes["Idle"] != 80 {
		t.Fatalf("CPU modes = %v", latest.System.CPUModes)
	}
	ioSeries, ok := store.QueryColumnar("sys:disk:nvme0n1", "live")
	if !ok || ioSeries.Unit != "B/s" || len(ioSeries.Values) != 2 ||
		len(ioSeries.Values[0]) != 1 || ioSeries.Values[0][0] != 5120 ||
		ioSeries.Values[1][0] != 7680 {
		t.Fatalf("disk I/O history = %+v (ok=%t)", ioSeries, ok)
	}
	busySeries, ok := store.QueryColumnar("sys:disk-busy:nvme0n1", "live")
	if !ok || busySeries.Unit != "%" || len(busySeries.Values) != 1 || busySeries.Values[0][0] != 1 {
		t.Fatalf("disk busy-time history = %+v (ok=%t)", busySeries, ok)
	}
}

func TestMemoryUsedSeriesPreservesMeasuredZeroAndLatestTick(t *testing.T) {
	store := NewStore(10)
	t0 := time.Now().UTC()
	store.Record(t0, system.Snapshot{Memory: &system.Memory{
		TotalBytes: 100, AvailableBytes: 100,
		Pressure: &system.Pressure{HasSome: true},
	}}, collect.InterfaceSnapshot{})
	store.Record(t0.Add(time.Second), system.Snapshot{Memory: &system.Memory{
		TotalBytes: 100, AvailableBytes: 50,
		Pressure: &system.Pressure{SomeAvg10: 1.25, HasSome: true},
	}}, collect.InterfaceSnapshot{})

	series, ok := store.QueryColumnar("sys:mem:used_pct", "live")
	if !ok || series.Unit != "%" || series.Mode != "line" || len(series.Values) != 1 ||
		len(series.Values[0]) != 2 || series.Values[0][0] != 0 || series.Values[0][1] != 50 {
		t.Fatalf("memory history = %+v (ok=%t)", series, ok)
	}
	tick, ok := store.LatestTick()
	values := tick.Metrics["sys:mem:used_pct"]
	if !ok || len(values) != 1 || values[0] != 50 {
		t.Fatalf("memory metric missing from live tick: %+v", tick)
	}
	pressure, ok := store.QueryColumnar("sys:mem:pressure_some", "live")
	if !ok || pressure.Unit != "%" || len(pressure.Values) != 1 ||
		len(pressure.Values[0]) != 2 || pressure.Values[0][0] != 0 || pressure.Values[0][1] != 1.25 {
		t.Fatalf("memory pressure history = %+v (ok=%t)", pressure, ok)
	}
}

func TestSpeedBaselineIsMedianOfEarlierRuns(t *testing.T) {
	store := NewStore(10)
	if _, _, n := store.SpeedBaseline(24); n != 0 {
		t.Fatalf("baseline without runs has %d samples", n)
	}
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, down := range []float64{100, 900, 300, 500} {
		store.RecordSpeedtest(SpeedPoint{At: t0.Add(time.Duration(i) * time.Hour), DownBps: down, UpBps: down / 10})
	}
	// The newest run (500) is what gets compared, so it is not part of its own baseline.
	down, up, n := store.SpeedBaseline(24)
	if n != 3 || down != 300 || up != 30 {
		t.Fatalf("baseline = %v / %v from %d runs, want 300 / 30 from 3", down, up, n)
	}
	if _, _, n := store.SpeedBaseline(2); n != 2 {
		t.Fatalf("limit ignored: %d runs", n)
	}
}
