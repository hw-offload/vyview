package live

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/hw-offload/vyview/internal/collect"
	"github.com/hw-offload/vyview/internal/demo"
	"github.com/hw-offload/vyview/internal/diag"
	"github.com/hw-offload/vyview/internal/logs"
	"github.com/hw-offload/vyview/internal/probe"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/services"
	"github.com/hw-offload/vyview/internal/system"
	"github.com/hw-offload/vyview/internal/vyosconfig"
)

func TestOverviewVerdictUsesCorroboratedFreshSymptoms(t *testing.T) {
	now := time.Now()
	reads := diag.Snapshot{HasRun: true, Timestamp: now,
		Gateway:  diag.ProbeResult{Target: "192.0.2.1", Reachable: true, HasData: true},
		Upstream: diag.ProbeResult{Target: "198.51.100.1", Reachable: true, HasData: true},
		DNS:      diag.ProbeResult{Target: "192.0.2.53", Reachable: true, HasData: true},
	}
	for _, tc := range []struct {
		name, want, explanation string
		change                  func(*diag.Snapshot)
	}{
		{"completed", "Healthy", "", func(d *diag.Snapshot) {}},
		{"not run", "Unknown", "No scheduled WAN checks", func(d *diag.Snapshot) { d.HasRun = false }},
		{"stale", "Unknown", "stale", func(d *diag.Snapshot) { d.Timestamp = now.Add(-time.Minute) }},
		{"previous route", "Unknown", "Missing current gateway evidence", func(d *diag.Snapshot) { d.Gateway.Target = "192.0.2.2" }},
		{"one failed target", "Unknown", "One reachability check crossed its threshold", func(d *diag.Snapshot) { d.Upstream.Reachable = false }},
		{"same target", "Unknown", "same address", func(d *diag.Snapshot) {
			d.Upstream.Target = d.Gateway.Target
			d.Upstream.Reachable = false
			d.Gateway.Reachable = false
		}},
		{"two affected targets", "Degraded", "", func(d *diag.Snapshot) {
			d.Upstream.AvgMS = 220
			d.Gateway.LossPct = 10
			d.Gateway.LossMeasured = true
		}},
		{"two failed targets", "Down", "", func(d *diag.Snapshot) { d.Upstream.Reachable = false; d.Gateway.Reachable = false }},
		{"no ping measurement", "Unknown", "Missing current gateway, upstream evidence", func(d *diag.Snapshot) {
			d.Upstream = diag.ProbeResult{Target: d.Upstream.Target, Method: "ICMP", Detail: "ICMP socket permission denied", LossPct: 100}
			d.Gateway.Reachable = false
			d.Gateway.HasData = false
		}},
		{"DNS failure", "Degraded", "", func(d *diag.Snapshot) { d.DNS.Reachable = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := reads
			tc.change(&d)
			o := demo.Overview{WANState: "Up", WANGateway: reads.Gateway.Target}
			overviewVerdict(&o, ring.Snapshot{}, d, now)
			if o.Verdict.State != tc.want {
				t.Fatalf("got %+v, want %s", o.Verdict, tc.want)
			}
			if tc.want == "Down" || tc.want == "Degraded" {
				if len(o.Verdict.Reasons) == 0 || o.Verdict.Reasons[0].Observed != demo.EvidenceTime(now) {
					t.Fatalf("no dated evidence: %+v", o.Verdict)
				}
			}
			if tc.want == "Unknown" && (len(o.Verdict.Reasons) == 0 || o.Verdict.Detail == "") {
				t.Fatalf("unknown verdict has no explanation: %+v", o.Verdict)
			}
			if tc.explanation != "" && !strings.Contains(o.Verdict.Detail, tc.explanation) {
				t.Fatalf("unknown verdict detail = %q, want it to explain %q", o.Verdict.Detail, tc.explanation)
			}
		})
	}
	o := demo.Overview{}
	snap := ring.Snapshot{Timestamp: now, System: system.Snapshot{Conntrack: &system.ConntrackCount{Count: 90, Max: 100}}}
	overviewVerdict(&o, snap, diag.Snapshot{}, now)
	if o.Verdict.State != "Unknown" {
		t.Fatalf("90%% is not above threshold: %+v", o.Verdict)
	}

	snap.System.Conntrack.Count++
	overviewVerdict(&o, snap, diag.Snapshot{}, now)
	if o.Verdict.State != "Degraded" || !strings.Contains(o.Verdict.Reasons[0].Text, "91 / 100") {
		t.Fatalf("missing capacity risk: %+v", o.Verdict)
	}
}

