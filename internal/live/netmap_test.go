package live

import (
	"testing"

	"github.com/hw-offload/vyview/internal/routing"
)

func TestNetMapOSPFMergesVersionsAndSkipsUnfinishedAdjacencies(t *testing.T) {
	got := netMapOSPF(routing.OSPFTopology{
		Neighbors: []routing.OSPFNeighbor{
			{RouterID: "10.255.0.2", Address: "10.0.12.2", Interface: "eth2", State: "Full/DR", Version: 2},
			{RouterID: "10.255.0.2", Interface: "eth2", State: "Full", Version: 3},
			{RouterID: "10.255.0.3", Address: "10.0.13.3", Interface: "eth3", State: "ExStart/DROther", Version: 2},
		},
		Routers: []routing.OSPFRouter{{RouterID: "10.255.0.4", Hops: 2, Parent: "10.255.0.2", Stubs: []string{"10.21.0.0/24"}}},
	})
	if len(got.Neighbors) != 1 || got.Neighbors[0].Versions != "OSPFv2, OSPFv3" || got.Neighbors[0].Addr != "10.0.12.2" {
		t.Fatalf("neighbors = %+v", got.Neighbors)
	}
	if len(got.Routers) != 1 || got.Routers[0].Parent != "10.255.0.2" {
		t.Fatalf("routers = %+v", got.Routers)
	}
}
