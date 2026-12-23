package autopilot

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

// Metrics uses elapsed time, never the per-run rounded billing minutes.
type Metrics struct {
	Runs, Partial, Failed, Completed, Open                  int
	WorkSeconds, IdleSeconds, ElapsedSeconds, MaxGapSeconds float64
	Within30s                                               int
	Utilization                                             *float64
	CostMicros                                              *int64
	Tokens                                                  *int64
}
type event struct {
	At                  time.Time
	Run                 string `json:"run_id"`
	Event, Case, Result string
	Cost                *int64 `json:"cost_micros"`
	Tokens              *int64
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
	var m Metrics
	var start, first, end time.Time
	var active, id string
	seen := map[string]bool{}
	m.CostMicros = new(int64)
	m.Tokens = new(int64)
	scan := bufio.NewScanner(r)
	for line := 1; scan.Scan(); line++ {
		var e event
		bad := fmt.Errorf("invalid ledger at line %d", line)
		if json.Unmarshal(scan.Bytes(), &e) != nil || e.At.IsZero() || e.Run == "" || e.Case == "" {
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
			if active != "" || seen[e.Run] {
				return Metrics{}, bad
			}
			seen[e.Run] = true
			active = e.Run
			start = e.At
			m.Open = 1
		case "end":
			if active != e.Run || e.At.Before(start) {
				return Metrics{}, bad
			}
			switch e.Result {
			case "partial":
				m.Partial++
			case "failed", "failure", "error":
				m.Failed++
			case "complete", "completed", "success":
				m.Completed++
			default:
				return Metrics{}, bad
			}
			if !accumulate(&m.CostMicros, e.Cost) || !accumulate(&m.Tokens, e.Tokens) {
				return Metrics{}, bad
			}
			if !end.IsZero() {
				gap := start.Sub(end).Seconds()
				m.IdleSeconds += gap
				m.MaxGapSeconds = max(m.MaxGapSeconds, gap)
				if gap <= 30 {
					m.Within30s++
				}
			}
			m.WorkSeconds += e.At.Sub(start).Seconds()
			end = e.At
			active = ""
			m.Open = 0
			m.Runs++
		default:
			return Metrics{}, bad
		}
	}
	if err := scan.Err(); err != nil {
		return Metrics{}, err
	}
	if m.Runs == 0 {
		m.CostMicros = nil
		m.Tokens = nil
		return m, nil
	}
	m.ElapsedSeconds = end.Sub(first).Seconds()
	if m.ElapsedSeconds > 0 {
		v := m.WorkSeconds / m.ElapsedSeconds
		m.Utilization = &v
	}
	return m, nil
}