func TestOverviewTalkersExcludeRouterAndPointToPointPeers(t *testing.T) {
	ifaces := collect.InterfaceSnapshot{
		Interfaces: []collect.Interface{
			{Name: "eth0", Addresses: []collect.Address{{CIDR: "192.0.2.10/24"}, {CIDR: "fe80::1/64"}}},
			{Name: "pppoe0", Addresses: []collect.Address{{CIDR: "198.51.100.10/32", Peer: "198.51.100.1/32"}}},
		},
		DefaultRoute:  &collect.DefaultRoute{Gateway: "192.0.2.1"},
		DefaultRoute6: &collect.DefaultRoute{Gateway: "2001:db8::1"},
	}
	got := filterOverviewTalkers([]probe.ClientTalker{
		{IP: "192.0.2.10", Flows: 10},
		{IP: "198.51.100.1", Flows: 9},
		{IP: "192.0.2.1", Flows: 8},
		{IP: "192.0.2.20", Flows: 7},
		{IP: "2001:db8::1", Flows: 7},
		{IP: "fe80::1", Flows: 7},
		{IP: "2001:db8::10", Flows: 6},
	}, ifaces)
	if len(got) != 2 || got[0].IP != "192.0.2.20" || got[1].IP != "2001:db8::10" {
		t.Fatalf("overview talkers = %+v, want only non-router endpoints", got)
	}
}

func TestCuratedEventsExcludeFirewallPacketNoise(t *testing.T) {
	got := curatedEvents(vyosconfig.Snapshot{}, logs.Snapshot{Entries: []logs.Entry{
		{Timestamp: time.Now(), Unit: "kernel", Priority: 4, Severity: "Warning", Status: "warning", Message: "[ipv4-NAM-INT-LOC-99-D]IN=eth1"},
		{Timestamp: time.Now().Add(-time.Second), Unit: "kernel", Priority: 4, Severity: "Warning", Status: "warning", Message: "thermal sensor warning"},
	}}, 5, time.Time{})
	if len(got) != 1 || got[0].Description != "thermal sensor warning" {
		t.Fatalf("curated events = %+v, want only the non-firewall kernel warning", got)
	}
}

func TestOverviewConfiguredRootsOmitRawConfigurationCounts(t *testing.T) {
	cfg := vyosconfig.Snapshot{Root: vyosconfig.Parse("nat {\n source {\n  rule 100 {\n   translation address masquerade\n  }\n }\n}\n")}
	p := NewProvider(ring.NewStore(10))
	o := demo.Overview{RootDetails: make(map[string]string)}
	p.overviewConfigured(context.Background(), &o, cfg, ring.Snapshot{})
	if _, ok := o.RootDetails["nat"]; ok {
		t.Fatalf("unsupported root summary exposed config count: %q", o.RootDetails["nat"])
	}
}

func TestOverviewFirewallSummaryUsesSplitJournalCounts(t *testing.T) {
	store := ring.NewStore(10)
	store.Record(time.Now(), system.Snapshot{}, collect.InterfaceSnapshot{})
	p := NewProvider(store)
	p.ConfigRoot = fstest.MapFS{"config/config.boot": {Data: []byte("firewall {\n ipv4-name WAN-IN {\n  default-action drop\n }\n}\n")}}
	p.JournalFn = nil
	p.countCache = map[string]cachedCounts{
		"|24h": {
			counts: logs.Counts{
				Window:      "24h",
				KernelSplit: true,
				Sources: []logs.SourceCounts{
					{Name: "kernel", Levels: [8]int{4: 8}},
					{Name: logs.KernelFirewallSource, Levels: [8]int{4: 1200}},
				},
			},
			at: time.Now(),
		},
	}
	got, err := p.Overview(context.Background(), "live", "")
	if err != nil {
		t.Fatal(err)
	}
	if !got.FirewallCountAvailable || got.FirewallCount != "1,200" ||
		got.RootDetails["firewall"] != "1,200 firewall packet logs · last 24 h" {
		t.Fatalf("firewall overview summary = count %q available %t root %q",
			got.FirewallCount, got.FirewallCountAvailable, got.RootDetails["firewall"])
	}
}

