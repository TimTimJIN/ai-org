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
	u.Runs++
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
		u.Plan.Runs++
		u.Plan.PlannedSeconds += float64(estimate) * 60
		u.Plan.ActualSeconds += work
		u.Plan.VarianceSeconds = u.Plan.ActualSeconds - u.Plan.PlannedSeconds
	}
	if e.Rework != nil || e.Defect != "" {
		if u.Quality == nil {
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
	}
	return true
}
