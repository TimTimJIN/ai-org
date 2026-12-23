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

type report struct {
	LastStatus                                           string
	LastSeen                                             time.Time
	CurrentSeconds, LongestSeconds, MaxHealthyGapSeconds float64
	Samples, Breaks                                      int
	Fresh, Observed12h, Observed24h                      bool
}

func measure(r io.Reader, now time.Time) (report, error) {
	var m report
	var first time.Time
	s := bufio.NewScanner(r)
	for n := 1; s.Scan(); n++ {
		fields := strings.Fields(s.Text())
		if len(fields) != 2 {
			return report{}, fmt.Errorf("invalid observation %d", n)
		}
		at, e := time.Parse(time.RFC3339Nano, fields[0])
		if e != nil || !at.After(m.LastSeen) || at.After(now) {
			return report{}, fmt.Errorf("invalid clock at %d", n)
		}
		gap := at.Sub(m.LastSeen)
		if !first.IsZero() && (fields[1] != "healthy" || gap > time.Minute) {
			m.Breaks++
			first = time.Time{}
			m.CurrentSeconds = 0
		}
		if fields[1] == "healthy" {
			if first.IsZero() {
				first = at
			} else {
				m.MaxHealthyGapSeconds = max(m.MaxHealthyGapSeconds, gap.Seconds())
			}
			m.Samples++
			m.CurrentSeconds = at.Sub(first).Seconds()
			m.LongestSeconds = max(m.LongestSeconds, m.CurrentSeconds)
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
	}
	m.Observed12h = m.LongestSeconds >= 12*3600
	m.Observed24h = m.LongestSeconds >= 24*3600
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
