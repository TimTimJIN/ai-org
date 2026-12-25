// Package autopilot provides scheduling diagnostics.
package autopilot

import "math"

// The 85 percent work target permits idle:work of at most 3:17.
const (
	idleParts = 3
	workParts = 17
)

// GapBudget compares aggregate work and idle seconds with a work share target
// of at least 85 percent of elapsed time (work + idle).
//
// allowedIdle is the maximum total idle at the given work. excessIdle is the
// idle above that limit, which would have to have been avoided to meet the
// target. extraWork is the additional work that would meet the target at the
// given idle; it is a mathematical counterfactual only, not a recommendation
// to add work.
//
// Inputs must be nonnegative and finite, with a positive finite sum. If an
// input is invalid or a result is not finite, GapBudget returns zeros and false.
func GapBudget(work, idle float64) (allowedIdle, excessIdle, extraWork float64, ok bool) {
	// Negated comparisons also reject NaN.
	if !(work >= 0) || !(idle >= 0) {
		return 0, 0, 0, false
	}
	elapsed := work + idle
	if !(elapsed > 0) || math.IsInf(elapsed, 0) {
		return 0, 0, 0, false
	}

	allowed := scaleGap(work, idleParts, workParts)
	if idle <= allowed {
		return allowed, 0, 0, true
	}

	// Scaling the excess avoids forming the potentially overflowing total
	// work requirement.
	excess := idle - allowed
	extra := scaleGap(excess, workParts, idleParts)
	if math.IsInf(extra, 0) {
		return 0, 0, 0, false
	}
	return allowed, excess, extra, true
}

// scale returns x*num/den for nonnegative x and num, den >= 1. It multiplies
// first for accuracy unless that would overflow.
func scaleGap(x, num, den float64) float64 {
	if x >= math.MaxFloat64/num {
		return x / den * num
	}
	return x * num / den
}
