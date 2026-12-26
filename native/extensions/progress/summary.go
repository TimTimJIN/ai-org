package progress

import (
	"cmp"
	"errors"
	"math"
	"slices"
	"time"
)

type Run struct {
	Session, Case string
	Useful        *bool
}
type Sum struct {
	Calls, Input, CacheRead, CacheWrite, Output int64
	// Weighted is a comparison estimate, not official quota usage.
	Weighted float64
}
type SessionSum struct {
	Session, Agent, Case string
	Start, End           time.Time
	First                int64
	Useful               *bool
	Sum                  Sum
}
type CaseSum struct {
	Case     string
	Sessions int
	Sum      Sum
}
type DaySum struct {
	Day, Agent       string
	Sessions, Unused int
	FirstAverage     float64
	Sum, UnusedSum   Sum
}
type Tokens struct {
	Sessions []SessionSum
	Cases    []CaseSum
	Days     []DaySum
}

func valid(c Call) bool {
	return c.ID != "" && c.Session != "" && (c.Agent == "claude" || c.Agent == "codex") && !c.At.IsZero() && min(c.Input, c.CacheRead, c.CacheWrite, c.Output) >= 0
}

func (s *Sum) add(c Call) bool {
	if s.Calls == math.MaxInt64 || s.Input > math.MaxInt64-c.Input || s.CacheRead > math.MaxInt64-c.CacheRead || s.CacheWrite > math.MaxInt64-c.CacheWrite || s.Output > math.MaxInt64-c.Output {
		return false
	}
	s.Calls++
	s.Input += c.Input
	s.CacheRead += c.CacheRead
	s.CacheWrite += c.CacheWrite
	s.Output += c.Output
	s.Weighted = float64(s.Input) + float64(s.CacheRead)*0.1 + float64(s.CacheWrite)*2 + float64(s.Output)*5
	return true
}

func same(a, b *bool) bool { return a == b || a != nil && b != nil && *a == *b }

func Summarize(calls []Call, runs []Run, loc *time.Location) (Tokens, error) {
	invalid := errors.New("集計の入力が不正です")
	overflow := errors.New("集計値が上限を超えました")
	if loc == nil {
		return Tokens{}, invalid
	}
	type key struct{ agent, name string }
	index := map[key]int{}
	var unique []Call
	for _, c := range calls {
		if !valid(c) {
			return Tokens{}, invalid
		}
		k := key{c.Agent, c.ID}
		if i, ok := index[k]; ok {
			unique[i] = merge(unique[i], c)
		} else {
			index[k] = len(unique)
			unique = append(unique, c)
		}
	}
	bySession := map[string]Run{}
	for _, c := range unique {
		bySession[c.Session] = Run{}
	}
	for _, r := range runs {
		old, ok := bySession[r.Session]
		if !ok {
			continue
		}
		if old.Session != "" && (old.Case != r.Case || !same(old.Useful, r.Useful)) {
			return Tokens{}, errors.New("会話の対応が一致しません")
		}
		bySession[r.Session] = r
	}
	slices.SortStableFunc(unique, func(a, b Call) int { return a.At.Compare(b.At) })
	sessions := map[key]*SessionSum{}
	cases := map[string]*CaseSum{}
	days := map[key]*DaySum{}
	for _, c := range unique {
		r := bySession[c.Session]
		dk := key{c.Agent, c.At.In(loc).Format("2006-01-02")}
		if days[dk] == nil {
			days[dk] = &DaySum{Day: dk.name, Agent: c.Agent}
		}
		day := days[dk]
		if cases[r.Case] == nil {
			cases[r.Case] = &CaseSum{Case: r.Case}
		}
		group := cases[r.Case]
		sk := key{c.Agent, c.Session}
		s := sessions[sk]
		if s == nil {
			if math.MaxInt64-c.Input-c.CacheRead < c.CacheWrite {
				return Tokens{}, overflow
			}
			s = &SessionSum{Session: c.Session, Agent: c.Agent, Case: r.Case, Start: c.At, First: c.Input + c.CacheRead + c.CacheWrite}
			sessions[sk] = s
			group.Sessions++
			day.Sessions++
			day.FirstAverage += float64(s.First)
			if r.Useful != nil {
				useful := *r.Useful
				s.Useful = &useful
				if !useful {
					day.Unused++
				}
			}
		}
		s.End = c.At
		if !s.Sum.add(c) || !group.Sum.add(c) || !day.Sum.add(c) || (s.Useful != nil && !*s.Useful && !day.UnusedSum.add(c)) {
			return Tokens{}, overflow
		}
	}
	var result Tokens
	for _, s := range sessions {
		result.Sessions = append(result.Sessions, *s)
	}
	for _, g := range cases {
		result.Cases = append(result.Cases, *g)
	}
	for _, d := range days {
		if d.Sessions > 0 {
			d.FirstAverage /= float64(d.Sessions)
		}
		result.Days = append(result.Days, *d)
	}
	slices.SortFunc(result.Sessions, func(a, b SessionSum) int {
		return cmp.Or(a.Start.Compare(b.Start), cmp.Compare(a.Agent, b.Agent), cmp.Compare(a.Session, b.Session))
	})
	slices.SortFunc(result.Cases, func(a, b CaseSum) int {
		return cmp.Or(cmp.Compare(b.Sum.Weighted, a.Sum.Weighted), cmp.Compare(a.Case, b.Case))
	})
	slices.SortFunc(result.Days, func(a, b DaySum) int { return cmp.Or(cmp.Compare(a.Day, b.Day), cmp.Compare(a.Agent, b.Agent)) })
	return result, nil
}
