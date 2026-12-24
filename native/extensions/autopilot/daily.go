package autopilot

// Comparison includes only runs estimated before work began.
type Comparison struct {
	Runs                                           int
	PlannedSeconds, ActualSeconds, VarianceSeconds float64
}

// QualitySample counts repeated defect IDs within the selected ledger window.
// Unreported rework is excluded from both numerator and denominator.
type QualitySample struct {
	DefectReports, Recurrences, TimedRuns int
	ReworkSeconds, ObservedSeconds        float64
}

func (u *DailyUsage) record(e event, work float64, estimate int, defects map[string]bool) bool {
	if e.Suspended < 0 || work < 0 || (e.Rework != nil && (*e.Rework < 0 || *e.Rework > work)) {
		return false
	}
	if e.Tests != nil && (*e.Tests < 0 || *e.Tests > work) {
		return false
	}
	if e.Reviews != nil {
		if u.ObservedReviews == nil {
			u.ObservedReviews = new(int64)
		}
		if !accumulate(&u.ObservedReviews, e.Reviews) {
			return false
		}
		u.ReviewRuns++
	}
	if e.Tests != nil {
		if u.ObservedTestSeconds == nil {
			u.ObservedTestSeconds = new(float64)
		}
		*u.ObservedTestSeconds += *e.Tests
		u.TestRuns++
	}
	u.Runs++
	if e.Tokens != nil {
		u.TokenRuns++
	}
	if e.Cost != nil {
		u.CostRuns++
	}
	u.WorkSeconds += work
	switch e.Result {
	case "partial":
		u.Partial++
	case "failed", "failure", "error":
		u.Failed++
	}
	u.Completed = u.Runs - u.Partial - u.Failed
	if u.WorkSeconds > 0 {
		rate := float64(u.Completed) * 3600 / u.WorkSeconds
		u.CompletedPerWorkHour = &rate
	}
	if estimate > 0 {
		if u.Plan == nil {
			u.Plan = &Comparison{}
		}
		u.Plan.add(estimate, work)
	}
	u.recordQuality(e, work, defects)
	return true
}

// Ratios are fractions, not percentages. No timing is inferred for a run
// merely because it reported an issue.
type QualityRates struct {
	ReworkShare, TimeCoverage, RepeatShare *float64
}

func fraction(n, d float64) *float64 {
	if d <= 0 {
		return nil
	}
	v := n / d
	return &v
}

func (u *DailyUsage) recordQuality(e event, work float64, defects map[string]bool) {
	if u.Quality == nil {
		if e.Rework == nil && e.Defect == "" {
			return
		}
		u.Quality = &QualitySample{}
	}
	q := u.Quality
	if e.Rework != nil {
		q.TimedRuns++
		q.ObservedSeconds += work
		q.ReworkSeconds += *e.Rework
	}
	if e.Defect != "" {
		q.DefectReports++
		if defects[e.Defect] {
			q.Recurrences++
		}
		defects[e.Defect] = true
	}
	u.QualityRates = &QualityRates{
		ReworkShare:  fraction(q.ReworkSeconds, q.ObservedSeconds),
		TimeCoverage: fraction(q.ObservedSeconds, u.WorkSeconds),
		RepeatShare:  fraction(float64(q.Recurrences), float64(q.DefectReports)),
	}
}
