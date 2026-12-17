package netutil

import (
	"net"
	"testing"
)

func TestAllowedRemoteIPBlocksPrivateAndSpecialUseRanges(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "10.0.0.1", "172.16.5.1", "192.168.1.1",
		"100.64.0.1", "169.254.169.254", "0.0.0.1", "224.0.0.1",
		"::1", "fe80::1", "fc00::1", "fd12:3456::1", "2001:db8::1",
	}
	for _, s := range blocked {
		if AllowedRemoteIP(net.ParseIP(s)) {
			t.Errorf("AllowedRemoteIP(%q) = true, want false", s)
		}
	}
	allowed := []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"}
	for _, s := range allowed {
		if !AllowedRemoteIP(net.ParseIP(s)) {
			t.Errorf("AllowedRemoteIP(%q) = false, want true", s)
		}
	}
}
