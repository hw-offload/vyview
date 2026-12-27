package live

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/hw-offload/vyview/internal/collect"
	"github.com/hw-offload/vyview/internal/demo"
	"github.com/hw-offload/vyview/internal/probe"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/system"
)

const offloadConfig = `interfaces {
    ethernet eth0 {
        address "192.0.2.1/24"
    }
    ethernet eth1 {
        offload {
            ipv4
            ipv6
        }
    }
    ethernet eth2 {
        offload {
            gro
            ipv4
        }
    }
    ethernet eth3 {
        offload {
            ipv4
            ipv6
        }
    }
    ethernet eth4 {
    }
}
vpp {
    settings {
        interface eth4 {
        }
    }
}
`

func offloadProvider(t *testing.T, config string, cur, prev probe.OffloadSnapshot) *Provider {
	t.Helper()
	store := ring.NewStore(10)
	store.Record(time.Now(), system.Snapshot{Hostname: "ls1046a"}, collect.InterfaceSnapshot{})
	p := NewProvider(store)
	p.ConfigRoot = fstest.MapFS{}
	if config != "" {
		p.ConfigRoot = fstest.MapFS{"config/config.boot": {Data: []byte(config)}}
	}
	p.Probe = probe.NewClient(filepath.Join(t.TempDir(), "missing.sock"))
	p.hasDPCache, p.dpCachedAt = true, time.Now()
	p.offCachedAt, p.offCache, p.offPrev, p.hasOffCache = time.Now(), cur, prev, true
	return p
}

func offloadSamples() (cur, prev probe.OffloadSnapshot) {
	t0 := time.Unix(1_000, 0)
	state := 0
	prev = probe.OffloadSnapshot{CollectedAt: t0, PortStats: []probe.FDOPortStats{{Ifname: "eth0"}, {Ifname: "eth1"}, {Ifname: "eth3"}}}
	cur = probe.OffloadSnapshot{
		CollectedAt: t0.Add(10 * time.Second), Family: "fdo",
		Engine:     &probe.ASK2Info{DriverVersion: "2.1.0", UcodeVersion: "210.10.1", NumFlows: 3, RevokeState: &state},
		ArmedKnown: true,
		ArmedPorts: []probe.FDOArmedPort{{PortID: 0x0d, Iface: "eth1", PoolBytes: 512}, {PortID: 0x10, Iface: "eth3"}},
		Flows: &probe.FDOFlowSummary{Total: 3, Offloaded: 3, ByPort: []probe.FDOPortFlows{{PortID: 0x0d, Iface: "eth1", Flows: 2}, {PortID: 0x10, Iface: "eth3", Flows: 1}},
			Top: []probe.FDOFlow{
				{ID: 1, Proto: "TCP", Src: "192.0.2.5:4000", Dst: "203.0.113.9:443", In: "eth1", Bytes: 2048, AgeSec: 60, IdleSec: -1},
				{ID: 2, Proto: "UDP", Src: "192.0.2.6:5000", Dst: "203.0.113.9:443", In: "eth3", Bytes: 1024},
			}},
		PortStats: []probe.FDOPortStats{
			{Ifname: "eth0", CPURxPackets: 500, CPURxBytes: 500_000}, // a kernel port must not lower the FDO share
			{Ifname: "eth1", HWRxPackets: 90, HWRxBytes: 900_000, CPURxPackets: 10, CPURxBytes: 100_000},
			{Ifname: "eth3", HWTxPackets: 70, HWTxBytes: 700_000, CPUTxPackets: 30, CPUTxBytes: 300_000},
		},
		DPAAPorts: []probe.DPAAPortDetail{
			{Port: "eth0", Totals: map[string]uint64{"bpool": 8}},
			{Port: "eth1", Totals: map[string]uint64{"bpool": 16}, Counters: map[string]uint64{"qman wred": 4}},
		},
		PuntStats: []map[string]string{{"port": "0x0d", "red_total": "7"}},
	}
	return cur, prev
}

