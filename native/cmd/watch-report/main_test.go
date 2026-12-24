package main

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

func measure(r io.Reader, now time.Time) (report, error) {
	return measureStream(r, func() time.Time { return now })
}

func TestLiveClock(t *testing.T) {
	const raw = "2026-01-01T00:00:00Z healthy\n2026-01-01T00:00:30Z healthy\n"
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		times     []int
		ok, fresh bool
	}{
		{[]int{0, 30, 30}, true, true},
		{[]int{0, 30, 91}, true, false},
		{[]int{0, 29, 31}, false, false},
		{[]int{0, 30, 29}, false, false},
	} {
		i := 0
		r, err := measureStream(strings.NewReader(raw), func() time.Time {
			v := start.Add(time.Duration(tc.times[i]) * time.Second)
			i++
			return v
		})
		if (err == nil) != tc.ok || r.Fresh != tc.fresh || tc.ok && r.LongestSeconds != 30 {
			t.Fatal(tc, r, err)
		}
	}
}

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

func TestMissingWatcherBreaksMeasurement(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var b strings.Builder
	for i, s := range []string{"healthy", "healthy", "invalid_clock_or_missing", "delivery_failed", "invalid_clock_or_missing", "dialog_ok", "healthy", "healthy"} {
		fmt.Fprintln(&b, start.Add(time.Duration(i)*10*time.Second).Format(time.RFC3339), s)
	}
	m, err := measure(strings.NewReader(b.String()), start.Add(70*time.Second))
	if err != nil || m.Breaks != 1 || m.Incidents != 1 || m.Recovered != 1 ||
		m.CurrentSamples != 2 || m.CurrentSeconds != 10 || m.LongestSeconds != 10 ||
		m.DeliveryFailures != 1 || m.DialogOK != 1 || m.LastRecoverySeconds == nil || *m.LastRecoverySeconds != 40 {
		t.Fatal(m, err)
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

func TestDialogIsNotObservation(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 2, 0, 0, time.UTC)
	raw := `2026-01-01T00:00:00Z worker_suspect
2026-01-01T00:00:10Z worker_recovery_review
2026-01-01T00:00:20Z worker_notify
2026-01-01T00:00:20Z dialog_ok
2026-01-01T00:00:55Z watch_notify
`
	m, e := measure(strings.NewReader(raw+"2026-01-01T00:01:10Z dialog_unconfirmed\n"), now)
	if e != nil || m.Fresh || m.LastStatus != "watch_notify" || m.DialogOK != 1 || m.DialogUnconfirmed != 1 || m.Incidents != 1 || m.Samples != 0 || m.SuspectSamples != 1 || m.ReviewSamples != 1 {
		t.Fatal(m, e)
	}
	for _, tail := range []string{"00:00:54Z dialog_ok", "00:00:56Z unknown", "00:00:56Z dialog_ok\n2026-01-01T00:01:00Z dialog_ok", "00:00:56Z healthy\n2026-01-01T00:01:00Z dialog_ok"} {
		if _, e := measure(strings.NewReader(raw+"2026-01-01T"+tail+"\n"), now); e == nil {
			t.Fatal(tail)
		}
	}
}

func TestFailureInterruptsHealthy(t *testing.T) {
	raw := `2026-01-01T00:00:00Z healthy
2026-01-01T00:00:30Z healthy
2026-01-01T00:00:30Z delivery_failed
`
	m, e := measure(strings.NewReader(raw), time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC))
	if e != nil || m.Breaks != 1 || m.CurrentSamples != 0 || m.LastStatus != "delivery_failed" || m.UnresolvedSince == nil || m.LongestSeconds != 30 {
		t.Fatal(m, e)
	}
}

func TestAlertTrace(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC)
	const alert = "2026-01-01T00:00:00Z watch_notify\n"
	const ok = "2026-01-01T00:00:04.25Z dialog_ok\n"
	const next = "2026-01-01T00:00:20Z worker_notify\n"
	const healthy = "2026-01-01T00:00:30Z healthy\n"
	for _, tc := range []struct {
		raw, status, outcome string
		missing              int
		delay                float64
	}{
		{alert, "watch_notify", "no_dialog_record", 1, 0},
		{alert + "2026-01-01T00:01:00Z dialog_ok\n", "watch_notify", "dialog_ok", 0, 60},
		{alert + healthy + "2026-01-01T00:00:31Z delivery_failed\n", "watch_notify", "no_dialog_record", 1, 0},
		{alert + ok + "2026-01-01T00:00:05Z delivery_failed\n", "watch_notify", "dialog_ok", 0, 4.25},
		{alert + ok + healthy, "watch_notify", "dialog_ok", 0, 4.25},
		{alert + ok + next + healthy, "worker_notify", "no_dialog_record", 1, 0},
		{alert + next + "2026-01-01T00:00:20Z dialog_unconfirmed\n", "worker_notify", "dialog_unconfirmed", 1, 0},
		{alert + next + "2026-01-01T00:00:21Z delivery_failed\n", "worker_notify", "delivery_failed", 2, 0},
	} {
		m, e := measure(strings.NewReader(tc.raw), now)
		a := m.LastAlert
		if e != nil || a == nil || a.Status != tc.status || a.Outcome != tc.outcome || m.AlertsWithoutDialog != tc.missing {
			t.Fatal(tc, m, e)
		}
		if (a.DeliveryFailedAt != nil) != (tc.outcome == "delivery_failed") {
			t.Fatal(a)
		}
		if tc.outcome == "no_dialog_record" || tc.outcome == "delivery_failed" {
			if a.ResultAt != nil || a.ResultSeconds != nil {
				t.Fatal(a)
			}
		} else if a.ResultAt == nil || a.ResultSeconds == nil || *a.ResultSeconds != tc.delay || a.ResultAt.Sub(a.At).Seconds() != tc.delay {
			t.Fatal(a)
		}
	}
	if m, e := measure(strings.NewReader(healthy), now); e != nil || m.LastAlert != nil || m.AlertsWithoutDialog != 0 {
		t.Fatal(m, e)
	}
}
