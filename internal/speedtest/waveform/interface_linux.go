//go:build linux

package waveform

import (
	"fmt"
	"net"
	"syscall"
)

func interfaceControl(name string) (func(string, string, syscall.RawConn) error, error) {
	if _, err := net.InterfaceByName(name); err != nil {
		return nil, fmt.Errorf("interface %q: %w", name, err)
	}
	return func(_, _ string, raw syscall.RawConn) error {
		var socketErr error
		if err := raw.Control(func(fd uintptr) {
			socketErr = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, name)
		}); err != nil {
			return fmt.Errorf("bind interface %q: %w", name, err)
		}
		if socketErr != nil {
			return fmt.Errorf("bind interface %q: %w", name, socketErr)
		}
		return nil
	}, nil
}
