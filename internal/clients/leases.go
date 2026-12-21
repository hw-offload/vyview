package clients

import (
	"encoding/csv"
	"errors"
	"io"
	"io/fs"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
)

// KeaLease is one Kea memfile lease after its log has been replayed. For DHCPv6,
// Start is the last time the client spoke (cltt), and Addr is a prefix for IA_PD.
type KeaLease struct {
	Addr, MAC, ClientID, DUID, Hostname string
	Type                                string // DHCPv6 only: IA_NA, IA_TA or IA_PD
	Start, End                          time.Time
	State                               string // active, expired, declined or released
}

// KeaLeaseFiles lists the memfile lease files VyOS writes for family 4 or 6, in
// replay order: for each file, the LFC output (.csv.2) before the live file.
// VyOS writes them to /config/dhcp, one pair per VRF (dhcp4-<vrf>-leases.csv).
func KeaLeaseFiles(root fs.FS, family int) []string {
	prefix := "config/dhcp/dhcp" + strconv.Itoa(family) + "-"
	live, _ := fs.Glob(root, prefix+"*leases.csv")
	slices.SortFunc(live, func(a, b string) int {
		// the default file first, then VRFs by name
		return strings.Compare(strings.TrimSuffix(a, "leases.csv"), strings.TrimSuffix(b, "leases.csv"))
	})
	var out []string
	for _, f := range live {
		if _, err := fs.Stat(root, f+".2"); err == nil {
			out = append(out, f+".2")
		}
		out = append(out, f)
	}
	return out
}

// LeasesReadable reports whether vyview can read the DHCP server's leases: the
// Kea folder and every lease file in it, or one of the older lease files. A
// readable source with no leases is a measured zero; an unreadable one is not.
func LeasesReadable(root fs.FS) bool {
	for _, legacy := range []string{"run/kea/dhcp4-leases.csv", "var/lib/kea/dhcp4-leases.csv", "config/dhcpd.leases", "var/lib/dhcp/dhcpd.leases"} {
		if f, err := root.Open(legacy); err == nil {
			_ = f.Close()
			return true
		}
	}
	if _, err := fs.ReadDir(root, "config/dhcp"); err != nil {
		return false
	}
	for _, name := range KeaLeaseFiles(root, 4) {
		f, err := root.Open(name)
		if err != nil {
			return false
		}
		_ = f.Close()
	}
	return true
}

// ReadKeaLeases replays VyOS's Kea memfile lease logs. Kea appends every change;
// a row with valid lifetime 0 records a deleted (released) lease.
func ReadKeaLeases(root fs.FS, now time.Time) (v4, v6 []KeaLease) {
	for _, family := range []int{4, 6} {
		byKey := map[string]int{}
		var out []KeaLease
		for _, name := range KeaLeaseFiles(root, family) {
			f, err := root.Open(name)
			if err != nil {
				continue
			}
			readKeaCSV(f, family, now, func(key string, l KeaLease) {
				if i, ok := byKey[key]; ok {
					out[i] = l
					return
				}
				byKey[key] = len(out)
				out = append(out, l)
			})
			_ = f.Close()
		}
		if family == 4 {
			v4 = out
		} else {
			v6 = out
		}
	}
	return v4, v6
}

var keaV6Types = map[string]string{"0": "IA_NA", "1": "IA_TA", "2": "IA_PD"}

func readKeaCSV(r io.Reader, family int, now time.Time, emit func(key string, l KeaLease)) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	header, err := cr.Read()
	if err != nil {
		return
	}
	col := map[string]int{}
	for i, name := range header {
		col[strings.TrimSpace(name)] = i
	}
	if _, ok := col["address"]; !ok {
		return
	}
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			continue
		}
		get := func(name string) string {
			if i, ok := col[name]; ok && i < len(rec) {
				return strings.TrimSpace(rec[i])
			}
			return ""
		}
		addr, err := netip.ParseAddr(get("address"))
		if err != nil {
			continue
		}
		valid, err1 := strconv.ParseInt(get("valid_lifetime"), 10, 64)
		expire, err2 := strconv.ParseInt(get("expire"), 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		l := KeaLease{Addr: addr.String(), MAC: strings.ToLower(get("hwaddr")), Hostname: strings.TrimSuffix(get("hostname"), "."),
			End: time.Unix(expire, 0), Start: time.Unix(expire-valid, 0), State: "active"}
		switch {
		case valid == 0:
			l.State = "released"
		case get("state") == "1":
			l.State = "declined"
		case get("state") != "" && get("state") != "0":
			l.State = "expired"
		case !l.End.After(now):
			l.State = "expired"
		}
		key := l.Addr
		if family == 4 {
			l.ClientID = get("client_id")
		} else {
			l.DUID = strings.ToLower(get("duid"))
			l.Type = keaV6Types[get("lease_type")]
			if l.Type == "" {
				continue
			}
			if l.Type == "IA_PD" {
				if bits, err := strconv.Atoi(get("prefix_len")); err == nil {
					if p, err := addr.Prefix(bits); err == nil {
						l.Addr = p.String()
					}
				}
			}
			key = l.Type + " " + l.Addr
		}
		emit(key, l)
	}
}
