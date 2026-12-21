package demo

import (
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
)

var leaseNow = time.Date(2026, 12, 21, 9, 32, 0, 0, time.UTC)

func TestEUI64MatchesTheMACWithTheUniversalBitFlipped(t *testing.T) {
	for _, tc := range []struct {
		addr, mac string
		want      bool
	}{
		{"2001:db8:4c1:1:96db:56ff:fead:bf78", "94:db:56:ad:bf:78", true},
		{"2001:db8:4c1:1:96db:56ff:fead:bf78", "94:db:56:ad:bf:79", false},
		{"2001:db8:4c1:1:94db:56ff:fead:bf78", "94:db:56:ad:bf:78", false}, // U/L bit not flipped
		{"2001:db8:4c1:1:906e:7fa1:524e:c49c", "54:05:db:d9:c3:b8", false}, // opaque interface ID
	} {
		if got := EUI64(netip.MustParseAddr(tc.addr), tc.mac); got != tc.want {
			t.Errorf("EUI64(%s, %s) = %v, want %v", tc.addr, tc.mac, got, tc.want)
		}
	}
}

func leaseFixtureInput() LeaseInput {
	return LeaseInput{
		Now: leaseNow,
		V4: []Lease4{
			{IP: "192.0.2.52", MAC: "94:db:56:ad:bf:78", Hostname: "tv", Start: leaseNow.Add(-20 * time.Hour), End: leaseNow.Add(4 * time.Hour), State: "active"},
			{IP: "192.0.2.140", MAC: "3c:2a:f4:51:0e:22", Hostname: "printer", Start: leaseNow.Add(-23*time.Hour - 30*time.Minute), End: leaseNow.Add(30 * time.Minute), State: "active"},
			{IP: "192.0.2.118", MAC: "f2:ac:fe:39:45:21", Hostname: "tablet", Start: leaseNow.Add(-15 * time.Hour), End: leaseNow.Add(9 * time.Hour), State: "active"},
			{IP: "192.0.2.104", MAC: "04:6c:59:e4:54:bc", Hostname: "old-laptop", Start: leaseNow.Add(-48 * time.Hour), End: leaseNow.Add(-24 * time.Hour), State: "expired"},
		},
		V6: []Lease6{
			{Addr: "2001:db8:4c1:1::1023", DUID: "00:03:00:01:94:db:56:ad:bf:78", Type: "IA_NA", Last: leaseNow.Add(-3 * time.Hour), End: leaseNow.Add(21 * time.Hour), State: "active"},
			{Addr: "2001:db8:4c1:f010::/60", DUID: "00:01:00:01:2c:11:aa:01:e8:48:b8:20:91:7c", Type: "IA_PD", Last: leaseNow.Add(-6 * time.Hour), End: leaseNow.Add(18 * time.Hour), State: "active"},
		},
		Static: []StaticLease{
			{Name: "nas", MAC: "6c:1f:f7:3f:cc:3c", IP: "192.0.2.6"},
			{Name: "printer", MAC: "3c:2a:f4:51:0e:22", IP: "192.0.2.140"},
		},
		Pools: []LeasePool{
			{Name: "LAN", Family: 4, Subnet: "192.0.2.0/24", Range: "192.0.2.100 – 192.0.2.199", Size: 100, Lease: 24 * time.Hour, Router: "192.0.2.1"},
			{Name: "LAN6", Family: 6, Subnet: "2001:db8:4c1:1::/64", Size: 4096, Lease: 24 * time.Hour},
			{Name: "PD", Family: 6, Subnet: "2001:db8:4c1:f000::/52", Delegation: true, Lease: 24 * time.Hour},
		},
		Neighbors: []LeaseNeighbor{
			{IP: "192.0.2.52", MAC: "94:db:56:ad:bf:78", Iface: "eth1", State: "Reachable"},
			{IP: "2001:db8:4c1:1:96db:56ff:fead:bf78", MAC: "94:db:56:ad:bf:78", Iface: "eth1", State: "Stale"},
			{IP: "fe80::96db:56ff:fead:bf78", MAC: "94:db:56:ad:bf:78", Iface: "eth1", State: "Stale"},
			{IP: "fd00:1::3e2a:f4ff:fe51:e22", MAC: "3c:2a:f4:51:0e:22", Iface: "eth1", State: "Stale"},
			{IP: "192.0.2.140", MAC: "3c:2a:f4:51:0e:22", Iface: "eth1", State: "Stale"},
		},
		RA: []RAInterface{{Name: "eth1", Prefixes: []RAPrefix{{Prefix: "2001:db8:4c1:1::/64", Autonomous: true, OnLink: true}}}},
	}
}

