package autopilot

// UsagePair compares two explicitly matched runs of the same workload.
// The caller must verify equivalent inputs and acceptance criteria.
type UsagePair struct {
	Full, Delta                           *UsageSample
	TokenSavingPercent, CostSavingPercent *float64
}

type UsageSample struct {
	Completed          bool
	Tokens, CostMicros *int64
}

func (e event) validUsageStart() bool {
	if e.Pair == "" {
		return e.InputMode == ""
	}
	return stepID.MatchString(e.Item) && stepID.MatchString(e.Pair) && (e.InputMode == "full" || e.InputMode == "delta")
}

func saving(base, value *int64) *float64 {
	if base == nil || value == nil || *base == 0 {
		return nil
	}
	percent := 100 * float64(*base-*value) / float64(*base)
	return &percent
}

func (m *Metrics) recordPair(begin, e event) bool {
	if begin.Pair == "" {
		return true
	}
	if begin.Item != e.Item || e.Model == "unknown" || e.Model == "other" {
		return false
	}
	v := m.ByItem[e.Item].ByModel[e.Model]
	if v.Pairs == nil {
		v.Pairs = map[string]*UsagePair{}
	}
	pair := v.Pairs[begin.Pair]
	if pair == nil {
		pair = &UsagePair{}
		v.Pairs[begin.Pair] = pair
	}
	slot := &pair.Full
	if begin.InputMode == "delta" {
		slot = &pair.Delta
	}
	if *slot != nil {
		return false
	}
	sample := &UsageSample{Tokens: e.Tokens, CostMicros: e.Cost}
	switch e.Result {
	case "complete", "completed", "success":
		sample.Completed = true
	}
	*slot = sample
	if pair.Full != nil && pair.Delta != nil && pair.Full.Completed && pair.Delta.Completed {
		pair.TokenSavingPercent = saving(pair.Full.Tokens, pair.Delta.Tokens)
		pair.CostSavingPercent = saving(pair.Full.CostMicros, pair.Delta.CostMicros)
	}
	return true
}
