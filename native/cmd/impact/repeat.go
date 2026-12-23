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
	First, Second sample
	Inconsistent  []string
	FullFallback  bool
}

func (r repetition) passed() bool {
	return r.First.Valid && r.Second.Valid && len(r.First.Failed) == 0 && len(r.Second.Failed) == 0 && len(r.Inconsistent) == 0
}

func repeatFresh(targets, expected []string, run func([]string) sample) repetition {
	r := repetition{FullFallback: slices.Contains(targets, "./...")}
	if !r.FullFallback {
		expected = targets
	}
	take := func() sample {
		s := run(targets)
		s.Valid = s.Valid && s.Cached == 0 && s.covers(expected)
		return s
	}
	r.First = take()
	if !r.First.Valid {
		return r
	}
	r.Second = take()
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

func printRepeat(targets []string, pkgs []pkg) bool {
	var all []string
	for _, p := range pkgs {
		all = append(all, p.ImportPath)
	}
	r := repeatFresh(targets, all, timed)
	return json.NewEncoder(os.Stdout).Encode(r) == nil && r.passed()
}
