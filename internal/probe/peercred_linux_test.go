//go:build linux

package probe

import (
	"net"
	"testing"
)

func TestProbePeerCheckAddsExplicitUIDsToDefaults(t *testing.T) {
	ln, err := net.Listen("unix", t.TempDir()+"/p.sock")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	wrapped, ok := wrapProbePeerCheck(ln, []uint32{62672}).(*peerCredListener)
	if !ok {
		t.Fatal("expected peerCredListener")
	}
	for _, uid := range []uint32{0, 62672} {
		if _, ok := wrapped.allowedUIDs[uid]; !ok {
			t.Errorf("uid %d not admitted; allowlist %v", uid, wrapped.allowedUIDs)
		}
	}
}
