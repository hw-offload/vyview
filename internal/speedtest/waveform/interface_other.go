//go:build !linux

package waveform

import (
	"fmt"
	"syscall"
)

func interfaceControl(name string) (func(string, string, syscall.RawConn) error, error) {
	return nil, fmt.Errorf("interface binding %q is unsupported on this operating system", name)
}
