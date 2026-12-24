// Command watch-report distinguishes continued observations from agent work.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// milestone preserves the first actual qualifying observation even if a
// later uninterrupted interval becomes the longest. It is not worker time.
type milestone struct {
	Since, Seen   time.Time
	Samples       int
	MaxGapSeconds float64
}

// An alert can be rate-limited. An absent outcome is not a delivery failure.
// Duration measures the time between recorded events, not time to visibility.
// Only the next log row can supply a result. Adjacency implies no time limit.
type alertTrace struct {
	DeliveryFailedAt *time.Time
	Status           string
	At               time.Time
	Outcome          string
	ResultAt         *time.Time
	ResultSeconds    *float64
}

func (m *report) recordDialog(at time.Time, result string) {
	seconds := at.Sub(m.LastAlert.At).Seconds()
	m.LastAlert.Outcome = result
	m.LastAlert.ResultAt = &at
	m.LastAlert.ResultSeconds = &seconds
	m.AlertsWithoutDialog--
	if result == "dialog_ok" {
		m.DialogOK++
	} else {
		m.DialogUnconfirmed++
	}
}

type report struct {
	LastAlert                     *alertTrace
	AlertsWithoutDialog           int
	First12h, First24h            *milestone
	DialogOK, DialogUnconfirmed   int
	SuspectSamples, ReviewSamples int

	CurrentSamples, LongestSamples                                    int
	CurrentMaxGapSeconds, LongestMaxGapSeconds                        float64
	Incidents, Recovered, WatchAlerts, WorkerAlerts, DeliveryFailures int
	LastRecoverySeconds                                               *float64
	UnresolvedSince                                                   *time.Time
	CurrentSince, LongestSince, LongestUntil                          *time.Time
	Current12h, Current24h                                            bool
	LongestObservationGapSeconds                                      float64
	LastStatus                                                        string
	LastSeen                                                          time.Time
	CurrentSeconds, LongestSeconds, MaxHealthyGapSeconds              float64
	Samples, Breaks                                                   int
	Fresh, Observed12h, Observed24h                                   bool
}

func (m *report) incident(at time.Time) {
	if m.UnresolvedSince == nil {
		m.UnresolvedSince = &at
		m.Incidents++
	}
}

func (m *report) interrupt(first time.Time) time.Time {
	if !first.IsZero() {
		m.Breaks++
		m.CurrentSeconds = 0
		m.CurrentSamples = 0
		m.CurrentMaxGapSeconds = 0
	}
	return time.Time{}
}

func (m *report) recordStatus(status string, at time.Time, n int) (bool, error) {
	var dialogPending bool
	// Count recorded alerts, not deliveries. A pause ends observation
	// without proving that the preceding incident recovered.
	switch status {
	case "healthy":
		if m.UnresolvedSince != nil {
			seconds := at.Sub(*m.UnresolvedSince).Seconds()
			m.LastRecoverySeconds = &seconds
			m.Recovered++
			m.UnresolvedSince = nil
		}
	case "watch_notify", "worker_notify", "invalid_clock_or_missing", "no_heartbeat", "missing_automation", "wrong_thread", "missing_case":
		dialogPending = true
		m.LastAlert = &alertTrace{Status: status, At: at, Outcome: "no_dialog_record"}
		m.AlertsWithoutDialog++
		m.incident(at)
		switch status {
		case "watch_notify":
			m.WatchAlerts++
		case "worker_notify":
			m.WorkerAlerts++
		}
	case "watch_suspect", "worker_suspect":
		m.SuspectSamples++
	case "watch_recovery_review", "worker_recovery_review":
		m.ReviewSamples++
	case "stopped", "paused", "held", "case_blocked", "ready":
		m.UnresolvedSince = nil
	case "testing":
	default:
		return false, fmt.Errorf("unknown status at %d", n)
	}
	return dialogPending, nil
}

