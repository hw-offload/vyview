package live

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hw-offload/vyview/internal/collect"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/system"
)

func TestOverviewTop(t *testing.T) {
	store := ring.NewStore(10)
	up := 5000.0
	sys := system.Snapshot{UptimeSeconds: &up,
		Memory:     &system.Memory{TotalBytes: 100, AvailableBytes: 50},
		Thermals:   []system.ThermalSensor{{Name: "CPU Cluster", TempC: 58}},
		Fans:       []system.FanSensor{{Name: "Fan controller · fan1", RPM: 605}, {Name: "Fan controller · fan2", RPM: 0}},
		PowerRails: []system.PowerSensor{{Name: "USB Power Delivery", Watts: 9.4}},
	}
	net := collect.InterfaceSnapshot{Interfaces: []collect.Interface{
		{Name: "lo", Kind: "Loopback", State: "Up", LinkUp: true},
		{Name: "eth0", Kind: "Ethernet", State: "Up", SL: "u/u", AdminUp: true, LinkUp: true, SpeedMbps: 10000},
		{Name: "eth0.6", Kind: "VLAN", InfoKind: "vlan", VLANID: 6, Parent: "eth0", Depth: 1, State: "Up", LinkUp: true},
		{Name: "pppoe0", Kind: "PPPoE", Parent: "eth0.6", Depth: 2, State: "Up", LinkUp: true},
		{Name: "eth1", Kind: "Ethernet", State: "Down", SL: "u/D", AdminUp: true},
		{Name: "veth-podma-c403", Kind: "Ethernet", InfoKind: "veth", State: "Up", LinkUp: true},
	}}
	store.Record(time.Now(), sys, net)
	p := NewProvider(store)
	p.JournalFn, p.ConfigRoot = nil, nil
	o, err := p.Overview(context.Background(), "live", "")
	if err != nil {
		t.Fatal(err)
	}
	var health []string
	for _, v := range o.Health {
		health = append(health, v.Title+"="+v.Status)
	}
	// Power has no known limit, so it claims no verdict; a fitted fan that stands still does.
	if got := strings.Join(health, " "); got != "Temperature=ok Fans=warning Power=info" {
		t.Errorf("health cards: %s", got)
	}
	for _, g := range o.Clusters {
		for _, v := range g.Vitals {
			switch v.Title {
			case "CPU", "Temperature", "Fans", "Power", "Ports":
				t.Errorf("%s is shown above and must not repeat in cluster %s", v.Title, g.ID)
			}
		}
	}
	if len(o.Ports) != 2 || o.Ports[0].Name != "eth0" || o.Ports[0].Speed != "10G" || strings.Join(o.Ports[0].Children, " ") != "eth0.6 pppoe0" {
		t.Fatalf("ports: %+v", o.Ports)
	}
	if e := o.Ports[1]; e.Name != "eth1" || e.Status != "Down" || e.Fault != "" {
		t.Errorf("a port without a cable is not a fault: %+v", e)
	}

	stale := ring.NewStore(10)
	stale.Record(time.Now().Add(-time.Hour), sys, net)
	p = NewProvider(stale)
	p.JournalFn, p.ConfigRoot = nil, nil
	if o, err = p.Overview(context.Background(), "live", ""); err != nil || len(o.Ports) != 0 || len(o.Health) != 0 {
		t.Errorf("a stale sample must not show as current: %+v %+v (%v)", o.Ports, o.Health, err)
	}
}

func TestPortFaultsAreErrorsNotDrops(t *testing.T) {
	up := collect.Interface{Name: "eth3", Kind: "Ethernet", State: "Up", LinkUp: true, HasStats: true}
	half := collect.Interface{Name: "eth4", Kind: "Ethernet", State: "Up", LinkUp: true, Duplex: "half"}
	down := up
	down.Name, down.State, down.LinkUp = "eth0", "Down", false
	ports := portTiles(ring.Snapshot{
		Interfaces: collect.InterfaceSnapshot{Interfaces: []collect.Interface{down, up, half}},
		Rates:      map[string]ring.InterfaceRates{"eth0": {TxDropWin: 18}, "eth3": {RxErrWin: 2, RxDropWin: 2225}},
	})
	if p := ports[0]; p.Fault != "" || p.Drops != "" {
		t.Errorf("a port without a link cannot send, so its drops mean nothing: %+v", p)
	}
	if p := ports[1]; p.Fault != "2 rx err" || p.Drops != "2225 rx drop" {
		t.Errorf("errors are the fault, drops are only listed: %+v", p)
	}
	if p := ports[2]; p.Fault != "half duplex" {
		t.Errorf("half duplex is a fault: %+v", p)
	}
}
