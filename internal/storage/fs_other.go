//go:build !linux

package storage

import (
	"errors"
	"os"
)

func fallocateFile(_ *os.File, _ int64) error {
	return errors.New("unsupported")
}

func hasSpaceHeadroom(_ string, _ uint64) (bool, uint64, uint64) {
	return true, 0, 0
}

func readSelfWriteBytes() uint64 {
	return 0
}
