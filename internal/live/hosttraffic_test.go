package live

import (
	"net/netip"
	"strconv"
	"testing"

	"github.com/hw-offload/vyview/internal/probe"
)

func TestHostTrafficFlowsPicksTheLocalEnd(t *testing.T) {
	own := map[netip.Addr]bool{netip.MustParseAddr("192.168.1.185"): true}
	names := map[string]string{"192.168.1.101": "workstation", "192.168.1.6": "nas"}
	got := hostTrafficFlows([]probe.ConntrackFlow{
		{Protocol: "tcp", State: "ESTABLISHED", Src: "192.168.1.101:50000", Dst: "1.1.1.1:443", Bytes: 900},
		{Protocol: "tcp", State: "ESTABLISHED", Src: "198.51.100.7:61000", Dst: "192.168.1.6:443", Bytes: 500}, // port forward
		{Protocol: "udp", Src: "192.168.1.185:40000", Dst: "9.9.9.9:53", Bytes: 60},                            // the router itself
		{Protocol: "udp", Src: "192.168.1.101:53000", Dst: "192.168.1.185:53", Bytes: 80},                      // a client asking the router
		{Protocol: "icmp", Src: "203.0.113.9", Dst: "192.168.1.185", Bytes: 84},                                // the internet pinging the router
	}, own, func(ip string) string { return names[ip] })
	if len(got) != 3 {
		t.Fatalf("want 3 client flows, got %d: %+v", len(got), got)
	}
	if got[0].Talker != "192.168.1.101" || got[0].TalkerName != "workstation" || got[0].Inbound || got[0].DstName != "" {
		t.Errorf("outbound flow = %+v", got[0])
	}
	if got[1].Talker != "192.168.1.6" || !got[1].Inbound || got[1].TalkerName != "nas" || got[1].SrcName != "" {
		t.Errorf("inbound flow = %+v", got[1])
	}
	if got[2].Talker != "192.168.1.101" || got[2].DstName != "" {
		t.Errorf("client to router = %+v", got[2])
	}
}

func TestConntrackPagesKeepTheirRowLimit(t *testing.T) {
	ct := probe.ConntrackSnapshot{Total: conntrackSample}
	for i := range conntrackSample {
		ct.Flows = append(ct.Flows, probe.ConntrackFlow{Family: "ipv4", Protocol: "tcp", Src: "10.0.0.1:" + strconv.Itoa(1000+i), Dst: "192.0.2.1:443", NAT: "SNAT → 203.0.113.5"})
	}
	if got := len(conntrackView(ct, true).Sections[0].Records); got != conntrackRows {
		t.Errorf("conntrack rows = %d, want %d", got, conntrackRows)
	}
	if got := len(natTranslationSection(ct).Records); got != conntrackRows {
		t.Errorf("NAT translation rows = %d, want %d", got, conntrackRows)
	}
	if len(ct.Flows) != conntrackSample {
		t.Error("capping a page must not shorten the shared sample")
	}
}
