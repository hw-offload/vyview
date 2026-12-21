package live

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/hw-offload/vyview/internal/collect"
	"github.com/hw-offload/vyview/internal/demo"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/system"
	"github.com/hw-offload/vyview/internal/vyosconfig"
)

const leaseConfigText = `service {
  dhcp-server {
    high-availability {
      remote "192.0.2.2"
      status "primary"
    }
    shared-network-name LAN {
      option {
        domain-name "home.arpa"
      }
      subnet 192.0.2.0/24 {
        lease "14400"
        option {
          default-router "192.0.2.1"
          name-server "192.0.2.1"
          name-server "192.0.2.3"
        }
        range 0 {
          start "192.0.2.100"
          stop "192.0.2.149"
        }
        range 1 {
          start "192.0.2.200"
          stop "192.0.2.209"
        }
        static-mapping nas {
          ip-address "192.0.2.20"
          mac "aa:bb:cc:00:00:20"
        }
        subnet-id "1"
      }
    }
  }
  dhcpv6-server {
    shared-network-name LAN6 {
      interface "eth1"
      subnet 2001:db8:1::/64 {
        range 1 {
          start "2001:db8:1::1000"
          stop "2001:db8:1::10ff"
        }
        prefix-delegation {
          prefix 2001:db8:f000:: {
            delegated-length "60"
            prefix-length "52"
          }
        }
        static-mapping nas {
          duid "00:03:00:01:aa:bb:cc:00:00:20"
          ipv6-address "2001:db8:1::20"
        }
        subnet-id "1"
      }
    }
  }
  router-advert {
    interface eth1 {
      managed-flag
      name-server "2001:db8:1::1"
      dnssl "home.arpa"
      prefix ::/64 {
        base-interface "eth0"
        valid-lifetime "86400"
      }
    }
  }
}`

func TestLeaseConfigReadsPoolsMappingsAndAdvertisements(t *testing.T) {
	cfg := readLeaseConfig(vyosconfig.Parse(leaseConfigText))
	if !cfg.configured {
		t.Fatal("not configured")
	}
	if len(cfg.pools) != 3 {
		t.Fatalf("pools = %+v", cfg.pools)
	}
	lan, lan6, pd := cfg.pools[0], cfg.pools[1], cfg.pools[2]
	if lan.Name != "LAN" || lan.Size != 60 || lan.Lease != 4*time.Hour || lan.Router != "192.0.2.1" || lan.DNS != "192.0.2.1, 192.0.2.3" ||
		lan.Domain != "home.arpa" || lan.Range != "192.0.2.100 – 192.0.2.149, 192.0.2.200 – 192.0.2.209" {
		t.Fatalf("LAN = %+v", lan)
	}
	if lan6.Family != 6 || lan6.Size != 256 || lan6.Iface != "eth1" || lan6.Lease != 24*time.Hour {
		t.Fatalf("LAN6 = %+v", lan6)
	}
	if !pd.Delegation || pd.Subnet != "2001:db8:f000::/52" || pd.Size != 256 || pd.Range != "/60 delegations" {
		t.Fatalf("PD = %+v", pd)
	}
	if len(cfg.static) != 2 || cfg.static[0].IP != "192.0.2.20" || cfg.static[1].IPv6 != "2001:db8:1::20" {
		t.Fatalf("static = %+v", cfg.static)
	}
	if cfg.ha != "active-active with 192.0.2.2, this server primary" {
		t.Fatalf("ha = %q", cfg.ha)
	}
	if len(cfg.ra) != 1 {
		t.Fatalf("ra = %+v", cfg.ra)
	}
	ra := cfg.ra[0]
	if !ra.Managed || ra.Other || ra.Lifetime != "30 min" || ra.Preference != "medium" || ra.MTU != "not set" || ra.Interval != "198 – 600 s" ||
		strings.Join(ra.DNS, ",") != "2001:db8:1::1" || strings.Join(ra.Search, ",") != "home.arpa" {
		t.Fatalf("ra = %+v", ra)
	}
	if p := ra.Prefixes[0]; p.Prefix != "::/64" || !p.Autonomous || !p.OnLink || p.Valid != "1 d" || p.Preferred != "4 h" || p.Note != "from eth0" {
		t.Fatalf("prefix = %+v", p)
	}
}

func TestHostSectionsShowLeasesOnlyWhenConfigured(t *testing.T) {
	ids := func(s []demo.Section) string {
		var out []string
		for _, x := range s {
			out = append(out, x.ID)
		}
		return strings.Join(out, ",")
	}
	if got := ids(hostSectionsFor(nil)); got != "talkers,map,neighbors" {
		t.Fatalf("no lease service: %s", got)
	}
	if got := ids(hostSectionsFor(vyosconfig.Parse(leaseConfigText))); got != "talkers,map,leases,neighbors" {
		t.Fatalf("with DHCP: %s", got)
	}
	if got := ids(hostSectionsFor(vyosconfig.Parse("service {\n  dhcp-server {\n    disable\n  }\n}"))); got != "talkers,map,neighbors" {
		t.Fatalf("a disabled server: %s", got)
	}
}

