package autopilot

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"time"
)

var modelName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,95}$")

// Metrics uses elapsed time, never the per-run rounded billing minutes.
type Metrics struct {
	// NonWorkExcessSeconds85 includes suspended time. It does not authorize skipping checks.
	NonWorkExcessSeconds85 *float64
	// Hypothetical only. Keep work and suspensions unchanged. Unlinked
	// intervals include required validation, so this is not a savings claim.
	UtilizationIfGapsCappedAt30s                            *float64
	Continued, Separate                                     GapStats
	ByItem                                                  map[string]*ItemUsage
	UnattributedSeconds                                     float64
	ByDay                                                   map[string]map[string]*DailyUsage
	Runs, Partial, Failed, Completed, Open                  int
	WorkSeconds, IdleSeconds, ElapsedSeconds, MaxGapSeconds float64
	SuspendedSeconds                                        float64
	Within30s                                               int
	Utilization                                             *float64
	CostMicros                                              *int64
	Tokens                                                  *int64
}

// DailyUsage assigns each completed run to its end date in the recorded timezone.
type DailyUsage struct {
	TestRuns, ReviewRuns int
	ObservedTestSeconds  *float64
	ObservedReviews      *int64
	// Coverage counts include measured zeroes, never missing values.
	TokenRuns, CostRuns int
	// Charge the gap to the following run, using its end date and model.
	Continued, Separate   GapStats
	SuspendedSeconds      float64
	Completed             int
	CompletedPerWorkHour  *float64
	Plan                  *Comparison
	Quality               *QualitySample
	QualityRates          *QualityRates `json:",omitempty"`
	Runs, Failed, Partial int
	WorkSeconds           float64
	CostMicros, Tokens    *int64
}

type event struct {
	Tests     *float64 `json:"test_seconds"`
	Reviews   *int64   `json:"review_count"`
	Pair      string   `json:"usage_pair"`
	InputMode string   `json:"input_mode"`

	ContinuedFrom              string `json:"continued_from"`
	Item                       string
	Estimate                   *int     `json:"estimate_minutes"`
	Rework                     *float64 `json:"rework_seconds"`
	Defect                     string   `json:"defect_id"`
	Suspended                  float64  `json:"suspended_seconds"`
	At                         time.Time
	Run                        string `json:"run_id"`
	Event, Case, Result, Model string
	Cost                       *int64 `json:"cost_micros"`
	Tokens                     *int64
}

func accumulate(total **int64, value *int64) bool {
	if value == nil {
		*total = nil
		return true
	}
	if *value < 0 {
		return false
	}
	if *total != nil {
		**total += *value
		return **total >= 0
	}
	return true
}

// Measure accepts a serial single-case ledger. A trailing active run is
// reported separately. The elapsed window ends at the last completed run.
func Measure(r io.Reader) (Metrics, error) {
	return MeasureFrom(r, "")
}

