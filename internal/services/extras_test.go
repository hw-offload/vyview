package services

import (
	"context"
	"testing"
	"testing/fstest"

	"github.com/hw-offload/vyview/internal/collect"
	"github.com/hw-offload/vyview/internal/containers"
	"github.com/hw-offload/vyview/internal/vyosconfig"
)

func TestCollectDHCPPoolsVRRPIPsecAndContainers(t *testing.T) {
	cfg := vyosconfig.Parse(`service {
  dhcp-server {
    shared-network-name LAN {
      subnet 192.168.10.0/24 {
        range 0 {
          start "192.168.10.100"
          stop "192.168.10.199"
        }
      }
    }
  }
}
container {
  name pihole {
    image "pihole/pihole:latest"
    network "lan-net"
  }
}
high-availability {
  vrrp {
    group LAN-GW {
      interface "eth4"
      vrid "10"
      priority "200"
      address 192.168.10.1/24 {
      }
      address "2001:db8::1/64"
    }
  }
}
vpn {
  ipsec {
    site-to-site {
      peer 198.51.100.10 {
        authentication {
          mode "pre-shared-secret"
          pre-shared-secret "TOP-SECRET"
        }
        local-address "203.0.113.5"
        vti {
          bind "vti0"
        }
      }
    }
  }
}
`)

	fsys := fstest.MapFS{
		"run/kea/dhcp4-leases.csv": {Data: []byte(
			"address,hwaddr,client_id,valid_lifetime,expire,subnet_id,fqdn_fwd,fqdn_rev,hostname,state\n" +
				"192.168.10.101,aa:bb:cc:dd:ee:01,,3600,4102444800,1,0,0,laptop,0\n" +
				"192.168.10.102,aa:bb:cc:dd:ee:02,,3600,4102444800,1,0,0,phone,0\n" +
				"192.168.10.103,aa:bb:cc:dd:ee:03,,3600,1000,1,0,0,expired,0\n",
		)},
	}

	pools := CollectDHCPPools(fsys, cfg, 2000000000)
	if len(pools) != 1 || pools[0].Network != "LAN" || pools[0].Capacity != 100 || pools[0].ActiveLeases != 2 {
		t.Fatalf("unexpected DHCP pools: %+v", pools)
	}

	ifaces := []collect.Interface{
		{Name: "eth4", Kind: "Ethernet", LinkUp: true, Addresses: []collect.Address{{CIDR: "192.168.10.1/24", Scope: "IPv4"}}},
		{Name: "vti0", Kind: "IPsec", LinkUp: true},
	}

	vrrp := CollectVRRP(cfg, ifaces)
	if len(vrrp) != 1 || vrrp[0].Name != "LAN-GW" || vrrp[0].State != "ACTIVE" || vrrp[0].VRID != "10" {
		t.Fatalf("unexpected VRRP groups: %+v", vrrp)
	}
	if got := vrrp[0].Addresses; len(got) != 2 || !got[0].Bound || got[1].CIDR != "2001:db8::1/64" || got[1].Bound {
		t.Fatalf("unexpected per-address VRRP bindings: %+v", got)
	}

	peers := CollectIPsec(cfg, ifaces)
	if len(peers) != 1 || peers[0].Name != "198.51.100.10" || peers[0].State != "Up" || peers[0].BindIface != "vti0" {
		t.Fatalf("unexpected IPsec peers: %+v", peers)
	}

	// Config fallback when vyview-probe cannot reach Podman.
	unavailable := func(context.Context) (containers.Snapshot, error) {
		return containers.Snapshot{}, containers.ErrUnavailable
	}
	for _, fetch := range []ContainerFetcher{nil, unavailable} {
		cfgConts := CollectContainers(context.Background(), fetch, cfg)
		if len(cfgConts) != 1 || cfgConts[0].Name != "pihole" || cfgConts[0].Source != "config.boot" {
			t.Fatalf("unexpected fallback containers: %+v", cfgConts)
		}
	}

	// Live snapshot from vyview-probe.
	live := func(context.Context) (containers.Snapshot, error) {
		return containers.Snapshot{Containers: []containers.Container{
			{Name: "adguard", Image: "adguard/adguardhome:latest", State: "running", Status: "Up 4 days", Networks: []containers.Attachment{{Network: "lan"}}},
			{Name: "node-exporter", Image: "prom/node-exporter", State: "running", HostNetwork: true},
		}}, nil
	}
	liveConts := CollectContainers(context.Background(), live, cfg)
	if len(liveConts) != 2 || liveConts[0].Name != "adguard" || liveConts[0].State != "running" || liveConts[0].Network != "lan" || liveConts[0].Source != "podman.sock" {
		t.Fatalf("unexpected live podman containers: %+v", liveConts)
	}
	if liveConts[1].Network != "host" || liveConts[1].Status != "running" {
		t.Fatalf("unexpected host-network container: %+v", liveConts[1])
	}
}

func TestCollectDHCPPoolsCountsVyOSKeaLeases(t *testing.T) {
	cfg := vyosconfig.Parse(`service {
  dhcp-server {
    shared-network-name LAN {
      subnet 192.0.2.0/24 {
        range 0 {
          start "192.0.2.100"
          stop "192.0.2.199"
        }
      }
    }
  }
}`)
	header := "address,hwaddr,client_id,valid_lifetime,expire,subnet_id,fqdn_fwd,fqdn_rev,hostname,state,user_context,pool_id\n"
	fsys := fstest.MapFS{
		"config/dhcp/dhcp4-leases.csv.2": {Data: []byte(header + "192.0.2.100,aa:bb:cc:00:00:01,,86400,4102444800,1,0,0,a,0,,0\n")},
		"config/dhcp/dhcp4-leases.csv":   {Data: []byte(header + "192.0.2.101,aa:bb:cc:00:00:02,,86400,4102444800,1,0,0,b,0,,0\n")},
	}
	pools := CollectDHCPPools(fsys, cfg, 1_800_000_000)
	if len(pools) != 1 || pools[0].ActiveLeases != 2 {
		t.Fatalf("pools = %+v; VyOS keeps Kea leases in /config/dhcp", pools)
	}
}
