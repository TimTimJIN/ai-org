package main

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
)

// Two separate invocations keep state in the test process from leaking across
// runs. A disagreement is a signal for investigation, not proof of flakiness.
type repetition struct {
	First, Second        sample
	Inconsistent         []string
	FullFallback         bool
	CacheAllowedOnSecond bool `json:",omitempty"`
}

func (r repetition) passed() bool {
	return r.First.Valid && r.Second.Valid && len(r.First.Failed) == 0 && len(r.Second.Failed) == 0 && len(r.Inconsistent) == 0
}

// Unknown inputs always keep both full runs fresh. Compare cached outcomes
// with an uncached reference, never use them for release verification.
func repeatPair(targets, expected []string, reuse bool, run func([]string, bool) sample) repetition {
	r := repetition{FullFallback: slices.Contains(targets, "./...")}
	r.CacheAllowedOnSecond = reuse && !r.FullFallback
	if !r.FullFallback {
		expected = targets
	}
	take := func(cache bool) sample {
		s := run(targets, cache)
		s.Valid = s.Valid && (cache || s.Cached == 0) && s.covers(expected)
		return s
	}
	r.First = take(false)
	if !r.First.Valid {
		return r
	}
	r.Second = take(r.CacheAllowedOnSecond)
	if !r.Second.Valid {
		return r
	}
	for _, name := range expected {
		if r.First.outcomes[name] != r.Second.outcomes[name] || !maps.Equal(r.First.tests[name], r.Second.tests[name]) {
			r.Inconsistent = append(r.Inconsistent, name)
		}
	}
	slices.Sort(r.Inconsistent)
	return r
}

func printRepeat(targets []string, pkgs []pkg, reuse bool) bool {
	var all []string
	for _, p := range pkgs {
		all = append(all, p.ImportPath)
	}
	r := repeatPair(targets, all, reuse && slices.Contains(targets, reusable), timedReuse)
	return json.NewEncoder(os.Stdout).Encode(r) == nil && r.passed()
}
