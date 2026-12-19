package diag

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/netip"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/hw-offload/vyview/internal/collect"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/system"
)

func TestProbeIPFallsBackWithoutInventingLoss(t *testing.T) {
	tests := []struct {
		name        string
		icmp        func(context.Context, string, int) (ProbeResult, error)
		tcp         func(context.Context, string) (ProbeResult, bool)
		wantMethod  string
		wantHasData bool
		wantLoss    bool
		wantPct     float64
		wantDetail  string
	}{
		{
			name: "TCP fallback after ICMP permission error",
			icmp: func(context.Context, string, int) (ProbeResult, error) {
				return ProbeResult{}, fs.ErrPermission
			},
			tcp: func(context.Context, string) (ProbeResult, bool) {
				return ProbeResult{Method: "TCP :443", Reachable: true, HasData: true, Detail: "TCP connect succeeded"}, true
			},
			wantMethod:  "TCP :443",
			wantHasData: true,
			wantDetail:  "TCP",
		},
		{
			name: "unavailable when both methods fail",
			icmp: func(context.Context, string, int) (ProbeResult, error) {
				return ProbeResult{}, fs.ErrPermission
			},
			tcp: func(context.Context, string) (ProbeResult, bool) {
				return ProbeResult{Detail: "TCP fallback failed"}, false
			},
			wantMethod:  "ICMP",
			wantHasData: false,
			wantDetail:  "ICMP not permitted",
		},
		{
			name: "measured ICMP loss does not use TCP fallback",
			icmp: func(context.Context, string, int) (ProbeResult, error) {
				return ProbeResult{Method: "ICMP", HasData: true, LossMeasured: true, LossPct: 100}, nil
			},
			tcp: func(context.Context, string) (ProbeResult, bool) {
				t.Fatal("TCP fallback must not replace measured ICMP loss")
				return ProbeResult{}, false
			},
			wantMethod:  "ICMP",
			wantHasData: true,
			wantLoss:    true,
			wantPct:     100,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := probeIPWith(context.Background(), "192.0.2.1", 3, tc.icmp, tc.tcp)
			if got.Method != tc.wantMethod || got.HasData != tc.wantHasData ||
				got.LossMeasured != tc.wantLoss || got.LossPct != tc.wantPct {
				t.Fatalf("got %+v", got)
			}
			if tc.wantDetail != "" && !strings.Contains(got.Detail, tc.wantDetail) {
				t.Fatalf("detail %q does not contain %q", got.Detail, tc.wantDetail)
			}
		})
	}
}

func TestHelperICMPIsAskedOnlyWhenThisProcessMayNotPing(t *testing.T) {
	var helped int
	helper := func(context.Context, string, int) (ProbeResult, error) {
		helped++
		return ProbeResult{Method: "ICMP", Reachable: true, HasData: true, LossMeasured: true, AvgMS: 2}, nil
	}
	allowed := withHelperICMP(func(context.Context, string, int) (ProbeResult, error) {
		return ProbeResult{Method: "ICMP", Reachable: true, HasData: true, LossMeasured: true, AvgMS: 1}, nil
	}, helper)
	if res, err := allowed(context.Background(), "192.0.2.1", 3); err != nil || res.AvgMS != 1 || helped != 0 {
		t.Fatalf("permitted local ICMP = %+v, %v, helper asked %d times", res, err, helped)
	}
	unreachable := withHelperICMP(func(context.Context, string, int) (ProbeResult, error) {
		return ProbeResult{}, syscall.ENETUNREACH
	}, helper)
	if _, err := unreachable(context.Background(), "192.0.2.1", 3); !errors.Is(err, syscall.ENETUNREACH) || helped != 0 {
		t.Fatalf("non-permission failure must not use the helper: %v, asked %d", err, helped)
	}
	denyLocal := func(context.Context, string, int) (ProbeResult, error) {
		return ProbeResult{}, syscall.EPERM
	}
	denied := withHelperICMP(denyLocal, helper)
	got := probeIPWith(context.Background(), "192.0.2.1", 3, denied, func(context.Context, string) (ProbeResult, bool) {
		t.Fatal("TCP fallback must not replace a helper ICMP measurement")
		return ProbeResult{}, false
	})
	if helped != 1 || got.Method != "ICMP" || !got.LossMeasured || got.AvgMS != 2 {
		t.Fatalf("permission-denied ICMP = %+v, helper asked %d times", got, helped)
	}
	failing := withHelperICMP(denyLocal, func(context.Context, string, int) (ProbeResult, error) {
		return ProbeResult{}, errors.New("vyview-probe unavailable")
	})
	if _, err := failing(context.Background(), "192.0.2.1", 3); !isPermissionError(err) || !strings.Contains(err.Error(), "vyview-probe") {
		t.Fatalf("helper failure must keep the permission cause: %v", err)
	}
}

