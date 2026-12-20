package demo

import (
	"strings"
	"testing"
)

func exampleTrafficFlows() []TrafficFlow {
	f := func(talker, name, src, dst, dstName, proto string, bytes uint64) TrafficFlow {
		return TrafficFlow{Talker: talker, TalkerName: name, Src: src, Dst: dst, DstName: dstName, Proto: proto, State: "ESTABLISHED", Bytes: bytes}
	}
	return []TrafficFlow{
		f("10.0.0.5", "laptop", "10.0.0.5:50000", "203.0.113.9:443", "", "tcp", 9000),
		f("10.0.0.5", "laptop", "10.0.0.5:50001", "203.0.113.9:443", "", "tcp", 1000),
		f("10.0.0.5", "laptop", "10.0.0.5:50002", "10.0.1.6:445", "nas", "tcp", 4000),
		f("10.0.0.7", "", "10.0.0.7:40000", "198.51.100.1:443", "", "tcp", 3000),
		f("10.0.0.8", "tv", "10.0.0.8:5353", "224.0.0.251:5353", "", "udp", 50),
		// Inbound through a port forward: the local end is the destination.
		{Talker: "10.0.1.6", TalkerName: "nas", Src: "198.51.100.77:61000", Dst: "10.0.1.6:443", DstName: "nas", Proto: "tcp", State: "ESTABLISHED", Bytes: 2000, Inbound: true},
	}
}

func TestBuildHostTrafficSankeyLinksTalkersToPeers(t *testing.T) {
	tr := BuildHostTraffic(exampleTrafficFlows(), 6, 6)
	if tr == nil {
		t.Fatal("no traffic built from six flows")
	}
	sk := tr.Sankey
	if got := sk.Left[0].Label; got != "laptop" {
		t.Fatalf("biggest talker first: got %q", got)
	}
	var right []string
	for _, n := range sk.Right {
		right = append(right, n.Label)
	}
	joined := strings.Join(right, " | ")
	// Two flows to the same ip:port are one destination.
	if strings.Count(joined, "203.0.113.9:443") != 1 {
		t.Fatalf("destinations not merged by ip:port: %s", joined)
	}
	if !strings.Contains(joined, "198.51.100.77 (inbound)") {
		t.Fatalf("inbound flow should name the remote opener: %s", joined)
	}
	if len(sk.Links) == 0 || !strings.HasPrefix(sk.Links[0].D, "M") {
		t.Fatalf("links need SVG paths: %+v", sk.Links)
	}
	for _, l := range sk.Links {
		if l.Title == "" {
			t.Fatal("every link needs a readable title")
		}
	}
}

func TestBuildHostTrafficGroupsTheTail(t *testing.T) {
	var flows []TrafficFlow
	for i := range 12 {
		ip := "10.0.0." + string(rune('a'+i))
		flows = append(flows, TrafficFlow{Talker: ip, Src: ip + ":1", Dst: "192.0.2." + string(rune('a'+i)) + ":443", Proto: "tcp", Bytes: uint64(1000 - i)})
	}
	sk := BuildHostTraffic(flows, 12, 12).Sankey
	if len(sk.Left) != sankeyTalkers+1 || sk.Left[len(sk.Left)-1].Label != "other (6)" {
		t.Fatalf("left column: want top %d plus other (6), got %+v", sankeyTalkers, sk.Left)
	}
	if len(sk.Right) != sankeyPeers+1 || sk.Right[len(sk.Right)-1].Label != "other (4)" {
		t.Fatalf("right column: want top %d plus other (4), got %+v", sankeyPeers, sk.Right)
	}
}

func TestBuildHostTrafficBiggestFlowsAndSample(t *testing.T) {
	tr := BuildHostTraffic(exampleTrafficFlows(), 6, 4210)
	if len(tr.Biggest) != 6 || tr.Biggest[0].Bytes != "8.8 KiB" || tr.Biggest[len(tr.Biggest)-1].Bytes != "50 B" {
		t.Fatalf("biggest flows not sorted by bytes: %+v", tr.Biggest)
	}
	b := tr.Biggest[0]
	if b.Src != "10.0.0.5" || b.SrcPort != "50000" || b.Dst != "203.0.113.9" || b.DstPort != "443" || b.Proto != "TCP" {
		t.Fatalf("flow columns: %+v", b)
	}
	if want := "Built from 6 of " + groupDigits(4210) + " active flows"; !strings.Contains(tr.Sample, want) {
		t.Fatalf("sample note %q lacks %q", tr.Sample, want)
	}
}

func TestBuildHostTrafficCapsTheFlowTable(t *testing.T) {
	var flows []TrafficFlow
	for i := range 40 {
		flows = append(flows, TrafficFlow{Talker: "10.0.0.1", Src: "10.0.0.1:1", Dst: "192.0.2.1:443", Proto: "tcp", Bytes: uint64(i)})
	}
	if got := len(BuildHostTraffic(flows, 40, 40).Biggest); got != biggestFlows {
		t.Fatalf("flow table rows: got %d, want %d", got, biggestFlows)
	}
}

func TestBuildHostTrafficWithoutBytes(t *testing.T) {
	flows := exampleTrafficFlows()
	for i := range flows {
		flows[i].Bytes = 0
	}
	if tr := BuildHostTraffic(flows, 6, 6); tr != nil {
		t.Fatalf("without byte accounting there is nothing to weigh: %+v", tr)
	}
	if BuildHostTraffic(nil, 0, 0) != nil {
		t.Fatal("no flows, no traffic card")
	}
}
