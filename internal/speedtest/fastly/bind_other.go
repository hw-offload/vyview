//go:build !linux

package fastly

import (
	"fmt"
	"syscall"
)

func interfaceControl(name string) (func(string, string, syscall.RawConn) error, error) {
	return nil, fmt.Errorf("--interface is not supported on this platform")
}
