package probe

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hw-offload/vyview/internal/diag"
)

func TestPingReachesOnlyDefaultGatewaysAndTheUpstreamAnchor(t *testing.T) {
	var pinged []string
	srv := &Server{
		GatewaysFn: func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr("50.47.192.1")}, nil },
		PingFn: func(_ context.Context, target string, count int) (diag.ProbeResult, error) {
			pinged = append(pinged, target)
			return diag.ProbeResult{Method: "ICMP", Reachable: true, HasData: true, LossMeasured: true, AvgMS: 1.5}, nil
		},
	}
	sock := filepath.Join(t.TempDir(), "probe.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	httpSrv := &http.Server{Handler: srv.Handler()}
	go func() { _ = httpSrv.Serve(ln) }()
	defer httpSrv.Close()
	client := NewClient(sock)
	ctx := context.Background()

	res, err := client.Ping(ctx, "50.47.192.1", 3)
	if err != nil || !res.Reachable || res.AvgMS != 1.5 || !res.LossMeasured {
		t.Fatalf("gateway ping = %+v, %v", res, err)
	}
	if _, err := client.Ping(ctx, "50.47.192.1", 3); !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "429") {
		t.Fatalf("repeat ping inside the minimum gap = %v", err)
	}
	if _, err := client.Ping(ctx, diag.DefaultUpstream, 3); err != nil {
		t.Fatalf("upstream anchor ping = %v", err)
	}
	for _, tc := range []struct {
		target string
		count  int
		status string
	}{
		{"8.8.8.8", 3, "403"},
		{"192.168.1.1", 1, "403"},
		{"not-an-ip", 3, "400"},
		{"50.47.192.1", 6, "400"},
		{"50.47.192.1", 0, "400"},
	} {
		if _, err := client.Ping(ctx, tc.target, tc.count); err == nil || !strings.Contains(err.Error(), tc.status) {
			t.Fatalf("Ping(%q, %d) = %v, want status %s", tc.target, tc.count, err, tc.status)
		}
	}
	if want := []string{"50.47.192.1", diag.DefaultUpstream}; strings.Join(pinged, ",") != strings.Join(want, ",") {
		t.Fatalf("raw ICMP sent to %v, want only %v", pinged, want)
	}
}

func TestPingRejectsArbitraryIPv6ZoneBypass(t *testing.T) {
	srv := &Server{
		GatewaysFn: func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr("fe80::1%eth0")}, nil },
		PingFn: func(_ context.Context, target string, count int) (diag.ProbeResult, error) {
			return diag.ProbeResult{Method: "ICMP", Reachable: true, HasData: true, LossMeasured: true, AvgMS: 1.0}, nil
		},
	}
	sock := filepath.Join(t.TempDir(), "probe.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	httpSrv := &http.Server{Handler: srv.Handler()}
	go func() { _ = httpSrv.Serve(ln) }()
	defer httpSrv.Close()
	client := NewClient(sock)

	// Arbitrary zone ID must not bypass target check or rate limit.
	if _, err := client.Ping(context.Background(), "fe80::1%eth1", 1); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected 403 for mismatched IPv6 zone, got %v", err)
	}
	if _, err := client.Ping(context.Background(), "fe80::1%eth0", 1); err != nil {
		t.Fatalf("expected matching zone to succeed, got %v", err)
	}
	if _, err := client.Ping(context.Background(), "fe80::1", 1); err == nil || !strings.Contains(err.Error(), "429") && !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected rate-limit or zone rejection, got %v", err)
	}
}
