package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestDuration(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var b strings.Builder
	add := func(sec int, s string) {
		fmt.Fprintln(&b, start.Add(time.Duration(sec)*time.Second).Format(time.RFC3339), s)
	}
	for i := 0; i <= 86400; i += 30 {
		add(i, "healthy")
	}
	add(86430, "paused")
	add(86460, "healthy")
	add(86530, "healthy")
	now := start.Add(86531 * time.Second)
	m, e := measure(strings.NewReader(b.String()), now)
	if e != nil || m.Breaks != 2 || m.CurrentSeconds != 0 || m.LongestSeconds != 86400 || !m.Observed12h || !m.Observed24h || !m.Fresh {
		t.Fatal(m, e)
	}
	if _, e = measure(strings.NewReader(b.String()), start); e == nil {
		t.Fatal("future")
	}
	add(86530, "healthy")
	if _, e = measure(strings.NewReader(b.String()), now); e == nil {
		t.Fatal("duplicate")
	}
}
