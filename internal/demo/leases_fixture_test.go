package demo

import (
	"fmt"
	"net"
	"time"
)

// fixtureLeaseInput is the example network of the Leases tab: two DHCPv4 pools,
// DHCPv6 with prefix delegation, SLAAC on both LANs and a few MAC-based addresses.
func fixtureLeaseInput() LeaseInput {
	now := fixtureNow
	h := time.Hour
	v4 := func(ip, mac, name string, age, lease time.Duration, state string) Lease4 {
		return Lease4{IP: ip, MAC: mac, Hostname: name, Start: now.Add(-age), End: now.Add(lease - age), State: state}
	}
	eui := func(prefix, mac string) string { // the modified EUI-64 of mac under a /64
		hw, _ := net.ParseMAC(mac)
		return fmt.Sprintf("%s:%x:%x:%x:%x", prefix, int(hw[0]^2)<<8|int(hw[1]), int(hw[2])<<8|0xff, 0xfe00|int(hw[3]), int(hw[4])<<8|int(hw[5]))
	}
	n := func(ip, mac, iface, state string) LeaseNeighbor {
		return LeaseNeighbor{IP: ip, MAC: mac, Iface: iface, State: state}
	}
	return LeaseInput{
		Now: now,
		V4: []Lease4{
			v4("192.0.2.86", "54:05:db:d9:c3:b8", "laptop", 3*h, 24*h, "active"),
			v4("192.0.2.52", "94:db:56:ad:bf:78", "tv-livingroom", 20*h, 24*h, "active"),
			v4("192.0.2.171", "ba:1e:cb:ec:47:ae", "phone", 50*time.Minute, 24*h, "active"),
			v4("192.0.2.20", "6c:1f:f7:3f:cc:3c", "nas-01", 9*h, 24*h, "active"),
			v4("192.0.2.140", "3c:2a:f4:51:0e:22", "printer", 22*h, 24*h, "active"),
			v4("192.0.2.133", "00:06:78:cd:cb:36", "av-receiver", 23*h+30*time.Minute, 24*h, "active"),
			v4("192.0.2.118", "f2:ac:fe:39:45:21", "tablet", 15*h, 24*h, "active"),
			v4("192.0.2.5", "e8:48:b8:20:91:7c", "access-point", 7*h, 24*h, "active"),
			v4("198.51.100.61", "7c:d4:a8:05:8d:60", "thermostat", h, 4*h, "active"),
			v4("198.51.100.52", "e0:1f:fc:25:78:4b", "cam-garden", 3*h+48*time.Minute, 4*h, "active"),
			v4("198.51.100.57", "00:1e:c0:7a:11:93", "", 3*h+36*time.Minute, 4*h, "active"),
			v4("192.0.2.104", "04:6c:59:e4:54:bc", "old-laptop", 48*h, 24*h, "expired"),
			v4("192.0.2.157", "60:d8:9c:23:eb:f8", "guest-phone", 6*h, 24*h, "released"),
		},
		V6: []Lease6{
			{Addr: "2001:db8:4c1:1::1023", DUID: "00:04:a1:9c:3e:1f:7d:20:44:0b:90:6a:2c:51:e8:13:4f:aa", MAC: "54:05:db:d9:c3:b8", Type: "IA_NA", Last: now.Add(-3 * h), End: now.Add(21 * h), State: "active"},
			{Addr: "2001:db8:4c1:1::20", DUID: "00:01:00:01:2c:11:aa:01:6c:1f:f7:3f:cc:3c", Type: "IA_NA", Last: now.Add(-4 * h), End: now.Add(20 * h), State: "active"},
			{Addr: "2001:db8:4c1:f010::/60", DUID: "00:03:00:01:e8:48:b8:20:91:7c", Type: "IA_PD", Last: now.Add(-6 * h), End: now.Add(18 * h), State: "active"},
		},
		Static: []StaticLease{
			{Name: "nas-01", MAC: "6c:1f:f7:3f:cc:3c", IP: "192.0.2.20"},
			{Name: "laptop", MAC: "54:05:db:d9:c3:b8", IP: "192.0.2.86"},
			{Name: "access-point", MAC: "e8:48:b8:20:91:7c", IP: "192.0.2.5"},
			{Name: "nas-01", DUID: "00:01:00:01:2c:11:aa:01:6c:1f:f7:3f:cc:3c", IPv6: "2001:db8:4c1:1::20"},
		},
		Pools: []LeasePool{
			{Name: "LAN", Family: 4, Iface: "br0", Subnet: "192.0.2.0/24", Range: "192.0.2.100 – 192.0.2.199", Size: 100, Lease: 24 * h, Router: "192.0.2.1", DNS: "192.0.2.1", Domain: "home.arpa"},
			{Name: "IOT", Family: 4, Iface: "br0.20", Subnet: "198.51.100.0/24", Range: "198.51.100.50 – 198.51.100.69", Size: 20, Lease: 4 * h, Router: "198.51.100.1", DNS: "198.51.100.1", Domain: "iot.home.arpa"},
			{Name: "LAN6", Family: 6, Iface: "br0", Subnet: "2001:db8:4c1:1::/64", Range: "2001:db8:4c1:1::1000 – 2001:db8:4c1:1::1fff", Size: 4096, Lease: 24 * h, DNS: "2001:db8:4c1:1::1", Domain: "home.arpa"},
			{Name: "PD", Family: 6, Iface: "br0", Subnet: "2001:db8:4c1:f000::/52", Range: "/60 delegations", Delegation: true, Lease: 24 * h},
		},
		Neighbors: []LeaseNeighbor{
			n("192.0.2.86", "54:05:db:d9:c3:b8", "br0", "Reachable"),
			n("2001:db8:4c1:1:906e:7fa1:524e:c49c", "54:05:db:d9:c3:b8", "br0", "Reachable"),
			n("192.0.2.52", "94:db:56:ad:bf:78", "br0", "Reachable"),
			n(eui("2001:db8:4c1:1", "94:db:56:ad:bf:78"), "94:db:56:ad:bf:78", "br0", "Reachable"),
			n("192.0.2.171", "ba:1e:cb:ec:47:ae", "br0", "Delay"),
			n("2001:db8:4c1:1:3a91:c07e:11d2:8f4a", "ba:1e:cb:ec:47:ae", "br0", "Delay"),
			n("192.0.2.20", "6c:1f:f7:3f:cc:3c", "br0", "Reachable"),
			n("192.0.2.140", "3c:2a:f4:51:0e:22", "br0", "Stale"),
			n(eui("2001:db8:4c1:1", "3c:2a:f4:51:0e:22"), "3c:2a:f4:51:0e:22", "br0", "Stale"),
			n("192.0.2.133", "00:06:78:cd:cb:36", "br0", "Stale"),
			n(eui("2001:db8:4c1:1", "00:06:78:cd:cb:36"), "00:06:78:cd:cb:36", "br0", "Stale"),
			n("192.0.2.5", "e8:48:b8:20:91:7c", "br0", "Reachable"),
			n(eui("2001:db8:4c1:1", "e8:48:b8:20:91:7c"), "e8:48:b8:20:91:7c", "br0", "Reachable"),
			n("198.51.100.61", "7c:d4:a8:05:8d:60", "br0.20", "Reachable"),
			n(eui("2001:db8:4c1:20", "7c:d4:a8:05:8d:60"), "7c:d4:a8:05:8d:60", "br0.20", "Reachable"),
			n("198.51.100.52", "e0:1f:fc:25:78:4b", "br0.20", "Reachable"),
			n("198.51.100.57", "00:1e:c0:7a:11:93", "br0.20", "Stale"),
			n(eui("2001:db8:4c1:20", "00:1e:c0:7a:11:93"), "00:1e:c0:7a:11:93", "br0.20", "Stale"),
		},
		RA: []RAInterface{
			{Name: "br0", Description: "LAN", Managed: true, Other: true, Lifetime: "30 min", Preference: "medium", MTU: "not set", Interval: "200 – 600 s",
				Prefixes: []RAPrefix{{Prefix: "2001:db8:4c1:1::/64", Autonomous: true, OnLink: true, Valid: "30 d", Preferred: "4 h"}},
				DNS:      []string{"2001:db8:4c1:1::1"}, Search: []string{"home.arpa"}},
			{Name: "br0.20", Description: "IoT", Lifetime: "30 min", Preference: "medium", MTU: "1500", Interval: "200 – 600 s",
				Prefixes: []RAPrefix{{Prefix: "::/64", Note: "from eth0 (prefix delegated by the ISP)", Autonomous: true, OnLink: true, Valid: "30 d", Preferred: "4 h"}},
				DNS:      []string{"2001:db8:4c1:20::1"}},
		},
	}
}
