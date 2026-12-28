package live

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/hw-offload/vyview/internal/collect"
	"github.com/hw-offload/vyview/internal/demo"
	"github.com/hw-offload/vyview/internal/probe"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/services"
	"github.com/hw-offload/vyview/internal/system"
)

func TestVRRPStatusOfRouterWithoutHeartbeats(t *testing.T) {
	now := time.Now()
	active := now.Add(-36*24*time.Hour - time.Hour)
	peer := netip.MustParseAddr("192.0.2.3")
	activeJournal := services.VRRPJournalSnapshot{Running: true, Groups: map[string]services.VRRPJournal{"LAN": {
		LocalRole: services.VRRPActive, RoleSince: active,
		Switches: []services.VRRPSwitch{
			{At: active.Add(-67 * time.Second), From: services.VRRPActive, Role: services.VRRPStopped},
			{At: active, From: services.VRRPBackup, Role: services.VRRPActive},
		},
		Peers: map[netip.Addr]services.VRRPPeerObservation{peer: {Priority: 70, SeenAt: active.Add(-time.Second)}},
	}}}
	quiet := probe.VRRPSnapshot{ListeningSince: now.Add(-3*time.Hour - 12*time.Minute - time.Second), Now: now}
	heard := func(priority int, age time.Duration) probe.VRRPSnapshot {
		snap := quiet
		snap.Advertisers = []probe.VRRPAdvertiser{{Interface: "eth3", Source: "192.0.2.3", VRID: 10, Priority: priority, Version: 3, IntervalMS: 1000, LastSeen: now.Add(-age)}}
		return snap
	}
	justActive := services.VRRPJournalSnapshot{Running: true, Groups: map[string]services.VRRPJournal{"LAN": {LocalRole: services.VRRPActive, RoleSince: now.Add(-2 * time.Second)}}}
	const chart, unready = `data-metric="vrrp:LAN:4"`, "Is a standby ready? Can’t be seen from here"

	for _, tc := range []struct {
		name      string
		config    string
		journal   services.VRRPJournalSnapshot
		live      probe.VRRPSnapshot
		liveErr   error
		unbound   bool
		neighbors []collect.Neighbor
		want      []string
		unwanted  []string
	}{
		{name: "active", journal: activeJournal, live: quiet,
			want: []string{"This router is ACTIVE and holds 192.0.2.1", "For 36 days, since", "in the 3 h 12 min the listener has been running", unready,
				"On 192.0.2.3, run <code>show vrrp</code>", "0.73 s", "3.73 s", "36 days ago", "Keepalived stopped here at", ">70 · last heard ", ">Not ACTIVE</td>"},
			unwanted: []string{chart, `class="page-lead"`, "answered on"}},
		{name: "standby never seen", journal: services.VRRPJournalSnapshot{Running: true, Groups: map[string]services.VRRPJournal{"LAN": {LocalRole: services.VRRPActive, RoleSince: active}}}, live: quiet,
			want: []string{"No other member has been seen", "up to 1 s", "3 to 4 s", "Not on record."}, unwanted: []string{chart, unready, " ago</p>"}},
		{name: "unicast peer answers", config: "peer-address 192.0.2.3", journal: activeJournal, live: quiet,
			neighbors: []collect.Neighbor{{IP: "192.0.2.3", IfName: "eth3", State: "Reachable"}},
			want:      []string{"192.0.2.3 answered on eth3", unready}, unwanted: []string{chart}},
		{name: "stale neighbour is no evidence", config: "peer-address 192.0.2.3", journal: activeJournal, live: quiet,
			neighbors: []collect.Neighbor{{IP: "192.0.2.3", IfName: "eth3", State: "Stale"}}, unwanted: []string{"answered on"}},
		{name: "two routers claim the address", journal: activeJournal, live: heard(70, 600*time.Millisecond),
			want:     []string{"Two routers claim 192.0.2.1", "192.0.2.3 should give way", "224.0.0.18", chart, "Heartbeat heard"},
			unwanted: []string{"This router is ACTIVE and holds", unready, "If this router fails"}},
		{name: "handover overlap is no conflict", journal: justActive, live: heard(70, time.Second),
			want: []string{"This router is ACTIVE and holds", "The last heartbeat from another router came from 192.0.2.3"}, unwanted: []string{"Two routers claim"}},
		{name: "past heartbeat keeps the chart", journal: activeJournal, live: heard(70, 10*time.Minute),
			want: []string{chart, "No other router claims it now", "10 min ago"}, unwanted: []string{"Two routers claim"}},
		{name: "listener unavailable", journal: activeJournal, liveErr: errors.New("no listener"),
			want: []string{"Conflicts can’t be checked", "vyview-probe.service", "3.73 s"}, unwanted: []string{chart, "No other router"}},
		{name: "keepalived stopped", journal: services.VRRPJournalSnapshot{Groups: activeJournal.Groups}, live: quiet, unbound: true,
			want:     []string{"Keepalived is not running here", "192.0.2.1 is not on it", ">STOPPED</td>", ">Unknown</td>", "this router may not receive any"},
			unwanted: []string{chart, ">Not ACTIVE</td>", "If this router fails"}},
		{name: "address missing", journal: activeJournal, live: quiet, unbound: true,
			want: []string{"This router is ACTIVE, but 192.0.2.1 was not found on it"}, unwanted: []string{"and holds"}},
		{name: "role not on record", journal: services.VRRPJournalSnapshot{Running: true}, live: quiet,
			want: []string{"This router holds 192.0.2.1", "does not record its current role"}, unwanted: []string{chart, "This router is ACTIVE"}},
		{name: "backup keeps the heartbeat chart", unbound: true, live: heard(90, 400*time.Millisecond),
			journal: services.VRRPJournalSnapshot{Running: true, Groups: map[string]services.VRRPJournal{"LAN": {LocalRole: services.VRRPBackup, RoleSince: active}}},
			want:    []string{chart, "this router takes over after 3.648 s of silence"}, unwanted: []string{"vrrp-status", "If this router fails"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := ring.NewStore(4)
			p := NewProvider(store)
			p.ConfigRoot = fstest.MapFS{"config/config.boot": {Data: []byte("high-availability {\n vrrp {\n  global-parameters {\n   version 3\n  }\n  group LAN {\n   interface eth3\n   vrid 10\n   priority 90\n   " + tc.config + "\n   address 192.0.2.1/24 {\n   }\n  }\n }\n}\n")}}
			p.VRRPJournalFn = func(context.Context, fs.FS) (services.VRRPJournalSnapshot, error) { return tc.journal, nil }
			p.VRRPLiveFn = func(context.Context, time.Time) (probe.VRRPSnapshot, error) { return tc.live, tc.liveErr }
			iface := collect.Interface{Name: "eth3", LinkUp: true, Addresses: []collect.Address{{CIDR: "192.0.2.2/24"}}}
			if !tc.unbound {
				iface.Addresses = append(iface.Addresses, collect.Address{CIDR: "192.0.2.1/24"})
			}
			store.Record(now, system.Snapshot{}, collect.InterfaceSnapshot{Interfaces: []collect.Interface{iface}, Neighbors: tc.neighbors})
			h, err := demo.HandlerWithProvider(p)
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/interfaces/vip/LAN/192.0.2.1", nil))
			body := rec.Body.String()
			for _, want := range tc.want {
				if !strings.Contains(body, want) {
					t.Errorf("missing %q", want)
				}
			}
			for _, unwanted := range tc.unwanted {
				if strings.Contains(body, unwanted) {
					t.Errorf("unexpected %q", unwanted)
				}
			}
		})
	}
}

func TestVRRPDownIntervalUsesTheWaitingRoutersPriority(t *testing.T) {
	for _, tc := range []struct {
		version, intervalMS, priority int
		want                          time.Duration
	}{
		{3, 1000, 70, 3726562500 * time.Nanosecond},
		{3, 2000, 70, 7453125 * time.Microsecond},
		{2, 2000, 70, 6726562500 * time.Nanosecond}, // version 2 spreads the skew over one second
	} {
		ad := probe.VRRPAdvertiser{Version: tc.version, IntervalMS: tc.intervalMS, Priority: 90}
		if got := vrrpDownInterval(ad, tc.priority); got != tc.want {
			t.Errorf("v%d, %d ms, priority %d: got %v, want %v", tc.version, tc.intervalMS, tc.priority, got, tc.want)
		}
	}
}