func TestOverviewFirewallCountScanDoesNotBlockPage(t *testing.T) {
	store := ring.NewStore(10)
	store.Record(time.Now(), system.Snapshot{}, collect.InterfaceSnapshot{})
	p := NewProvider(store)
	p.ConfigRoot = fstest.MapFS{}
	p.JournalFn = nil
	release := make(chan struct{})
	p.JournalCountFn = func(_ context.Context, _, window string) (logs.Counts, error) {
		<-release
		return logs.Counts{
			Window:      window,
			KernelSplit: true,
			Sources:     []logs.SourceCounts{{Name: logs.KernelFirewallSource, Levels: [8]int{4: 42}}},
		}, nil
	}
	done := make(chan demo.Overview, 1)
	go func() {
		got, _ := p.Overview(context.Background(), "live", "")
		done <- got
	}()
	select {
	case got := <-done:
		if !got.FirewallPending || got.FirewallCountAvailable {
			t.Fatalf("overview while scan runs = pending %t, available %t", got.FirewallPending, got.FirewallCountAvailable)
		}
	case <-time.After(time.Second):
		t.Fatal("Overview waited for its firewall count scan")
	}
	close(release)
	waitForCounts(t, p, "24h")
	got, err := p.Overview(context.Background(), "live", "")
	if err != nil || !got.FirewallCountAvailable || got.FirewallCount != "42" {
		t.Fatalf("overview after scan = count %q available %t, error %v", got.FirewallCount, got.FirewallCountAvailable, err)
	}
}

func TestOverviewDoesNotPromoteLANOrStaleSamples(t *testing.T) {
	store := ring.NewStore(10)
	p := NewProvider(store)
	p.JournalFn = nil
	p.ConfigRoot = nil
	net := collect.InterfaceSnapshot{Interfaces: []collect.Interface{{Name: "eth4", Kind: "Ethernet", State: "Up", LinkUp: true, Addresses: []collect.Address{{CIDR: "192.0.2.10/24"}}}}}
	for _, age := range []time.Duration{time.Minute, 0} {
		store.Record(time.Now().Add(-age), system.Snapshot{}, net)
		o, err := p.Overview(context.Background(), "live", "")
		if err != nil || o.WANName != "" || o.Verdict.State != "Unknown" || (age == 0) != (len(o.Links) > 0) {
			t.Fatalf("age %v: %+v (%v)", age, o, err)
		}
	}
}

