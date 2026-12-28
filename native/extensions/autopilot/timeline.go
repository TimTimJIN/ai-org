package autopilot

import (
	"bufio"
	"encoding/json"
	"io"
	"regexp"
	"sort"
	"time"
)

// Timeline counts durations per actor, separately from elapsed wall time.
// The map keys come from allowlists. No prompt, identifier or free text leaves
// the reader. In particular, a legacy summary isn't evidence of authorship.
type Timeline struct {
	Runs, Replays, LegacyUnattributed, Peak int
	WallMS                                  int64
	Actors                                  map[string]*WorkTotals
	Handoffs, Leads, ReviewParts            map[string]int
}
type WorkTotals struct {
	Runs, Completed, Rework, TokenSamples int
	Tokens                                int64
	StageMS                               map[string]int64
}
type interval struct {
	Run                                    string
	Part                                   int
	Lead, Actor, Reviewer, Previous, Stage string
	Start, End                             time.Time
	Completed, Rework                      bool
	Tokens                                 *int64
}

var runName = regexp.MustCompile("^[A-Za-z0-9_-]{1,96}$")

func actorName(s string) bool {
	return s == "Claude Code" || s == "Codex" || s == "Gemini" || s == "Antigravity"
}
func (v interval) valid() bool {
	if v.Start.Year() < 2000 || v.End.Year() > 2100 {
		return false
	}
	if !runName.MatchString(v.Run) || v.Part < 0 || !actorName(v.Lead) || !actorName(v.Actor) || v.Start.IsZero() || !v.End.After(v.Start) || v.End.Sub(v.Start) > 7*24*time.Hour || v.End.Sub(v.Start) < time.Millisecond {
		return false
	}
	if v.Reviewer != "" && (!actorName(v.Reviewer) || v.Reviewer == v.Actor) || v.Previous != "" && (!actorName(v.Previous) || v.Previous == v.Lead || v.Part != 0) {
		return false
	}
	if v.Tokens != nil && (*v.Tokens < 0 || *v.Tokens > 1_000_000_000_000) {
		return false
	}
	switch v.Stage {
	case "work", "verify", "review_wait", "user_wait", "maintenance", "manual_stop", "unclassified":
		return true
	}
	return false
}
func parseInterval(raw []byte) (interval, bool, error) {
	var v interval
	if !uniqueObject(raw) {
		return v, false, invalid
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return v, false, invalid
	}
	if _, ok := fields["summary"]; ok {
		// Only accept the old five-field format, never silently demote a new row.
		if len(fields) != 5 {
			return v, false, invalid
		}
		for _, k := range []string{"start", "end", "item", "state", "summary"} {
			if a := fields[k]; len(a) == 0 || a[0] != '"' {
				return v, false, invalid
			}
		}
		return v, true, nil
	}
	for _, key := range []string{"Run", "Part", "Actor", "Lead", "Start", "End", "Stage"} {
		if len(fields[key]) == 0 || string(fields[key]) == "null" {
			return v, false, invalid
		}
	}
	if decode(raw, &v) != nil || !v.valid() {
		return v, false, invalid
	}
	return v, false, nil
}
func sameInterval(a, b interval) bool {
	if a.Tokens != nil && b.Tokens != nil && *a.Tokens == *b.Tokens {
		b.Tokens = a.Tokens
	}
	a.Start = a.Start.UTC()
	a.End = a.End.UTC()
	b.Start = b.Start.UTC()
	b.End = b.End.UTC()
	return a == b
}

type edge struct {
	at    int64
	delta int
}

func (t *Timeline) countRun(parts map[int]interval, edges *[]edge) error {
	first := parts[0]
	var last time.Time
	for i := 0; i < len(parts); i++ {
		v, ok := parts[i]
		if !ok || v.Start.Before(last) || v.Actor != first.Actor || v.Lead != first.Lead || v.Completed && i != len(parts)-1 {
			return invalid
		}
		last = v.End
		x := t.Actors[v.Actor]
		if x == nil {
			x = &WorkTotals{StageMS: map[string]int64{}}
			t.Actors[v.Actor] = x
		}
		if i == 0 {
			x.Runs++
			t.Runs++
			t.Leads[v.Lead]++
		}
		if v.Reviewer != "" {
			t.ReviewParts[v.Reviewer]++
		}
		if v.Completed {
			x.Completed++
		}
		if v.Rework {
			x.Rework++
		}
		if v.Tokens != nil {
			x.Tokens += *v.Tokens
			x.TokenSamples++
		}
		if v.Previous != "" {
			t.Handoffs[v.Previous+" -> "+v.Lead]++
		}
		x.StageMS[v.Stage] += v.End.Sub(v.Start).Milliseconds()
		if v.Stage == "work" || v.Stage == "verify" {
			*edges = append(*edges, edge{v.Start.UnixMilli(), 1}, edge{v.End.UnixMilli(), -1})
		}
	}
	return nil
}
func MeasureTimeline(src io.Reader) (Timeline, error) {
	t := Timeline{Actors: map[string]*WorkTotals{}, Handoffs: map[string]int{}, Leads: map[string]int{}, ReviewParts: map[string]int{}}
	runs := map[string]map[int]interval{}
	scan := bufio.NewScanner(src)
	for lines := 0; scan.Scan(); lines++ {
		if lines >= 100000 {
			return Timeline{}, invalid
		}
		v, old, err := parseInterval(scan.Bytes())
		if err != nil {
			return Timeline{}, err
		}
		if old {
			t.LegacyUnattributed++
			continue
		}
		if runs[v.Run] == nil {
			runs[v.Run] = map[int]interval{}
		}
		if prior, ok := runs[v.Run][v.Part]; ok {
			if !sameInterval(prior, v) {
				return Timeline{}, invalid
			}
			t.Replays++
			continue
		}
		runs[v.Run][v.Part] = v
	}
	if scan.Err() != nil {
		return Timeline{}, invalid
	}
	var edges []edge
	for _, parts := range runs {
		if t.countRun(parts, &edges) != nil {
			return Timeline{}, invalid
		}
	}
	sort.Slice(edges, func(i, j int) bool {
		a, b := edges[i], edges[j]
		if a.at == b.at {
			return a.delta < b.delta
		}
		return a.at < b.at
	})
	live := 0
	var prior int64
	for _, e := range edges {
		if live > 0 {
			t.WallMS += e.at - prior
		}
		live += e.delta
		t.Peak = max(t.Peak, live)
		prior = e.at
	}
	return t, nil
}
