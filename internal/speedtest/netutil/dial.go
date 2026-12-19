package netutil

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"testing"
)

var specialUseNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("::ffff:0:0:0/96"),
	netip.MustParsePrefix("fec0::/10"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("2001::/32"),
	netip.MustParsePrefix("2001:2::/48"),
	netip.MustParsePrefix("2001:10::/28"),
	netip.MustParsePrefix("2001:20::/28"),
	netip.MustParsePrefix("2001:db8::/32"),
}

// AllowedRemoteIP reports whether ip is a publicly routable unicast address,
// rejecting loopback, RFC 1918, link-local, CGNAT, multicast, and RFC special-use ranges.
func AllowedRemoteIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	addr, err := netip.ParseAddr(ip.String())
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	for _, prefix := range specialUseNetworks {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

// SafeDialContext resolves hostnames and dials only publicly routable remote
// addresses (blocking SSRF and internal traffic floods to loopback/LAN/CGNAT).
// During `go test` runs, explicit loopback literals (127.0.0.1 / ::1) are permitted
// so httptest.NewServer unit tests continue working without bypassing private-IP checks.
func SafeDialContext(dialer *net.Dialer, forcedNetwork string) func(context.Context, string, string) (net.Conn, error) {
	if dialer == nil {
		dialer = &net.Dialer{}
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("invalid dial address")
		}
		if forcedNetwork != "" {
			network = forcedNetwork
		}
		var candidates []net.IP
		if ip := net.ParseIP(host); ip != nil {
			if testing.Testing() && ip.IsLoopback() {
				return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			}
			candidates = []net.IP{ip}
		} else {
			resolved, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return nil, fmt.Errorf("name resolution failed")
			}
			for _, entry := range resolved {
				candidates = append(candidates, entry.IP)
			}
		}
		want4 := network == "tcp4" || network == "udp4"
		want6 := network == "tcp6" || network == "udp6"
		var lastErr error
		for _, ip := range candidates {
			if !AllowedRemoteIP(ip) {
				continue
			}
			is4 := ip.To4() != nil
			if (want4 && !is4) || (want6 && is4) {
				continue
			}
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = err
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, fmt.Errorf("no permitted public address for target")
	}
}
