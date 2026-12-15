package vyosconfig

import (
	"reflect"
	"testing"
)

func TestExtractNATRules(t *testing.T) {
	root := Parse(`nat {
    destination {
        rule 100 {
            destination {
                port 443
            }
            disable
            inbound-interface {
                group WAN
            }
            protocol tcp
            translation {
                redirect {
                    port 8443
                }
            }
        }
        rule 20 {
            description "Web to server"
            destination {
                address 203.0.113.42
                port 80
            }
            inbound-interface {
                name eth0
            }
            protocol tcp_udp
            source {
                group {
                    address-group TRUSTED
                }
            }
            translation {
                address 192.0.2.6
                port 8080
            }
        }
    }
    source {
        rule 10 {
            destination {
                address 198.51.100.0/24
            }
            exclude
            outbound-interface {
                name eth0
            }
        }
        rule 110 {
            load-balance {
                backend 203.0.113.50 {
                    weight 50
                }
                backend 203.0.113.51 {
                    weight 50
                }
            }
            outbound-interface {
                name eth0
            }
        }
        rule 120 {
            outbound-interface {
                name pppoe0
            }
            translation {
                address masquerade
            }
        }
    }
    static {
        rule 5 {
            destination {
                address 203.0.113.60
            }
            inbound-interface eth0
            translation {
                address 192.0.2.60
            }
        }
    }
}
nat66 {
    source {
        rule 1 {
            outbound-interface {
                name eth0
            }
            source {
                prefix 2001:db8:1::/64
            }
            translation {
                address 2001:db8:2::/64
            }
        }
    }
}
nat64 {
    source {
        rule 100 {
            match {
                mark 7
            }
            source {
                prefix 64:ff9b::/96
            }
            translation {
                pool 10 {
                    address 203.0.113.70
                    port 1-32767
                    protocol {
                        icmp
                        tcp
                    }
                }
                pool 20 {
                    address 203.0.113.71
                    disable
                    port 1-32767
                    protocol {
                        udp
                    }
                }
            }
        }
    }
}
`)
	want := []NATRule{
		{Root: "nat", Kind: "Destination", ID: "20", Interface: "eth0", Protocol: "tcp_udp", Source: "address-group TRUSTED", Destination: "203.0.113.42 port 80", Translation: "192.0.2.6 port 8080", Description: "Web to server"},
		{Root: "nat", Kind: "Destination", ID: "100", Interface: "group WAN", Protocol: "tcp", Source: "any", Destination: "port 443", Translation: "redirect to port 8443", Disabled: true},
		{Root: "nat", Kind: "Static", ID: "5", Interface: "eth0", Protocol: "all", Source: "any", Destination: "203.0.113.60", Translation: "192.0.2.60"},
		{Root: "nat", Kind: "Source", ID: "10", Interface: "eth0", Protocol: "all", Source: "any", Destination: "198.51.100.0/24", Translation: "not translated", Exclude: true},
		{Root: "nat", Kind: "Source", ID: "110", Interface: "eth0", Protocol: "all", Source: "any", Destination: "any", Translation: "balance 203.0.113.50, 203.0.113.51"},
		{Root: "nat", Kind: "Source", ID: "120", Interface: "pppoe0", Protocol: "all", Source: "any", Destination: "any", Translation: "masquerade"},
		{Root: "nat66", Kind: "Source", ID: "1", Interface: "eth0", Protocol: "all", Source: "2001:db8:1::/64", Destination: "any", Translation: "2001:db8:2::/64"},
		{Root: "nat64", Kind: "Source", ID: "100", Interface: "any", Protocol: "icmp, tcp, udp", Source: "64:ff9b::/96 mark 7", Destination: "any", Translation: "203.0.113.70 port 1-32767, 203.0.113.71 port 1-32767 (disabled)"},
	}
	got := ExtractNATRules(root)
	if len(got) != len(want) {
		t.Fatalf("got %d rules, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("rule %d:\n got %+v\nwant %+v", i, got[i], want[i])
		}
	}
	if ExtractNATRules(nil) != nil || ExtractNATRules(Parse("nat {\n source {\n }\n}")) != nil {
		t.Error("no configured rules must give none")
	}
}

func TestExtractHostMappings(t *testing.T) {
	root := Parse(`system {
    host-name vyos
    static-host-mapping {
        host-name nas {
            alias files
            alias backup
            inet 192.0.2.6
            inet 2001:db8::6
        }
        host-name printer {
            inet 192.0.2.60
        }
    }
}
`)
	want := []HostMapping{
		{Name: "nas", Addresses: []string{"192.0.2.6", "2001:db8::6"}, Aliases: []string{"files", "backup"}},
		{Name: "printer", Addresses: []string{"192.0.2.60"}},
	}
	if got := ExtractHostMappings(root); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if ExtractHostMappings(nil) != nil {
		t.Fatal("no configuration must give no mappings")
	}
}
