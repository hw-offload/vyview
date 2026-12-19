package live

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/hw-offload/vyview/internal/collect"
	"github.com/hw-offload/vyview/internal/probe"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/system"
	"github.com/hw-offload/vyview/internal/vyosconfig"
)

func TestNATPageListsConfiguredRules(t *testing.T) {
	config := fstest.MapFS{"config/config.boot": {Data: []byte(`nat {
    source {
        rule 100 {
            description "LAN to internet"
            outbound-interface {
                name eth0
            }
            translation {
                address masquerade
            }
        }
        rule 110 {
            disable
            outbound-interface {
                name eth1
            }
            translation {
                address masquerade
            }
        }
    }
}
`)}}
	p := NewProvider(ring.NewStore(10))
	p.ConfigRoot = config
	if p.Meta(context.Background()).HiddenPaths["/nat"] {
		t.Fatal("configured NAT rules must make the nat page reachable without conntrack")
	}
	page, err := p.Page(context.Background(), "/nat", "live", "")
	if err != nil || len(page.Sections) != 1 || page.Sections[0].ID != "rules" {
		t.Fatalf("without conntrack only the rules are shown: %+v (%v)", page.Sections, err)
	}
	recs := page.Sections[0].Records
	if len(recs) != 2 || recs[0].Name != "Rule 100" || recs[0].Group != "Source NAT44" || recs[0].Status != "Configured" || recs[1].Status != "Disabled" {
		t.Fatalf("rules: %+v", recs)
	}
	if got := strings.Join(recs[0].Values, "|"); got != "eth0|all|any|any|masquerade|LAN to internet" {
		t.Fatalf("rule columns: %s", got)
	}

	rules := vyosconfig.ExtractNATRules(vyosconfig.Parse(string(config["config/config.boot"].Data)))
	both := natView(probe.ConntrackSnapshot{NATCount: 1, Flows: []probe.ConntrackFlow{{NAT: "SNAT → 203.0.113.42:1"}}}, true, rules)
	if len(both.Sections) != 2 || both.Sections[1].ID != "translations" || len(both.Sections[1].Records) != 1 {
		t.Fatalf("rules and translations belong on separate tabs: %+v", both.Sections)
	}
}

func TestServicesListLocalDNSEntries(t *testing.T) {
	const hosts = `system {
    static-host-mapping {
        host-name nas {
            alias files
            inet 192.0.2.6
            inet 2001:db8::6
        }
    }
}
`
	for _, tc := range []struct{ name, config, note string }{
		{"no forwarding", hosts, "DNS forwarding is not configured"},
		{"forwarding", hosts + "service {\n dns {\n  forwarding {\n   listen-address 192.0.2.1\n  }\n }\n}\n", "answers these names for its clients"},
		{"hosts file ignored", hosts + "service {\n dns {\n  forwarding {\n   ignore-hosts-file\n  }\n }\n}\n", "ignore-hosts-file"},
	} {
		p := NewProvider(ring.NewStore(10))
		p.ConfigRoot = fstest.MapFS{"config/config.boot": {Data: []byte(tc.config)}}
		page, err := p.Page(context.Background(), "/services", "live", "")
		if err != nil {
			t.Fatal(err)
		}
		last := page.Sections[len(page.Sections)-1]
		if last.ID != "dns" || len(last.Records) != 1 || last.Records[0].Name != "nas" || strings.Join(last.Records[0].Values, "|") != "192.0.2.6, 2001:db8::6|files" {
			t.Fatalf("%s: %+v", tc.name, last)
		}
		if !strings.Contains(page.TabNotes["dns"], tc.note) {
			t.Fatalf("%s: note %q", tc.name, page.TabNotes["dns"])
		}
	}
	for _, s := range serviceSections {
		if len(s.Records) != 0 {
			t.Fatal("the shared section list must stay free of records")
		}
	}
}

func TestContainerLinkIsNotAPhysicalPort(t *testing.T) {
	store := ring.NewStore(10)
	store.Record(time.Now(), system.Snapshot{}, collect.InterfaceSnapshot{Interfaces: []collect.Interface{
		{Name: "eth2", Kind: "Ethernet", State: "Down"},
		{Name: "veth-podma-c403", Kind: "Ethernet", InfoKind: "veth", State: "Up", LinkUp: true},
	}})
	page, err := NewProvider(store).Page(context.Background(), "/interfaces", "live", "")
	if err != nil || len(page.PhysicalPorts) != 1 || page.PhysicalPorts[0].Name != "eth2" || len(page.PhysicalPorts[0].Children) != 0 {
		t.Fatalf("want eth2 alone, got %+v (%v)", page.PhysicalPorts, err)
	}
}

// Overview warns about a fan that stands still, so a fan that is not fitted must not reach it.
func TestAbsentFanRaisesNoWarning(t *testing.T) {
	root := fstest.MapFS{
		"proc/uptime":                       {Data: []byte("463.10 1\n")},
		"sys/class/hwmon/hwmon4/name":       {Data: []byte("emc2305\n")},
		"sys/class/hwmon/hwmon4/fan1_input": {Data: []byte("1214\n")},
		"sys/class/hwmon/hwmon4/fan2_input": {Data: []byte("0\n")},
		"run/fan-pid/floors":                {Data: []byte("export_version=1\nexport_updated=461.05\npresent:0x30=1\npresent:0x40=0\ntach_source=raw-m1\nrpm:0x30=605\nrpm:0x40=0\n")},
	}
	v, ok := fansVital(system.CollectSlow(root).Fans)
	if !ok || v.Status != "ok" || v.Value != "605\u00a0rpm" || v.Detail != "fan1" {
		t.Fatalf("fans card: %+v", v)
	}
}
