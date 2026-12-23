package autopilot

// ItemUsage attributes time only when both events name the same single item.
// A partial run contributes work but cannot establish a completion ratio.
type ItemUsage struct {
	ByModel     map[string]*ModelUsage
	Runs        int
	WorkSeconds float64
	Calibration Comparison
}

type ModelUsage struct {
	Pairs map[string]*UsagePair `json:",omitempty"`

	Runs               int
	WorkSeconds        float64
	Tokens, CostMicros *int64
}

func (m *Metrics) recordItem(item string, e event, estimate int, work float64) bool {
	if item != e.Item || !stepID.MatchString(item) {
		m.UnattributedSeconds += work
		return true
	}
	if m.ByItem == nil {
		m.ByItem = map[string]*ItemUsage{}
	}
	if m.ByItem[item] == nil {
		m.ByItem[item] = &ItemUsage{ByModel: map[string]*ModelUsage{}}
	}
	u := m.ByItem[item]
	u.Runs++
	u.WorkSeconds += work
	v := u.ByModel[e.Model]
	if v == nil {
		v = &ModelUsage{Tokens: new(int64), CostMicros: new(int64)}
		u.ByModel[e.Model] = v
	}
	v.Runs++
	v.WorkSeconds += work
	if !accumulate(&v.Tokens, e.Tokens) || !accumulate(&v.CostMicros, e.Cost) {
		return false
	}
	switch e.Result {
	case "complete", "completed", "success":
		if estimate > 0 && work > 0 {
			u.Calibration.add(estimate, work)
		}
	}
	return true
}

func (c *Comparison) add(minutes int, work float64) {
	c.Runs++
	c.PlannedSeconds += float64(minutes) * 60
	c.ActualSeconds += work
	c.VarianceSeconds = c.ActualSeconds - c.PlannedSeconds
}

// AdjustedMinutes is advisory only. Never infer a deadline from partial work.
func (u *ItemUsage) AdjustedMinutes(plan *int) *float64 {
	if u == nil || plan == nil || *plan <= 0 || u.Calibration.PlannedSeconds <= 0 {
		return nil
	}
	v := float64(*plan) * u.Calibration.ActualSeconds / u.Calibration.PlannedSeconds
	return &v
}