func TestOverviewConfiguredDHCPRisk(t *testing.T) {
	text := `service {
	 dhcp-server {
	  shared-network-name LAN {
	   subnet 192.0.2.0/24 {
	    range 0 {
	     start 192.0.2.1
	     stop 192.0.2.10
	    }
	   }
	  }
	 }
	}`
	fsys := fstest.MapFS{"config/config.boot": {Data: []byte(text)}}
	store := ring.NewStore(10)
	store.Record(time.Now(), system.Snapshot{}, collect.InterfaceSnapshot{})
	p := NewProvider(store)
	p.JournalFn = func(context.Context, int, string, ...string) (logs.Snapshot, error) {
		return logs.Snapshot{}, errors.New("unavailable")
	}
	p.ServicesFn = func(context.Context) services.Snapshot { return services.Snapshot{} }
	p.ConfigRoot = fsys
	o, _ := p.Overview(context.Background(), "live", "")
	if o.Verdict.State != "Unknown" || strings.Contains(o.RootDetails["service"], "0%") {
		t.Fatalf("missing leases were measured: %+v", o)
	}
	var leases strings.Builder
	leases.WriteString("address,hwaddr,expire,state\n")
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&leases, "192.0.2.%d,00:00:00:00:00:01,4102444800,0\n", i)
	}
	fsys["run/kea/dhcp4-leases.csv"] = &fstest.MapFile{Data: []byte(leases.String())}
	p.poolCachedAt = time.Time{}
	o, _ = p.Overview(context.Background(), "live", "")
	if o.Verdict.State != "Degraded" || !strings.Contains(o.RootDetails["service"], "10 / 10") {
		t.Fatalf("expected measured pool risk, got %+v", o)
	}
}
func TestOverviewMergedEventOrder(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	store := ring.NewStore(10)
	store.Record(now, system.Snapshot{}, collect.InterfaceSnapshot{})
	p := NewProvider(store)
	p.ConfigRoot = fstest.MapFS{
		"config/config.boot":     {Data: []byte("system {\n host-name edge\n}\n")},
		"config/archive/commits": {Data: fmt.Appendf(nil, "|%d|vyos|cli|change|\n", now.Unix()-6)},
	}
	p.JournalFn = func(context.Context, int, string, ...string) (logs.Snapshot, error) {
		var entries []logs.Entry
		for _, age := range []time.Duration{3, 8, 1, 5, 13} {
			entries = append(entries, logs.Entry{Timestamp: now.Add(-age * time.Second), Unit: "kernel", Priority: 4, Severity: "Warning", Status: "warning", Message: "link changed"})
		}
		return logs.Snapshot{Entries: entries}, nil
	}
	o, err := p.Overview(context.Background(), "live", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Events) != 5 || o.Events[3].Kind != "Commit r0" || !o.Events[0].At.Equal(now.Add(-time.Second)) {
		t.Fatalf("expected newest five dated events across sources, got %+v", o.Events)
	}

	for i := 1; i < len(o.Events); i++ {
		if o.Events[i].At.After(o.Events[i-1].At) {
			t.Errorf("out of order: %+v", o.Events)
		}
	}
}

func TestOverviewQuietEventWindow(t *testing.T) {
	now := time.Now()
	old := now.Add(-25 * time.Hour).Truncate(time.Second)
	store := ring.NewStore(10)
	store.Record(now, system.Snapshot{}, collect.InterfaceSnapshot{})
	p := NewProvider(store)
	p.ConfigRoot = fstest.MapFS{
		"config/config.boot":     {Data: []byte("system {\n host-name edge\n}\n")},
		"config/archive/commits": {Data: fmt.Appendf(nil, "|%d|vyos|cli|change|\n", old.Unix())},
	}
	p.JournalCountFn = nil
	p.JournalFn = func(context.Context, int, string, ...string) (logs.Snapshot, error) {
		return logs.Snapshot{}, nil
	}
	o, err := p.Overview(context.Background(), "live", "")
	if err != nil || len(o.Events) != 0 || !strings.Contains(o.EventsEmpty, "No events in the last 24 h") ||
		!strings.Contains(o.EventsEmpty, demo.EvidenceTime(old)) {
		t.Fatalf("quiet Overview: events = %+v, empty = %q, err = %v", o.Events, o.EventsEmpty, err)
	}
}

func TestOverviewSlowJournalDoesNotWipeFreshSnapshot(t *testing.T) {
	store := ring.NewStore(10)
	store.Record(time.Now(), system.Snapshot{Hostname: "fresh-router"}, collect.InterfaceSnapshot{})
	p := NewProvider(store)
	p.SampleInterval = 50 * time.Millisecond
	p.ConfigRoot = nil
	p.JournalCountFn = nil
	p.JournalFn = func(context.Context, int, string, ...string) (logs.Snapshot, error) {
		time.Sleep(150 * time.Millisecond) // slower than 2*SampleInterval
		return logs.Snapshot{}, nil
	}
	o, err := p.Overview(context.Background(), "live", "")
	if err != nil {
		t.Fatal(err)
	}
	if o.PromptHost != "fresh-router" {
		t.Fatalf("slow journal wiped fresh snapshot: PromptHost=%q, want fresh-router", o.PromptHost)
	}
}
