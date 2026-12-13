//go:build linux

package cloudflare

import (
	"fmt"
	"net"
	"syscall"
)

func interfaceControl(name string) (func(string, string, syscall.RawConn) error, error) {
	if _, err := net.InterfaceByName(name); err != nil {
		return nil, fmt.Errorf("interface: %w", err)
	}
	return func(_, _ string, raw syscall.RawConn) error {
		var controlErr error
		if err := raw.Control(func(fd uintptr) {
			controlErr = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, name)
		}); err != nil {
			return fmt.Errorf("bind interface: %w", err)
		}
		if controlErr != nil {
			return fmt.Errorf("bind interface: %w", controlErr)
		}
		return nil
	}, nil
}