func leaseDevice(t *testing.T, l *HostLeases, mac string) LeaseDevice {
	t.Helper()
	for _, d := range l.Devices {
		if d.MAC == mac {
			return d
		}
	}
	t.Fatalf("no device for %s in %+v", mac, l.Devices)
	return LeaseDevice{}
}

func TestHostLeasesMergeOneDevicePerMAC(t *testing.T) {
	l := BuildHostLeases(leaseFixtureInput())
	tv := leaseDevice(t, l, "94:db:56:ad:bf:78")
	if tv.Name != "tv" || tv.IPv4 != "192.0.2.52" || tv.Iface != "eth1" || tv.Status != "online" {
		t.Fatalf("tv = %+v", tv)
	}
	// DHCPv6 lease joined through its DUID-LL, SLAAC address from NDP; link-local is left out.
	var got []string
	for _, a := range tv.IPv6 {
		got = append(got, a.Addr+" "+a.Source)
	}
	want := "2001:db8:4c1:1::1023 DHCPv6|2001:db8:4c1:1:96db:56ff:fead:bf78 SLAAC"
	if strings.Join(got, "|") != want {
		t.Fatalf("tv IPv6 = %q, want %q", strings.Join(got, "|"), want)
	}
	if !tv.EUI64 || tv.IPv6[0].EUI64 || !tv.IPv6[1].EUI64 {
		t.Fatalf("only the SLAAC address is MAC-based: %+v", tv.IPv6)
	}
	if tv.Granted != "2026-12-20 13:32 UTC" || tv.GrantedAgo != "20 h ago" || tv.ExpiresIn != "in 4 h" {
		t.Fatalf("tv times = %q %q %q", tv.Granted, tv.GrantedAgo, tv.ExpiresIn)
	}
}

func TestHostLeasesStatusComesFromNeighborsAndFlows(t *testing.T) {
	in := leaseFixtureInput()
	l := BuildHostLeases(in)
	if d := leaseDevice(t, l, "3c:2a:f4:51:0e:22"); d.Status != "idle" || !d.Static {
		t.Fatalf("printer = %+v, want idle with a static mapping", d)
	}
	if d := leaseDevice(t, l, "f2:ac:fe:39:45:21"); d.Status != "offline" || d.Neighbor != "no ARP/NDP entry" {
		t.Fatalf("tablet = %+v", d)
	}
	in.Talking = map[string]bool{"192.0.2.118": true}
	if d := leaseDevice(t, BuildHostLeases(in), "f2:ac:fe:39:45:21"); d.Status != "online" {
		t.Fatalf("a device with an active flow is online: %+v", d)
	}
	if d := leaseDevice(t, l, "04:6c:59:e4:54:bc"); d.Status != "offline" || !d.Ended || d.State != "expired" {
		t.Fatalf("expired lease = %+v", d)
	}
}

func TestHostLeasesULAIsNotFlaggedAndReservationsWithoutLeaseShow(t *testing.T) {
	l := BuildHostLeases(leaseFixtureInput())
	pr := leaseDevice(t, l, "3c:2a:f4:51:0e:22")
	if len(pr.IPv6) != 1 || pr.IPv6[0].EUI64 || pr.EUI64 {
		t.Fatalf("a ULA EUI-64 address does not leave the site: %+v", pr.IPv6)
	}
	nas := leaseDevice(t, l, "6c:1f:f7:3f:cc:3c")
	if nas.Name != "nas" || nas.IPv4 != "192.0.2.6" || nas.State != "reserved" || !nas.Static || nas.Ended {
		t.Fatalf("reservation = %+v", nas)
	}
	pd := leaseDevice(t, l, "e8:48:b8:20:91:7c")
	if len(pd.IPv6) != 1 || pd.IPv6[0].Source != "delegated prefix" || pd.IPv6[0].DUID == "" {
		t.Fatalf("prefix delegation from a DUID-LLT = %+v", pd)
	}
}

func TestHostLeasesPoolsAndCards(t *testing.T) {
	l := BuildHostLeases(leaseFixtureInput())
	if len(l.Pools) != 3 || l.Pools[0].Used != 3 || l.Pools[0].Usage != "3 %" || l.Pools[1].Used != 1 || l.Pools[2].Used != 1 || l.Pools[2].Usage != "" {
		t.Fatalf("pools = %+v", l.Pools)
	}
	cards := map[string]KPI{}
	for _, k := range l.KPIs {
		cards[k.Name] = k
	}
	for name, want := range map[string]string{
		"DHCPv4 pools":            "3 of 100",
		"IPv6 leases":             "2",
		"Online now":              "1",
		"Expiring within 1 h":     "1",
		"MAC-based IPv6 (EUI-64)": "1",
	} {
		if cards[name].Value != want {
			t.Errorf("card %q = %q, want %q (%+v)", name, cards[name].Value, want, cards[name])
		}
	}
	if cards["MAC-based IPv6 (EUI-64)"].Status != "warning" || cards["Expiring within 1 h"].Detail != "printer" {
		t.Fatalf("cards = %+v", l.KPIs)
	}
	if l.IPv6Leases != 2 || l.EUI64Devices != 1 {
		t.Fatalf("Overview counts = %d IPv6, %d EUI-64", l.IPv6Leases, l.EUI64Devices)
	}
}

