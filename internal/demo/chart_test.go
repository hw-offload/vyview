package demo

import (
	"strings"
	"testing"
)

func TestMirroredSparkDirectionsAndBaseline(t *testing.T) {
	tx, txArea, rx, rxArea := btopLines([]int{100, 50}, []int{50, 100})
	if tx != "M 0.0 29.0 L 120.0 38.0" || rx != "M 0.0 2.0 L 120.0 11.0" {
		t.Fatalf("RX must remain above zero and TX below on a shared scale: RX %s, TX %s", rx, tx)
	}
	for _, area := range []string{txArea, rxArea} {
		if !strings.HasSuffix(area, "L 120.0 20.0 L 0.0 20.0 Z") {
			t.Fatalf("fill must close toward centerline: %s", area)
		}
	}
	tx, _, rx, _ = btopLines([]int{0}, []int{0})
	if tx != "M 0.0 20.0 L 120.0 20.0" || rx != tx {
		t.Fatalf("zero readings must lie on centerline: RX %s, TX %s", rx, tx)
	}
}
