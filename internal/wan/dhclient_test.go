package wan

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestServiceCachedNeverCollects(t *testing.T) {
	var calls atomic.Int32
	svc := &Service{
		Tracking: func(context.Context) ([]byte, error) { calls.Add(1); return nil, nil },
		TTL:      time.Minute,
	}
	if _, _, ok := svc.Cached(); ok {
		t.Fatal("an empty service reported cached vitals")
	}
	at := time.Now().Add(-5 * time.Minute)
	svc.cached, svc.cachedAt = Vitals{At: at, PublicV4: PublicIP{Addr: "198.51.100.7"}}, at
	v, got, ok := svc.Cached()
	if !ok || !got.Equal(at) || v.PublicV4.Addr != "198.51.100.7" {
		t.Fatalf("Cached() = %+v, %v, %v", v, got, ok)
	}
	if calls.Load() != 0 {
		t.Fatal("Cached() started a collection")
	}
	var nilSvc *Service
	if _, _, ok := nilSvc.Cached(); ok {
		t.Fatal("a nil service reported cached vitals")
	}
}

const dhclientLeases = `default-duid "\000\001\000\001";
lease {
  interface "eth0";
  fixed-address 203.0.113.9;
  option dhcp-lease-time 1800;
  renew 2 2026/12/15 18:29:43;
  rebind 2 2026/12/15 18:42:11;
  expire 2 2026/12/15 18:45:56;
}
lease {
  interface "eth0";
  fixed-address 203.0.113.10;
  option subnet-mask 255.255.192.0;
  option dhcp-lease-time 1800;
  option dhcp-renewal-time 900;
  renew 2 2026/12/15 18:55:52;
  rebind 2 2026/12/15 19:08:35;
  expire 2 2026/12/15 19:12:20;
}
`

func TestParseDHClientLeasesUsesNewestBlock(t *testing.T) {
	l, ok := ParseDHClientLeases([]byte(dhclientLeases))
	if !ok {
		t.Fatal("lease not parsed")
	}
	want := DHCPLease{
		Address:   "203.0.113.10",
		LeaseTime: 30 * time.Minute,
		Renew:     time.Date(2026, 12, 15, 18, 55, 52, 0, time.UTC),
		Rebind:    time.Date(2026, 12, 15, 19, 8, 35, 0, time.UTC),
		Expire:    time.Date(2026, 12, 15, 19, 12, 20, 0, time.UTC),
	}
	if l != want {
		t.Fatalf("lease = %+v, want %+v", l, want)
	}
	if got := l.Obtained(); !got.Equal(want.Expire.Add(-30 * time.Minute)) {
		t.Fatalf("obtained = %v", got)
	}

	epoch, ok := ParseDHClientLeases([]byte("lease {\n  fixed-address 192.0.2.4;\n  renew epoch 1797361940; # Tue Dec 15 18:32:20 2026\n  expire never;\n}\n"))
	if !ok || !epoch.Renew.Equal(time.Unix(1797361940, 0)) || !epoch.Expire.IsZero() {
		t.Fatalf("epoch lease = %+v, %v", epoch, ok)
	}

	for _, bad := range []string{"", "lease {\n  fixed-address 192.0.2.4;\n", "default-duid \"x\";\n"} {
		if l, ok := ParseDHClientLeases([]byte(bad)); ok {
			t.Errorf("ParseDHClientLeases(%q) = %+v, want no lease", bad, l)
		}
	}
}