func TestRAModeNamesHowClientsGetAddresses(t *testing.T) {
	for _, tc := range []struct {
		ra   RAInterface
		want string
	}{
		{RAInterface{Managed: true, Other: true, Prefixes: []RAPrefix{{Autonomous: true}}}, "SLAAC and DHCPv6 addresses"},
		{RAInterface{Managed: true, Prefixes: []RAPrefix{{Autonomous: false}}}, "DHCPv6 addresses only"},
		{RAInterface{Other: true, Prefixes: []RAPrefix{{Autonomous: true}}}, "SLAAC addresses, other options by DHCPv6"},
		{RAInterface{Prefixes: []RAPrefix{{Autonomous: true}}}, "SLAAC only, DNS from the advertisement"},
		{RAInterface{}, "No addresses offered"},
	} {
		if got := BuildHostLeases(LeaseInput{Now: leaseNow, RA: []RAInterface{tc.ra}}).RA[0].Mode; got != tc.want {
			t.Errorf("mode = %q, want %q", got, tc.want)
		}
	}
}

func leasesPageView(t *testing.T, q url.Values) PageView {
	t.Helper()
	page := Page{Path: "/clients", Title: "Traffic & Clients", Sections: []Section{{ID: "talkers", Title: "Top talkers"}, {ID: "leases", Title: "Leases"}},
		Leases: BuildHostLeases(leaseFixtureInput()), LeasesTab: "leases"}
	q.Set("tab", "leases")
	v, err := pageView(page, Shell{Live: true}, q)
	if err != nil {
		t.Fatal(err)
	}
	if v.LeasesView == nil {
		t.Fatal("no Leases view on the leases tab")
	}
	return v
}

func TestLeasesViewFiltersAndSelects(t *testing.T) {
	v := leasesPageView(t, url.Values{})
	if len(v.LeasesView.Devices) != 5 || v.LeasesView.Selected != nil {
		t.Fatalf("default view lists active and reserved devices only: %d, %+v", len(v.LeasesView.Devices), v.LeasesView.Selected)
	}
	v = leasesPageView(t, url.Values{"all": {"1"}})
	if len(v.LeasesView.Devices) != 6 {
		t.Fatalf("all=1 adds ended leases: %d", len(v.LeasesView.Devices))
	}
	v = leasesPageView(t, url.Values{"q": {"192.0.2.52"}})
	if len(v.LeasesView.Devices) != 1 || v.LeasesView.Selected == nil || v.LeasesView.Selected.Name != "tv" {
		t.Fatalf("a search with one match opens it: %+v", v.LeasesView.Selected)
	}
	if v = leasesPageView(t, url.Values{"q": {"192.0.2.52"}, "dev": {"-"}}); v.LeasesView.Selected != nil {
		t.Fatal("closing the details keeps them closed")
	}
	v = leasesPageView(t, url.Values{"q": {"bf:78"}})
	if v.LeasesView.Selected == nil {
		t.Fatal("search by MAC fragment")
	}
	v = leasesPageView(t, url.Values{"fam": {"v6"}})
	if len(v.LeasesView.Devices) != 3 {
		t.Fatalf("v6 keeps devices with an IPv6 address: %d", len(v.LeasesView.Devices))
	}
	v = leasesPageView(t, url.Values{"st": {"idle"}})
	if len(v.LeasesView.Devices) != 1 || v.LeasesView.Devices[0].Name != "printer" {
		t.Fatalf("status filter: %+v", v.LeasesView.Devices)
	}
	v = leasesPageView(t, url.Values{"eui": {"1"}})
	if len(v.LeasesView.Devices) != 1 || v.LeasesView.Devices[0].Name != "tv" {
		t.Fatalf("EUI-64 filter: %+v", v.LeasesView.Devices)
	}
	v = leasesPageView(t, url.Values{"dev": {"94:db:56:ad:bf:78"}})
	if v.LeasesView.Selected == nil || !strings.Contains(v.LeasesView.Devices[0].Href, "dev=") {
		t.Fatalf("dev selects a device: %+v", v.LeasesView)
	}
	if v.Records != nil || v.MapTab {
		t.Fatal("the Leases tab draws no generic records")
	}
}
