package autopilot

import "encoding/json"

// ReviewBatch reports ratios of sums, not a mean of per-pair percentages.
// Callers assign a stable identifier to each distinct workload and verify
// equivalent acceptance criteria within each pair before marking it accepted.
type ReviewBatch struct {
	Pairs, AcceptedPairs int
	ReviewComparison
}

type usageColumns struct {
	input, tokens, cost []*int64
}

func (c *usageColumns) add(input *int64, s *UsageSample) {
	c.input = append(c.input, input)
	c.tokens = append(c.tokens, s.Tokens)
	c.cost = append(c.cost, s.CostMicros)
}

func (c usageColumns) totals(completed bool) (*int64, *UsageSample, error) {
	input, e1 := sumCounters(c.input...)
	tokens, e2 := sumCounters(c.tokens...)
	cost, e3 := sumCounters(c.cost...)
	if e1 != nil || e2 != nil || e3 != nil {
		return nil, nil, invalid
	}
	return input, &UsageSample{Completed: completed, Tokens: tokens, CostMicros: cost}, nil
}

func ParseReviewBatch(raw []byte) (ReviewBatch, error) {
	var rows map[string]json.RawMessage
	if !uniqueObject(raw) || decode(raw, &rows) != nil || len(rows) == 0 {
		return ReviewBatch{}, invalid
	}
	var r ReviewBatch
	var full, delta usageColumns
	fullOK, deltaOK := true, true
	for id, row := range rows {
		x, err := ParseReviewPair(row)
		if err != nil || !stepID.MatchString(id) {
			return ReviewBatch{}, invalid
		}
		if r.Pairs == 0 {
			r.Item, r.Model = x.Item, x.Model
		}
		if r.Item != x.Item || r.Model != x.Model {
			return ReviewBatch{}, invalid
		}
		r.Pairs++
		fullOK = fullOK && x.Full.Completed
		deltaOK = deltaOK && x.Delta.Completed
		if x.Full.Completed && x.Delta.Completed {
			r.AcceptedPairs++
		}
		full.add(x.FullInput, x.Full)
		delta.add(x.DeltaInput, x.Delta)
	}

	var e1, e2 error
	r.FullInput, r.Full, e1 = full.totals(fullOK)
	r.DeltaInput, r.Delta, e2 = delta.totals(deltaOK)
	if e1 != nil || e2 != nil {
		return ReviewBatch{}, invalid
	}
	r.computeSavings()
	return r, nil
}
