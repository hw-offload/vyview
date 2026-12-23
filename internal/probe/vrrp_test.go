package probe

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestVRRPListenerKeepsOnlyValidOnLinkHeartbeats(t *testing.T) {
	v3 := []byte{0x31, 1, 90, 1, 0x00, 100, 0, 0, 192, 168, 1, 1} // 100 cs = 1 s
	v2 := []byte{0x21, 7, 0, 1, 0, 3, 0, 0, 192, 0, 2, 1}         // priority 0 relinquishes
	v6 := append([]byte{0x31, 2, 100, 1, 0x00, 50, 0, 0}, netip.MustParseAddr("2001:db8::1").AsSlice()...)
	start := time.Unix(1000, 0)
	l := newVRRPListener(start)
	l.ifName = func(int) string { return "eth3" }
	peer := netip.MustParseAddr("192.168.1.3")
	for i := range vrrpMaxArrivals + 2 {
		l.record(4, 255, peer, v3, start.Add(time.Duration(i)*time.Second))
	}
	l.record(4, 255, netip.MustParseAddr("192.0.2.9"), v2, start)
	l.record(4, 255, netip.MustParseAddr("fe80::3"), v6, start)
	l.record(4, 64, netip.MustParseAddr("192.0.2.66"), v3, start)                                  // forwarded: hop limit is not 255
	l.record(4, 255, netip.MustParseAddr("192.0.2.67"), v3[:10], start)                            // truncated address list
	l.record(4, 255, netip.MustParseAddr("192.0.2.68"), []byte{0x22, 1, 90, 0, 0, 1, 0, 0}, start) // not an advertisement
	l.record(4, 255, netip.MustParseAddr("fe80::4"), v2, start)                                    // VRRPv2 carries IPv4 only

	snap := l.snapshot(start.Add(time.Duration(vrrpMaxArrivals-1)*time.Second).UnixMilli(), start)
	if len(snap.Advertisers) != 3 {
		t.Fatalf("advertisers = %+v", snap.Advertisers)
	}
	var got VRRPAdvertiser
	for _, ad := range snap.Advertisers {
		switch ad.Source {
		case peer.String():
			got = ad
		case "192.0.2.9":
			if ad.Priority != 0 || ad.Version != 2 || ad.IntervalMS != 3000 {
				t.Errorf("VRRPv2: %+v", ad)
			}
		case "fe80::3":
			if ad.IntervalMS != 500 || len(ad.Addresses) != 1 || ad.Addresses[0] != "2001:db8::1" {
				t.Errorf("IPv6: %+v", ad)
			}
		}
	}
	if got.Interface != "eth3" || got.VRID != 1 || got.Priority != 90 || got.IntervalMS != 1000 ||
		len(got.Addresses) != 1 || got.Addresses[0] != "192.168.1.1" ||
		!got.FirstSeen.Equal(start) || !got.LastSeen.Equal(start.Add((vrrpMaxArrivals+1)*time.Second)) {
		t.Fatalf("sender: %+v", got)
	}
	// The ring keeps the newest hour and returns arrivals after since, oldest first.
	want := []int64{start.Add(vrrpMaxArrivals * time.Second).UnixMilli(), start.Add((vrrpMaxArrivals + 1) * time.Second).UnixMilli()}
	if len(got.Arrivals) != 2 || got.Arrivals[0] != want[0] || got.Arrivals[1] != want[1] {
		t.Fatalf("arrivals = %v, want %v", got.Arrivals, want)
	}
	if l.snapshot(0, start).Advertisers[0].Arrivals != nil {
		t.Error("arrivals must be opt-in")
	}
}

func TestVRRPEndpoint(t *testing.T) {
	get := func(s *Server, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	if rec := get(&Server{}, "/v1/vrrp"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("without a listener: %d", rec.Code)
	}
	s := &Server{vrrp: newVRRPListener(time.Unix(5, 0))}
	if rec := get(s, "/v1/vrrp?since=-1"); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad since: %d", rec.Code)
	}
	rec := get(s, "/v1/vrrp?since=1")
	var snap VRRPSnapshot
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &snap) != nil || !snap.ListeningSince.Equal(time.Unix(5, 0)) {
		t.Fatalf("snapshot: %d %s", rec.Code, rec.Body)
	}
}
