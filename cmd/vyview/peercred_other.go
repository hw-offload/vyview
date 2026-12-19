//go:build !linux

package main

import "net"

func wrapUnixPeerCheck(ln net.Listener) net.Listener {
	return ln
}
