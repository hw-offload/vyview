package wan

import (
	"bufio"
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DHClientLeasesPath is where VyOS's dhclient keeps an interface's IPv4 lease
// database (vyos-1x isc_dhclient_dir), relative to the filesystem root.
func DHClientLeasesPath(ifname string) (string, bool) {
	if !safeIfName.MatchString(ifname) {
		return "", false
	}
	return "run/dhclient/dhclient_" + ifname + ".leases", true
}

var safeIfName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,14}$`)

// DHCPLease is the newest lease dhclient recorded. Renew is T1 and Rebind T2;
// a zero time means the file did not state it or said "never".
type DHCPLease struct {
	Address               string
	LeaseTime             time.Duration
	Renew, Rebind, Expire time.Time
}

// Obtained is when the server granted the lease, derived from its expiry and length.
func (l DHCPLease) Obtained() time.Time {
	if l.Expire.IsZero() || l.LeaseTime <= 0 {
		return time.Time{}
	}
	return l.Expire.Add(-l.LeaseTime)
}

// ParseDHClientLeases returns the last complete lease block. dhclient appends
// each renewal, so the last block is the lease in force.
func ParseDHClientLeases(data []byte) (DHCPLease, bool) {
	var cur, last DHCPLease
	in, found := false, false
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		switch {
		case line == "lease {":
			cur, in = DHCPLease{}, true
		case line == "}":
			if in && cur.Address != "" {
				last, found = cur, true
			}
			in = false
		case in:
			f := strings.Fields(strings.TrimSuffix(line, ";"))
			if len(f) < 2 {
				continue
			}
			switch f[0] {
			case "fixed-address":
				cur.Address = f[1]
			case "renew":
				cur.Renew = leaseTime(f[1:])
			case "rebind":
				cur.Rebind = leaseTime(f[1:])
			case "expire":
				cur.Expire = leaseTime(f[1:])
			case "option":
				if len(f) == 3 && f[1] == "dhcp-lease-time" {
					if n, err := strconv.ParseUint(f[2], 10, 32); err == nil {
						cur.LeaseTime = time.Duration(n) * time.Second
					}
				}
			}
		}
	}
	return last, found
}

// leaseTime reads dhclient's "<weekday> YYYY/MM/DD HH:MM:SS" (UTC),
// "epoch <unix>" or "never".
func leaseTime(f []string) time.Time {
	if len(f) == 2 && f[0] == "epoch" {
		if n, err := strconv.ParseInt(f[1], 10, 64); err == nil {
			return time.Unix(n, 0)
		}
	}
	if len(f) == 3 {
		if t, err := time.ParseInLocation("2006/01/02 15:04:05", f[1]+" "+f[2], time.UTC); err == nil {
			return t
		}
	}
	return time.Time{}
}
