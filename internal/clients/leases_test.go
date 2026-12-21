package clients

import (
	"testing"
	"testing/fstest"
	"time"
)

const kea4Header = "address,hwaddr,client_id,valid_lifetime,expire,subnet_id,fqdn_fwd,fqdn_rev,hostname,state,user_context,pool_id\n"
const kea6Header = "address,duid,valid_lifetime,expire,subnet_id,pref_lifetime,lease_type,iaid,prefix_len,fqdn_fwd,fqdn_rev,hostname,hwaddr,state,user_context,hwtype,hwaddr_source,pool_id\n"

func TestReadKeaLeasesFollowsTheMemfileLog(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	fsys := fstest.MapFS{
		// LFC output: older leases, one of them renewed later in the live file.
		"config/dhcp/dhcp4-leases.csv.2": {Data: []byte(kea4Header +
			"192.0.2.10,aa:bb:cc:00:00:10,,86400,1800010000,1,0,0,old-name,0,,0\n" +
			"192.0.2.11,aa:bb:cc:00:00:11,,86400,1799990000,1,0,0,gone,0,,0\n")},
		"config/dhcp/dhcp4-leases.csv": {Data: []byte(kea4Header +
			"192.0.2.10,aa:bb:cc:00:00:10,01:aa:bb:cc:00:00:10,86400,1800050000,1,0,0,laptop,0,,0\n" +
			"192.0.2.12,aa:bb:cc:00:00:12,,86400,1800050000,1,0,0,phone,0,,0\n" +
			"192.0.2.12,aa:bb:cc:00:00:12,,0,1800000100,1,0,0,phone,0,,0\n" + // deleted: valid lifetime 0
			"192.0.2.13,aa:bb:cc:00:00:13,,86400,1800050000,1,0,0,,1,,0\n" + // declined
			"bad line\n")},
		"config/dhcp/dhcp4-blue-leases.csv": {Data: []byte(kea4Header +
			"198.51.100.5,aa:bb:cc:00:00:05,,3600,1800003000,7,0,0,vrf-host,0,,0\n")},
		"config/dhcp/dhcp6-leases.csv": {Data: []byte(kea6Header +
			"2001:db8::1000,00:03:00:01:aa:bb:cc:00:00:10,86400,1800050000,1,43200,0,1,128,0,0,laptop,aa:bb:cc:00:00:10,0,,1,2,0\n" +
			"2001:db8:f010::,00:03:00:01:aa:bb:cc:00:00:20,86400,1800050000,2,43200,2,1,60,0,0,,,0,,1,0,0\n")},
	}
	v4, v6 := ReadKeaLeases(fsys, now)
	got := map[string]KeaLease{}
	for _, l := range v4 {
		got[l.Addr] = l
	}
	if len(v4) != 5 {
		t.Fatalf("v4 = %+v", v4)
	}
	if l := got["192.0.2.10"]; l.Hostname != "laptop" || l.ClientID != "01:aa:bb:cc:00:00:10" || l.State != "active" ||
		!l.End.Equal(time.Unix(1800050000, 0)) || !l.Start.Equal(time.Unix(1800050000-86400, 0)) {
		t.Fatalf("renewed lease = %+v", l)
	}
	for addr, want := range map[string]string{"192.0.2.11": "expired", "192.0.2.12": "released", "192.0.2.13": "declined", "198.51.100.5": "active"} {
		if got[addr].State != want {
			t.Errorf("%s state = %q, want %q", addr, got[addr].State, want)
		}
	}
	if len(v6) != 2 || v6[0].Type != "IA_NA" || v6[0].MAC != "aa:bb:cc:00:00:10" || v6[0].Addr != "2001:db8::1000" ||
		v6[1].Type != "IA_PD" || v6[1].Addr != "2001:db8:f010::/60" || v6[1].DUID != "00:03:00:01:aa:bb:cc:00:00:20" {
		t.Fatalf("v6 = %+v", v6)
	}
}

func TestResolveReadsVyOSKeaLeaseFiles(t *testing.T) {
	fsys := fstest.MapFS{"config/dhcp/dhcp4-leases.csv": {Data: []byte(kea4Header +
		"192.0.2.10,aa:bb:cc:00:00:10,,86400,4102444800,1,0,0,laptop,0,,0\n")}}
	if name, src := Resolve(fsys, nil).Lookup("192.0.2.10", ""); name != "laptop" || src != "Kea DHCP" {
		t.Fatalf("Lookup = %q %q; VyOS keeps Kea leases in /config/dhcp", name, src)
	}
}