// MeasureFrom starts at a specific start event, validating earlier history
// without charging a manual pause to the new observation window.
func MeasureFrom(r io.Reader, from string) (Metrics, error) {
	var previous string
	var begin event
	var m Metrics
	m.ByDay = make(map[string]map[string]*DailyUsage)
	var first, end time.Time

	defects := map[string]bool{}
	var id string
	seen := map[string]bool{}
	found := from == ""
	m.CostMicros = new(int64)
	m.Tokens = new(int64)
	scan := bufio.NewScanner(r)
	for line := 1; scan.Scan(); line++ {
		var e event
		bad := fmt.Errorf("invalid ledger at line %d", line)
		if !uniqueObject(scan.Bytes()) || json.Unmarshal(scan.Bytes(), &e) != nil || e.At.IsZero() || e.Run == "" || e.Case == "" {
			return Metrics{}, bad
		}
		if id == "" {
			id = e.Case
			first = e.At
		}
		if id != e.Case || e.At.Before(end) || e.At.Sub(first) == time.Duration(1<<63-1) {
			return Metrics{}, bad
		}
		switch e.Event {
		case "start":
			if !e.validUsageStart() {
				return Metrics{}, bad
			}
			if e.ContinuedFrom != "" && e.ContinuedFrom != previous {
				return Metrics{}, bad
			}

			if e.Tests != nil || e.Reviews != nil || e.Rework != nil || e.Defect != "" || (e.Estimate != nil && *e.Estimate < 0) {
				return Metrics{}, bad
			}
			if e.Suspended != 0 || begin.Run != "" || seen[e.Run] {
				return Metrics{}, bad
			}
			seen[e.Run] = true
			if e.Run == from {
				defects = map[string]bool{}
				found = true
				m = Metrics{ByDay: make(map[string]map[string]*DailyUsage), CostMicros: new(int64), Tokens: new(int64)}
				first = e.At
				end = time.Time{}
			}
			begin = e
			m.Open = 1
		case "end":
			if e.ContinuedFrom != "" || e.Pair != "" || e.InputMode != "" {
				return Metrics{}, bad
			}
			if e.Estimate != nil || (e.Defect != "" && !modelName.MatchString(e.Defect)) {
				return Metrics{}, bad
			}
			if begin.Run != e.Run || e.At.Before(begin.At) {
				return Metrics{}, bad
			}
			if !m.recordRun(begin, e, end, defects) {
				return Metrics{}, bad
			}
			end = e.At
			previous = e.Run
			begin = event{}
			m.Open = 0
			m.Runs++
		default:
			return Metrics{}, bad
		}
	}
	if err := scan.Err(); err != nil {
		return Metrics{}, err
	}
	if !found {
		return Metrics{}, fmt.Errorf("start event not found")
	}
	if m.Runs == 0 {
		m.CostMicros = nil
		m.Tokens = nil
		return m, nil
	}
	m.ElapsedSeconds = end.Sub(first).Seconds()
	if m.ElapsedSeconds > 0 {
		if _, excess, _, ok := GapBudget(m.WorkSeconds, m.IdleSeconds+m.SuspendedSeconds); ok {
			m.NonWorkExcessSeconds85 = &excess
		}
		v := m.WorkSeconds / m.ElapsedSeconds
		m.Utilization = &v
		remaining := m.WorkSeconds + m.SuspendedSeconds + max(0, m.IdleSeconds-m.Continued.ExcessSeconds-m.Separate.ExcessSeconds)
		if remaining > 0 {
			projected := m.WorkSeconds / remaining
			m.UtilizationIfGapsCappedAt30s = &projected
		}
	}
	return m, nil
}

func (m *Metrics) recordRun(begin, e event, end time.Time, defects map[string]bool) bool {
	estimate := 0
	if begin.Estimate != nil {
		estimate = *begin.Estimate
	}
	switch e.Result {
	case "partial":
		m.Partial++
	case "failed", "failure", "error":
		m.Failed++
	case "complete", "completed", "success":
		m.Completed++
	default:
		return false
	}
	if !accumulate(&m.CostMicros, e.Cost) || !accumulate(&m.Tokens, e.Tokens) {
		return false
	}
	day := e.At.Format("2006-01-02")
	if m.ByDay[day] == nil {
		m.ByDay[day] = make(map[string]*DailyUsage)
	}
	if e.Model == "" {
		e.Model = "unknown"
	}
	if !modelName.MatchString(e.Model) {
		e.Model = "other"
	}
	u := m.ByDay[day][e.Model]
	if u == nil {
		u = &DailyUsage{Tokens: new(int64), CostMicros: new(int64)}
		m.ByDay[day][e.Model] = u
	}
	work := e.At.Sub(begin.At).Seconds() - e.Suspended
	if !u.record(e, work, estimate, defects) {
		return false
	}
	m.SuspendedSeconds += e.Suspended
	u.SuspendedSeconds += e.Suspended
	if !m.recordItem(begin.Item, e, estimate, work) || !m.recordPair(begin, e) {
		return false
	}
	if !accumulate(&u.CostMicros, e.Cost) || !accumulate(&u.Tokens, e.Tokens) {
		return false
	}
	if !end.IsZero() {
		gap := begin.At.Sub(end).Seconds()
		if begin.ContinuedFrom != "" {
			m.Continued.add(gap)
			u.Continued.add(gap)
		} else {
			m.Separate.add(gap)
			u.Separate.add(gap)
		}
		m.IdleSeconds += gap
		m.MaxGapSeconds = max(m.MaxGapSeconds, gap)
		if gap <= 30 {
			m.Within30s++
		}
	}
	m.WorkSeconds += work
	return true
}
