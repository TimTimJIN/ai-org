package autopilot

import (
	"math"
	"testing"
)

func TestGapBudget(t *testing.T) {
	for _, v := range [][6]float64{
		{170, 30, 30, 0, 0, 1}, {340, 20, 60, 0, 0, 1}, {170, 60, 30, 30, 170, 1}, {170, 0, 30, 0, 0, 1}, {0, 30, 0, 30, 170, 1}, {85, 15, 15, 0, 0, 1},
		{170, 90, 30, 60, 340, 1}, {-1, -5, 0, 0, 0, 0}, {0, 0, 0, 0, 0, 0}, {-1, 5, 0, 0, 0, 0}, {5, -1, 0, 0, 0, 0},
		{math.NaN(), 1, 0, 0, 0, 0}, {1, math.Inf(1), 0, 0, 0, 0}, {math.MaxFloat64, math.MaxFloat64, 0, 0, 0, 0}, {0, math.MaxFloat64, 0, 0, 0, 0},
	} {
		a, b, c, ok := GapBudget(v[0], v[1])
		if ok != (v[5] == 1) || a != v[2] || b != v[3] || c != v[4] {
			t.Fatalf("%v got %g %g %g %v", v, a, b, c, ok)
		}
	}
	for _, w := range []float64{math.MaxFloat64, math.MaxFloat64 / 3} {
		a, b, c, ok := GapBudget(w, 0)
		if !ok || math.Abs(a/w-3.0/17) > 1e-14 || b != 0 || c != 0 {
			t.Fatal("overflow", w, a)
		}
	}
}
