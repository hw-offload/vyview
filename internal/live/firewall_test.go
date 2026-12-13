package live

import (
	"slices"
	"testing"

	"github.com/mihakralj/vyview/internal/demo"
	"github.com/mihakralj/vyview/internal/probe"
	"github.com/mihakralj/vyview/internal/vyosconfig"
)

const zonedFirewall = `firewall {
  flowtable FT01 {
    interface "eth0"
    interface "eth1"
    offload "software"
  }
  group {
    port-group WEB {
      port "80"
      port "443"
    }
    network-group INT-V4 {
      description "Internal"
      network "192.0.2.0/24"
      include "LAB"
    }
    interface-group LANS {
      interface "eth1"
    }
    address-group DNS {
      address "192.0.2.53"
    }
  }
  ipv4 {
    forward {
      filter {
        rule 5 {
          action "offload"
          offload-target "FT01"
        }
      }
    }
    name EXT-LOC {
      default-action "drop"
      rule 10 {
        action "accept"
        state "established"
      }
      rule 20 {
        action "drop"
      }
    }
  }
  ipv6 {
    name EXT-LOC {
      default-action "drop"
      rule 10 {
        action "accept"
      }
    }
  }
  zone EXT {
    member {
      interface "eth0"
    }
  }
  zone LOC {
    local-zone
    from EXT {
      firewall {
        name "EXT-LOC"
        ipv6-name "EXT-LOC"
      }
    }
  }
}`

func sectionIDs(p demo.Page) []string {
	var ids []string
	for _, s := range p.Sections {
		ids = append(ids, s.ID)
	}
	return ids
}

func TestFirewallViewSubpages(t *testing.T) {
	page := firewallView(vyosconfig.Parse(zonedFirewall), probe.NftSnapshot{}, false)
	if got := sectionIDs(page); !slices.Equal(got, []string{"zones", "rules", "groups", "flowtables"}) {
		t.Fatalf("sections = %v", got)
	}
	rules := page.Sections[1].Records
	var groups []string
	for _, r := range rules {
		if !slices.Contains(groups, r.Group) {
			groups = append(groups, r.Group)
		}
	}
	if !slices.Equal(groups, []string{"IPv4 forward filter", "IPv4 EXT-LOC", "IPv6 EXT-LOC"}) {
		t.Errorf("rule groups = %v", groups)
	}
	i := slices.IndexFunc(page.ZonePolicies, func(p demo.ZonePolicy) bool { return p.From == "EXT" && p.To == "LOC" })
	if i < 0 || len(page.ZonePolicies[i].RuleIDs) != 3 || page.ZonePolicies[i].Action != "mixed" {
		t.Errorf("EXT → LOC must resolve to both EXT-LOC chains: %+v", page.ZonePolicies)
	}
	var kinds, names []string
	for _, g := range page.Sections[2].Records {
		kinds, names = append(kinds, g.Group), append(names, g.Name)
	}
	if !slices.Equal(kinds, []string{"Address groups", "Network groups", "Port groups", "Interface groups"}) || !slices.Equal(names, []string{"DNS", "INT-V4", "WEB", "LANS"}) {
		t.Errorf("groups = %v %v", kinds, names)
	}
	if v := page.Sections[2].Records[1].Values; v[0] != "192.0.2.0/24, include LAB" || v[1] != "Internal" {
		t.Errorf("network group values = %v", v)
	}

	bare := firewallView(vyosconfig.Parse(`firewall {
  ipv4 {
    input {
      filter {
        rule 10 {
          action "accept"
        }
      }
    }
  }
}`), probe.NftSnapshot{}, false)
	if got := sectionIDs(bare); !slices.Equal(got, []string{"rules", "groups"}) || len(bare.ZonePolicies) != 0 {
		t.Errorf("unused zones/flowtables must not appear: %v, %d policies", got, len(bare.ZonePolicies))
	}
}

func TestFirewallViewMapsNftablesChains(t *testing.T) {
	nft := probe.NftSnapshot{Rules: []probe.NftRule{
		{Family: "ip", Table: "vyos_filter", Chain: "NAME_EXT-LOC", Handle: 7, Verdict: "accept", Match: "ct state established"},
		{Family: "ip6", Table: "vyos_filter", Chain: "NAME6_EXT-LOC", Handle: 8, Verdict: "drop", Match: "any"},
		{Family: "ip", Table: "vyos_filter", Chain: "VYOS_FORWARD_filter", Handle: 9, Verdict: "accept", Match: "any"},
		{Family: "ip6", Table: "vyos_filter", Chain: "VYOS_IPV6_INPUT_filter", Handle: 10, Verdict: "jump", Match: "any"},
		{Family: "bridge", Table: "vyos_filter", Chain: "VYOS_PREROUTING_filter", Handle: 11, Verdict: "accept", Match: "any"},
		{Family: "ip", Table: "vyos_filter", Chain: "VZONE_EXT", Handle: 12, Verdict: "jump", Match: "iifname eth0"},
		{Family: "ip", Table: "vyos_filter", Chain: "VYOS_STATE_POLICY", Handle: 13, Verdict: "accept", Match: "ct state established"},
		{Family: "ip", Table: "raw", Chain: "VYOS_TCP_MSS", Handle: 14, Verdict: "accept", Match: "tcp flags syn"},
		{Family: "ip", Table: "vyos_nat", Chain: "POSTROUTING", Handle: 15, Verdict: "masquerade", Match: "oifname eth0"},
	}}
	page := firewallView(vyosconfig.Parse(zonedFirewall), nft, true)
	rules := page.Sections[1]
	var groups []string
	for _, r := range rules.Records {
		groups = append(groups, r.Group)
	}
	want := []string{"IPv4 EXT-LOC", "IPv6 EXT-LOC", "IPv4 forward filter", "IPv6 input filter", "Bridge prerouting filter"}
	if len(rules.Columns) != 4 || !slices.Equal(groups, want) {
		t.Fatalf("nftables rule groups = %q, want only configured chains %q", groups, want)
	}
	i := slices.IndexFunc(page.ZonePolicies, func(p demo.ZonePolicy) bool { return p.From == "EXT" && p.To == "LOC" })
	if i < 0 || !slices.Equal(page.ZonePolicies[i].RuleIDs, []string{"nft-0", "nft-1"}) {
		t.Errorf("zone policy must reference live chain rules: %+v", page.ZonePolicies)
	}
}
