package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestIncident(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var b strings.Builder
	for i, s := range []string{"healthy", "watch_notify", "delivery_failed", "worker_notify", "healthy", "worker_notify", "paused", "healthy", "no_heartbeat"} {
		fmt.Fprintln(&b, start.Add(time.Duration(i)*30*time.Second).Format(time.RFC3339), s)
	}
	now := start.Add(240 * time.Second)
	m, e := measure(strings.NewReader(b.String()), now)
	if e != nil || m.Incidents != 3 || m.Recovered != 1 || m.WatchAlerts != 1 || m.WorkerAlerts != 2 || m.DeliveryFailures != 1 || m.LastRecoverySeconds == nil || *m.LastRecoverySeconds != 90 || m.UnresolvedSince == nil || !m.UnresolvedSince.Equal(now) || m.CurrentSince != nil {
		t.Fatal(m, e)
	}
}

func TestDuration(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var b strings.Builder
	add := func(sec int, s string) {
		fmt.Fprintln(&b, start.Add(time.Duration(sec)*time.Second).Format(time.RFC3339), s)
	}
	for i := 0; i <= 86400; i += 30 {
		add(i, "healthy")
		if i == 43200 || i == 86400 {
			segment, e := measure(strings.NewReader(b.String()), start.Add(time.Duration(i)*time.Second))
			if e != nil || segment.CurrentSamples != i/30+1 || segment.CurrentMaxGapSeconds != 30 || !segment.Current12h || segment.Current24h != (i == 86400) || !segment.CurrentSince.Equal(start) {
				t.Fatal(segment, e)
			}
		}
	}
	add(86430, "paused")
	add(86460, "healthy")
	add(86530, "healthy")
	now := start.Add(86531 * time.Second)
	m, e := measure(strings.NewReader(b.String()), now)
	if e != nil || m.CurrentSamples != 1 || m.LongestSamples != 2881 || m.CurrentMaxGapSeconds != 0 || m.LongestMaxGapSeconds != 30 || m.Breaks != 2 || m.CurrentSeconds != 0 || m.LongestSeconds != 86400 || !m.Observed12h || !m.Observed24h || !m.Fresh {
		t.Fatal(m, e)
	}
	if _, e = measure(strings.NewReader(b.String()), start); e == nil {
		t.Fatal("future")
	}
	if m.Current12h || m.Current24h || !m.CurrentSince.Equal(now.Add(-time.Second)) || !m.LongestSince.Equal(start) || !m.LongestUntil.Equal(start.Add(24*time.Hour)) || m.LongestObservationGapSeconds != 70 {
		t.Fatal(m)
	}
	stale, e := measure(strings.NewReader(b.String()), now.Add(time.Minute))
	if e != nil || stale.CurrentSamples != 0 || stale.LongestSamples != 2881 || stale.CurrentSince != nil || stale.Current12h || stale.Fresh || !stale.Observed24h {
		t.Fatal(stale, e)
	}
	add(86530, "healthy")
	if _, e = measure(strings.NewReader(b.String()), now); e == nil {
		t.Fatal("duplicate")
	}
}

func TestContinuityThreshold(t *testing.T) {
	start := time.Unix(1767225600, 0).UTC()
	for _, extra := range []time.Duration{0, 1} {
		end := start.Add(time.Minute + extra)
		raw := fmt.Sprintf("%s healthy\n%s healthy\n", start.Format(time.RFC3339Nano), end.Format(time.RFC3339Nano))
		m, err := measure(strings.NewReader(raw), end.Add(time.Minute))
		if err != nil || !m.Fresh || m.Breaks != int(extra) || m.CurrentSamples != 2-int(extra) || m.CurrentMaxGapSeconds != 60*(1-float64(extra)) {
			t.Fatal(m, err)
		}
		m, err = measure(strings.NewReader(raw), end.Add(time.Minute+time.Nanosecond))
		if err != nil || m.Fresh || m.CurrentSamples != 0 || m.CurrentMaxGapSeconds != 0 {
			t.Fatal(m, err)
		}
	}
}
