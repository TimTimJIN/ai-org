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

type report struct {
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

func measure(r io.Reader, now time.Time) (report, error) {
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
		if e != nil || at.Before(previous) || at.After(now) {
			return report{}, fmt.Errorf("invalid clock at %d", n)
		}
		previous = at
		// Dialog outcomes can share a clock tick with the alert. They are
		// metadata, never a heartbeat or evidence of a longer healthy streak.
		if fields[1] == "dialog_ok" || fields[1] == "dialog_unconfirmed" {
			if !dialogPending {
				return report{}, fmt.Errorf("orphan dialog at %d", n)
			}
			if fields[1] == "dialog_ok" {
				m.DialogOK++
			} else {
				m.DialogUnconfirmed++
			}
			dialogPending = false
			continue
		}
		if fields[1] == "delivery_failed" {
			if m.LastSeen.IsZero() {
				return report{}, fmt.Errorf("orphan failure at %d", n)
			}
			m.DeliveryFailures++
			if m.UnresolvedSince == nil {
				began := at
				m.UnresolvedSince = &began
				m.Incidents++
			}
			if !first.IsZero() {
				m.Breaks++
				first = time.Time{}
				m.CurrentSeconds = 0
				m.CurrentSamples = 0
				m.CurrentMaxGapSeconds = 0
			}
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
		// Count recorded alerts, not deliveries. A pause ends observation
		// without proving that the preceding incident recovered.
		switch fields[1] {
		case "healthy":
			if m.UnresolvedSince != nil {
				seconds := at.Sub(*m.UnresolvedSince).Seconds()
				m.LastRecoverySeconds = &seconds
				m.Recovered++
				m.UnresolvedSince = nil
			}
		case "watch_notify", "worker_notify", "invalid_clock_or_missing", "no_heartbeat", "missing_automation", "wrong_thread", "missing_case":
			dialogPending = true
			if m.UnresolvedSince == nil {
				begin := at
				m.UnresolvedSince = &begin
				m.Incidents++
			}
			switch fields[1] {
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
			return report{}, fmt.Errorf("unknown status at %d", n)
		}
		if !first.IsZero() && (fields[1] != "healthy" || gap > time.Minute) {
			m.Breaks++
			first = time.Time{}
			m.CurrentSeconds = 0
			m.CurrentSamples = 0
			m.CurrentMaxGapSeconds = 0
		}
		if fields[1] == "healthy" {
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
		m.LastSeen = at
		m.LastStatus = fields[1]
	}
	if e := s.Err(); e != nil {
		return report{}, e
	}
	if m.LastSeen.IsZero() {
		return report{}, fmt.Errorf("no observations")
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
	m, e := measure(os.Stdin, time.Now())
	if e == nil {
		e = json.NewEncoder(os.Stdout).Encode(m)
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