func TestOffloadOverviewShowsEachPortMode(t *testing.T) {
	cur, prev := offloadSamples()
	p := offloadProvider(t, offloadConfig, cur, prev)
	page, err := p.Page(context.Background(), "/system/offload", "live", "")
	if err != nil {
		t.Fatal(err)
	}
	if page.Title != "Offload" {
		t.Errorf("title = %q", page.Title)
	}
	v := page.Offload["overview"]
	var got []string
	for _, port := range v.Ports {
		got = append(got, strings.Join([]string{port.Name, port.Mode, port.Code, port.IPv4, port.IPv6, port.Running, port.Warning, port.Tab}, "|"))
	}
	want := []string{
		"eth0|Kernel|S0|Off|Off|Kernel||",
		"eth1|FDO|S1|On|On|FDO||eth1",
		"eth2|FDO|S1|On|Off|Kernel|Set to FDO, running Kernel|eth2",
		"eth3|FDO|S1|On|On|FDO||eth3",
		"eth4|VPP|S2|Off|Off|Not known||",
	}
	if !slices.Equal(got, want) {
		t.Errorf("port tiles:\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
	if v.Splits[0].HardwarePct != "80.0%" {
		t.Errorf("FDO share = %+v, want 80.0%% without the kernel port", v.Splits[0])
	}
	if want := "3 ports use FDO, 1 uses VPP and 1 uses Kernel. On the FDO ports, hardware forwards 80.0% of the traffic."; v.Lead != want {
		t.Errorf("lead = %q, want %q", v.Lead, want)
	}
	var tabs []string
	for _, s := range page.Sections {
		tabs = append(tabs, s.ID+"/"+s.Group)
	}
	if want := []string{"overview/", "eth1/FDO ports", "eth2/", "eth3/", "flows/Shared hardware", "engine/", "cpu/"}; !slices.Equal(tabs, want) {
		t.Errorf("views = %v, want %v", tabs, want)
	}
}

func TestOffloadIdlePortsShowTheirRunningMode(t *testing.T) {
	cur, prev := offloadSamples()
	cur.Flows = nil
	p := offloadProvider(t, offloadConfig, cur, prev)
	page, err := p.Page(context.Background(), "/system/offload", "live", "")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, port := range page.Offload["overview"].Ports {
		got = append(got, port.Name+" "+port.Running)
	}
	if want := []string{"eth0 Kernel", "eth1 FDO", "eth2 Kernel", "eth3 FDO", "eth4 Not known"}; !slices.Equal(got, want) {
		t.Errorf("running without flows = %v, want %v", got, want)
	}
}

func TestOffloadUnnamedArmedPortIsNotReportedAsKernel(t *testing.T) {
	cur, prev := offloadSamples()
	cur.ArmedPorts = []probe.FDOArmedPort{{PortID: 0x0d}, {PortID: 0x10}}
	p := offloadProvider(t, offloadConfig, cur, prev)
	page, err := p.Page(context.Background(), "/system/offload", "live", "")
	if err != nil {
		t.Fatal(err)
	}
	v := page.Offload["overview"]
	for _, port := range v.Ports {
		if port.Running != "Not known" || port.Warning != "" {
			t.Errorf("%s: running %q, warning %q; want not known", port.Name, port.Running, port.Warning)
		}
	}
	if want := "FMan ports 0x0d, 0x10 are armed, but the device tree does not tell which interface that is."; !strings.Contains(v.PortsNote, want) {
		t.Errorf("ports note = %q", v.PortsNote)
	}
}

func TestOffloadWithoutConfigurationUsesArmedPorts(t *testing.T) {
	cur, prev := offloadSamples()
	p := offloadProvider(t, "", cur, prev)
	page, err := p.Page(context.Background(), "/system/offload", "live", "")
	if err != nil {
		t.Fatal(err)
	}
	modes := map[string]string{}
	for _, port := range page.Offload["overview"].Ports {
		modes[port.Name] = port.Mode + "|" + port.IPv4
	}
	if modes["eth1"] != "FDO|Not known" || modes["eth0"] != "Unknown|Not known" {
		t.Errorf("modes without a configuration = %v", modes)
	}
}

func TestOffloadPortPageKeepsToItsPort(t *testing.T) {
	cur, prev := offloadSamples()
	p := offloadProvider(t, offloadConfig, cur, prev)
	page, err := p.Page(context.Background(), "/system/offload", "live", "")
	if err != nil {
		t.Fatal(err)
	}
	v := page.Offload["eth1"]
	if v.Heading != "eth1 offload" || v.State != "Armed" || v.Facts != "IPv4 and IPv6, FMan port 0x0d" {
		t.Errorf("heading %q, state %q, facts %q", v.Heading, v.State, v.Facts)
	}
	if v.Splits[0].HardwarePct != "90.0%" || v.Splits[1].Known {
		t.Errorf("splits = %+v; nothing was sent, so the sent share must stay unknown", v.Splits)
	}
	rows := map[string]demo.OffloadRow{}
	for _, table := range v.Tables {
		for _, r := range table.Rows {
			rows[table.ID+"/"+r.Name] = r
		}
	}
	if _, ok := rows["port-flows/TCP 192.0.2.5:4000 → 203.0.113.9:443"]; !ok {
		t.Error("the port's own flow is missing")
	}
	if _, ok := rows["port-flows/UDP 192.0.2.6:5000 → 203.0.113.9:443"]; ok {
		t.Error("another port's flow is listed")
	}
	if r := rows["port-queues/Rejected by queue manager"]; r.Status != "Warning" || r.Values[0] != "4" || r.Detail != "wred 4" {
		t.Errorf("queue rejects = %+v", r)
	}
	if r := rows["port-queues/Dropped by the CPU policer"]; len(r.Values) == 0 || r.Values[0] != "7" {
		t.Errorf("CPU policer drops = %+v", r)
	}

	handler, err := demo.HandlerWithProvider(p)
	if err != nil {
		t.Fatal(err)
	}
	for url, want := range map[string][]string{
		"/system/offload":            {"Offload per port", `href="/system/offload?tab=eth1"`, "FDO ports, hardware forwards 80.0%"},
		"/system/offload?tab=eth1":   {"<h1>eth1 offload</h1>", "Largest hardware flows", "Not available yet"},
		"/system/offload?tab=cpu":    {">eth0</a>", ">CPU path<"},
		"/system/offload?tab=engine": {"Punt &amp; classes"},
		"/offload":                   {"Offload per port"},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("GET", url, nil))
		for _, s := range want {
			if rec.Code != 200 || !strings.Contains(rec.Body.String(), s) {
				t.Errorf("%s: status %d, missing %q", url, rec.Code, s)
			}
		}
	}
}
