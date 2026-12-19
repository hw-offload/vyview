//go:build !linux

package probe

import "net"

func wrapProbePeerCheck(ln net.Listener, _ []uint32) net.Listener {
	return ln
}
