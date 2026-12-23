package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestFirstMilestones(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var b strings.Builder
	add := func(at time.Time, s string) { fmt.Fprintln(&b, at.Format(time.RFC3339Nano), s) }
	check := func(now time.Time) report {
		m, e := measure(strings.NewReader(b.String()), now)
		if e != nil {
			t.Fatal(e)
		}
		return m
	}
	for i := 0; i < 720; i++ {
		add(start.Add(time.Duration(i)*time.Minute), "healthy")
	}
	before := start.Add(12*time.Hour - time.Nanosecond)
	add(before, "healthy")
	if m := check(before); m.First12h != nil || m.Observed12h {
		t.Fatal(m)
	}
	seen := before.Add(2 * time.Second)
	add(seen, "healthy")
	add(seen.Add(time.Second), "paused")
	next := seen.Add(time.Minute)
	for i := 0; i <= 1440; i++ {
		add(next.Add(time.Duration(i)*time.Minute), "healthy")
	}
	end := next.Add(24 * time.Hour)
	m := check(end.Add(2 * time.Minute))
	if m.Fresh || m.Current12h || m.Current24h || !m.Observed12h || !m.Observed24h || m.First12h == nil || m.First24h == nil || *m.First12h != (milestone{start, seen, 722, 60}) || *m.First24h != (milestone{next, end, 1441, 60}) {
		t.Fatal(m)
	}
}
