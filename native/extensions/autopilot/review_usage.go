package autopilot

import (
	"encoding/json"
	"math"
)

func ParseReviewPair(raw []byte) (ReviewComparison, error) {
	var x struct {
		Item        string
		Full, Delta json.RawMessage
	}
	var a, b ReviewCounters
	if !uniqueObject(raw) || decode(raw, &x) != nil || !uniqueObject(x.Full) || !uniqueObject(x.Delta) || decode(x.Full, &a) != nil || decode(x.Delta, &b) != nil {
		return ReviewComparison{}, invalid
	}
	return CompareReviews(x.Item, a, b)
}

// ReviewCounters contains only aggregated, disjoint token counters. In
// particular Uncached excludes both cache reads and writes. Never supply
// nested cache breakdowns or inclusive input totals in these fields.
type ReviewCounters struct {
	Model                                                  string
	Accepted                                               bool
	Uncached, CacheRead, CacheWrite, Output, CostMicrosUSD *int64
}

type ReviewComparison struct {
	Item, Model string
	UsagePair
	FullInput, DeltaInput *int64
	InputSavingPercent    *float64
}

func sumCounters(values ...*int64) (*int64, error) {
	var total int64
	missing := false
	for _, v := range values {
		if v == nil {
			missing = true
			continue
		}
		if *v < 0 || *v > math.MaxInt64-total {
			return nil, invalid
		}
		total += *v
	}
	if missing {
		return nil, nil
	}
	return &total, nil
}

// CompareReviews is for independent checks without recorded run times.
// Verify equal workload and acceptance before marking both results accepted.
// Costs are model-reported estimates in micro USD, not invoice amounts.
func CompareReviews(item string, full, delta ReviewCounters) (ReviewComparison, error) {
	var r ReviewComparison
	if !stepID.MatchString(item) || full.Model != delta.Model || !modelName.MatchString(full.Model) || full.Model == "unknown" || full.Model == "other" {
		return r, invalid
	}
	r.Item = item
	r.Model = full.Model
	for _, x := range []struct {
		v      ReviewCounters
		input  **int64
		sample **UsageSample
	}{{full, &r.FullInput, &r.Full}, {delta, &r.DeltaInput, &r.Delta}} {
		v := x.v
		input, e := sumCounters(v.Uncached, v.CacheRead, v.CacheWrite)
		if e != nil || v.CostMicrosUSD != nil && *v.CostMicrosUSD < 0 {
			return ReviewComparison{}, invalid
		}
		total, e := sumCounters(input, v.Output)
		if e != nil {
			return ReviewComparison{}, invalid
		}
		*x.input = input
		*x.sample = &UsageSample{Completed: v.Accepted, Tokens: total, CostMicros: v.CostMicrosUSD}
	}
	r.computeSavings()
	return r, nil
}

func (r *ReviewComparison) computeSavings() {
	if r.Full.Completed && r.Delta.Completed {
		r.InputSavingPercent = saving(r.FullInput, r.DeltaInput)
		r.TokenSavingPercent = saving(r.Full.Tokens, r.Delta.Tokens)
		r.CostSavingPercent = saving(r.Full.CostMicros, r.Delta.CostMicros)
	}
}