func TestLiveLeasesTabAndOverviewCard(t *testing.T) {
	store := ring.NewStore(8)
	store.Record(time.Now(), system.Snapshot{Hostname: "vyos"}, collect.InterfaceSnapshot{
		Interfaces: []collect.Interface{
			{Index: 2, Name: "eth1", Kind: "Ethernet", State: "Up", SL: "u/u", LinkUp: true, AdminUp: true, Addresses: []collect.Address{{CIDR: "192.0.2.1/24", Scope: "IPv4"}}},
		},
		Neighbors: []collect.Neighbor{
			{IP: "192.0.2.101", Family: 4, MAC: "aa:bb:cc:00:00:01", IfName: "eth1", State: "Reachable"},
			{IP: "2001:db8:1:0:a8bb:ccff:fe00:1", Family: 6, MAC: "aa:bb:cc:00:00:01", IfName: "eth1", State: "Stale"},
		},
	})
	v4 := "address,hwaddr,client_id,valid_lifetime,expire,subnet_id,fqdn_fwd,fqdn_rev,hostname,state,user_context,pool_id\n" +
		"192.0.2.101,aa:bb:cc:00:00:01,,14400,4102444800,1,0,0,laptop,0,,0\n"
	v6 := "address,duid,valid_lifetime,expire,subnet_id,pref_lifetime,lease_type,iaid,prefix_len,fqdn_fwd,fqdn_rev,hostname,hwaddr,state,user_context,hwtype,hwaddr_source,pool_id\n" +
		"2001:db8:1::1001,00:03:00:01:aa:bb:cc:00:00:01,86400,4102444800,1,43200,0,1,128,0,0,laptop,aa:bb:cc:00:00:01,0,,1,2,0\n"
	prov := NewProvider(store)
	prov.ConfigRoot = fstest.MapFS{
		"config/config.boot":           {Data: []byte(leaseConfigText)},
		"config/dhcp/dhcp4-leases.csv": {Data: []byte(v4)},
		"config/dhcp/dhcp6-leases.csv": {Data: []byte(v6)},
	}
	handler, err := demo.HandlerWithProvider(prov)
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) string {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d", path, rec.Code)
		}
		return rec.Body.String()
	}
	body := get("/clients?tab=leases&q=laptop")
	for _, w := range []string{`id="leases-title"`, ">laptop<", "192.0.2.101", "2001:db8:1::1001", "2001:db8:1:0:a8bb:ccff:fe00:1",
		"lease-tag-eui", "RFC 8064", "DHCPv4 pools", "MAC-based IPv6 (EUI-64)",
		"SLAAC and DHCPv6 addresses", "active-active with 192.0.2.2", `id="lease-details"`} {
		if !strings.Contains(body, w) {
			t.Errorf("leases tab: missing %q", w)
		}
	}
	if all := get("/clients?tab=leases"); !strings.Contains(all, ">nas<") || !strings.Contains(all, "reservation") {
		t.Error("a static mapping without a lease is listed as a reservation")
	}
	if strings.Contains(body, `id="firewall-rules"`) {
		t.Error("the Leases tab draws no generic records card")
	}
	if !strings.Contains(get("/clients"), `?tab=leases`) {
		t.Error("the Hosts rail lists the Leases tab")
	}
	o, err := prov.Overview(context.Background(), "live", "")
	if err != nil {
		t.Fatal(err)
	}
	var card *demo.Vital
	for _, g := range o.Clusters {
		for i := range g.Vitals {
			if g.Vitals[i].ID == demo.CardDHCPPools {
				card = &g.Vitals[i]
			}
		}
	}
	if card == nil || card.Path != "/clients?tab=leases" || card.Detail != "LAN 1 / 60 · IPv6 1 · 1 EUI-64" {
		t.Fatalf("DHCP pools card = %+v", card)
	}
}

// A configured DHCP server has a card from the start: 0 % with no clients, and
// "leases not readable" (not a made-up 0 %) when vyview cannot read Kea's files.
func TestDHCPPoolsCardShowsAConfiguredServerWithoutClients(t *testing.T) {
	cfg := `service {
  dhcp-server {
    shared-network-name LAB {
      subnet 10.16.10.0/24 {
        range 0 {
          start "10.16.10.100"
          stop "10.16.10.199"
        }
        subnet-id "1"
      }
    }
  }
}`
	header := "address,hwaddr,client_id,valid_lifetime,expire,subnet_id,fqdn_fwd,fqdn_rev,hostname,state,user_context,pool_id\n"
	for _, tc := range []struct {
		name                  string
		fsys                  fstest.MapFS
		value, status, detail string
	}{
		{"no clients yet", fstest.MapFS{"config/config.boot": {Data: []byte(cfg)}, "config/dhcp/dhcp4-leases.csv": {Data: []byte(header)}},
			"0\u00a0%", "ok", "LAB 10.16.10.0/24 · 0 / 100 leases"},
		{"lease files not readable", fstest.MapFS{"config/config.boot": {Data: []byte(cfg)}},
			"—", "unknown", "LAB 10.16.10.0/24 · 100 addresses · leases not readable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prov := NewProvider(ring.NewStore(4))
			prov.ConfigRoot = tc.fsys
			o, err := prov.Overview(context.Background(), "live", "")
			if err != nil {
				t.Fatal(err)
			}
			var card *demo.Vital
			for _, g := range o.Clusters {
				for i := range g.Vitals {
					if g.Vitals[i].ID == demo.CardDHCPPools {
						card = &g.Vitals[i]
					}
				}
			}
			if card == nil || card.Value != tc.value || card.Status != tc.status || card.Detail != tc.detail {
				t.Fatalf("DHCP pools card = %+v", card)
			}
		})
	}
}