func (m *report) observe(first, at time.Time, gap time.Duration, healthy bool) time.Time {
	if !healthy || gap > time.Minute {
		first = m.interrupt(first)
	}
	if healthy {

		if first.IsZero() {
			first = at
		} else {
			m.CurrentMaxGapSeconds = max(m.CurrentMaxGapSeconds, gap.Seconds())
			m.MaxHealthyGapSeconds = max(m.MaxHealthyGapSeconds, gap.Seconds())
		}
		m.Samples++
		m.CurrentSamples++
		elapsed := at.Sub(first)
		m.CurrentSeconds = elapsed.Seconds()
		if elapsed >= 12*time.Hour && m.First12h == nil {
			m.First12h = &milestone{first, at, m.CurrentSamples, m.CurrentMaxGapSeconds}
		}
		if elapsed >= 24*time.Hour && m.First24h == nil {
			m.First24h = &milestone{first, at, m.CurrentSamples, m.CurrentMaxGapSeconds}
		}
		if m.LongestSince == nil || m.CurrentSeconds > m.LongestSeconds {
			begin, finish := first, at
			m.LongestSince, m.LongestUntil = &begin, &finish
			m.LongestSeconds = m.CurrentSeconds
			m.LongestSamples = m.CurrentSamples
			m.LongestMaxGapSeconds = m.CurrentMaxGapSeconds
		}
	}
	return first
}

// A live producer can append during the read. Validate against the clock
// after receiving each row and assess freshness again at EOF.
func measureStream(r io.Reader, clock func() time.Time) (report, error) {
	var m report
	var first, previous time.Time
	var dialogPending bool
	s := bufio.NewScanner(r)
	for n := 1; s.Scan(); n++ {
		fields := strings.Fields(s.Text())
		if len(fields) != 2 {
			return report{}, fmt.Errorf("invalid observation %d", n)
		}
		at, e := time.Parse(time.RFC3339Nano, fields[0])
		if e != nil || at.Before(previous) || at.After(clock()) {
			return report{}, fmt.Errorf("invalid clock at %d", n)
		}
		previous = at
		// Dialog outcomes can share a clock tick with the alert. They are
		// metadata, never a heartbeat or evidence of a longer healthy streak.
		if fields[1] == "dialog_ok" || fields[1] == "dialog_unconfirmed" {
			if !dialogPending {
				return report{}, fmt.Errorf("orphan dialog at %d", n)
			}
			m.recordDialog(at, fields[1])
			dialogPending = false
			continue
		}
		if fields[1] == "delivery_failed" {
			if m.LastSeen.IsZero() {
				return report{}, fmt.Errorf("orphan failure at %d", n)
			}
			if dialogPending {
				m.LastAlert.DeliveryFailedAt = &at
				m.LastAlert.Outcome = "delivery_failed"
			}
			m.DeliveryFailures++
			m.incident(at)
			first = m.interrupt(first)
			m.LastStatus = "delivery_failed"
			dialogPending = false
			continue
		}
		if !at.After(m.LastSeen) {
			return report{}, fmt.Errorf("duplicate observation %d", n)
		}
		dialogPending = false
		gap := at.Sub(m.LastSeen)
		if !m.LastSeen.IsZero() {
			m.LongestObservationGapSeconds = max(m.LongestObservationGapSeconds, gap.Seconds())
		}
		var err error
		dialogPending, err = m.recordStatus(fields[1], at, n)
		if err != nil {
			return report{}, err
		}
		first = m.observe(first, at, gap, fields[1] == "healthy")
		m.LastSeen = at
		m.LastStatus = fields[1]
	}
	if e := s.Err(); e != nil {
		return report{}, e
	}
	if m.LastSeen.IsZero() {
		return report{}, fmt.Errorf("no observations")
	}
	now := clock()
	if previous.After(now) {
		return report{}, fmt.Errorf("invalid clock at end of input")
	}
	m.Fresh = now.Sub(m.LastSeen) <= time.Minute
	if !m.Fresh {
		m.CurrentSeconds = 0
		m.CurrentSamples = 0
		m.CurrentMaxGapSeconds = 0
	} else if !first.IsZero() {
		m.CurrentSince = &first
	}
	m.Current12h = m.CurrentSeconds >= 12*3600
	m.Current24h = m.CurrentSeconds >= 24*3600
	m.Observed12h = m.First12h != nil
	m.Observed24h = m.First24h != nil
	return m, nil
}
func main() {
	m, e := measureStream(os.Stdin, time.Now)
	if e == nil {
		e = json.NewEncoder(os.Stdout).Encode(m)
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
