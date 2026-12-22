// Package randutil draws uniform random integers from crypto/rand.
package randutil

import (
	"crypto/rand"
	"math/big"
)

// N returns a uniform random value in [0, n) and panics if n <= 0, like
// math/rand/v2.N.
func N[T ~int | ~int64](n T) T {
	if n <= 0 {
		panic("randutil: invalid argument to N")
	}
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		// Unreachable: since Go 1.24 crypto/rand.Reader crashes the program
		// instead of returning an error.
		panic(err)
	}
	return T(v.Int64())
}