func TestProbeICMPLoopback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	res, err := probeICMP(ctx, "127.0.0.1", 1)
	if errors.Is(err, fs.ErrPermission) {
		t.Skipf("unprivileged ICMP is not enabled for this test process: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	if !res.Reachable || !res.HasData || !res.LossMeasured || res.LossPct != 0 {
		t.Fatalf("unexpected loopback ICMP result: %+v", res)
	}
}

func TestSameIPAddrSupportsICMPEndpointAddressTypes(t *testing.T) {
	target := netip.MustParseAddr("192.0.2.1")
	for _, source := range []net.Addr{
		&net.IPAddr{IP: net.ParseIP("192.0.2.1")},
		&net.UDPAddr{IP: net.ParseIP("192.0.2.1"), Port: 1},
	} {
		if !sameIPAddr(source, target) {
			t.Errorf("%T source should match %s", source, target)
		}
	}
	if sameIPAddr(&net.UDPAddr{IP: net.ParseIP("192.0.2.2")}, target) {
		t.Fatal("different source IP must not match")
	}
}

func TestCollectorProbeOnceAndSeries(t *testing.T) {
	store := ring.NewStore(16)
	store.Record(time.Now(), system.Snapshot{Hostname: "vyos"}, collect.InterfaceSnapshot{
		DefaultRoute: &collect.DefaultRoute{Family: 4, Gateway: "192.168.1.1", IfName: "eth0"},
	})

	c := NewCollector(store)
	c.root = fstest.MapFS{
		"etc/resolv.conf": {Data: []byte("nameserver 192.168.1.1\n")},
	}
	c.ProbeFn = func(_ context.Context, ip string, _ int) ProbeResult {
		if ip == "192.168.1.1" {
			return ProbeResult{Target: ip, Method: "ICMP", Reachable: true, HasData: true, AvgMS: 0.8, MinMS: 0.7, MaxMS: 0.9, LossPct: 0, LossMeasured: true}
		}
		return ProbeResult{Target: ip, Method: "ICMP", Reachable: true, HasData: true, AvgMS: 8.4, MinMS: 8.0, MaxMS: 9.0, LossPct: 0, LossMeasured: true}
	}
	c.DNSFn = func(_ context.Context, ip string) ProbeResult {
		return ProbeResult{Target: ip, Method: "DNS UDP", Reachable: true, HasData: true, AvgMS: 12.2, MinMS: 12.2, MaxMS: 12.2, LossPct: 0}
	}

	c.ProbeOnce(context.Background())
	c.ProbeOnce(context.Background())

	snap := c.Latest()
	if !snap.HasRun || !snap.Gateway.Reachable || snap.Gateway.AvgMS != 0.8 || snap.DNS.AvgMS != 12.2 || snap.Upstream.AvgMS != 8.4 {
		t.Fatalf("unexpected diag snapshot: %+v", snap)
	}
	if len(snap.History) != 2 {
		t.Fatalf("expected 2 history events, got %d", len(snap.History))
	}
	ts, gw, up, dns := c.QueryRTT()
	if len(ts) != 2 || gw[1] != 0.8 || up[1] != 8.4 || dns[1] != 12.2 {
		t.Fatalf("unexpected RTT series: ts=%v gw=%v up=%v dns=%v", ts, gw, up, dns)
	}
}
