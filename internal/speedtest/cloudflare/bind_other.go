//go:build !linux

package cloudflare

import (
	"errors"
	"syscall"
)

func interfaceControl(_ string) (func(string, string, syscall.RawConn) error, error) {
	return nil, errors.New("interface binding is unsupported on this platform")
}
