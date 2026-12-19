//go:build linux

package fastly

import (
	"fmt"
	"syscall"
)

func interfaceControl(name string) (func(string, string, syscall.RawConn) error, error) {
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
