package randutil

import (
	"testing"
	"time"
)

func TestNStaysInRangeAndCoversIt(t *testing.T) {
	seen := map[int]bool{}
	for range 1000 {
		v := N(4)
		if v < 0 || v >= 4 {
			t.Fatalf("N(4) = %d", v)
		}
		seen[v] = true
	}
	if len(seen) != 4 {
		t.Fatalf("N(4) produced only %v", seen)
	}
	if d := N(time.Second); d < 0 || d >= time.Second {
		t.Fatalf("N(1s) = %v", d)
	}
	if N(1) != 0 {
		t.Fatal("N(1) != 0")
	}
}

func TestNPanicsOnNonPositive(t *testing.T) {
	for _, n := range []int{0, -1} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("N(%d) did not panic", n)
				}
			}()
			N(n)
		}()
	}
}
