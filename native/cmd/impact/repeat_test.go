package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"
)

func TestRepeatFresh(t *testing.T) {
	makeSample := func(status, test string) sample {
		s := sample{Valid: true, outcomes: map[string]string{"x": status}, tests: map[string]map[string]string{"x": {}}}
		if test != "" {
			s.tests["x"]["private-case"] = test
		}
		if status == "fail" {
			s.Failed = []string{"x"}
		} else {
			s.Passed = 1
		}
		return s
	}
	pass, fail := makeSample("pass", "pass"), makeSample("fail", "fail")
	cached := pass
	cached.Cached = 1
	for _, tc := range []struct {
		name            string
		first, second   sample
		accept, changed bool
		calls           int
	}{
		{"stable", pass, pass, true, false, 2},
		{"failure", fail, fail, false, false, 2},
		{"recovered", fail, pass, false, true, 2},
		{"regressed", pass, fail, false, true, 2},
		{"skipped", pass, makeSample("pass", "skip"), false, true, 2},
		{"missing", makeSample("pass", ""), pass, false, true, 2},
		{"different failure", makeSample("fail", "pass"), fail, false, true, 2},
		{"cached", cached, pass, false, false, 1},
		{"incomplete", pass, sample{}, false, false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, targets := range [][]string{{"x"}, {"./..."}} {
				calls := 0
				r := repeatFresh(targets, []string{"x"}, func(args []string) sample {
					if !slices.Equal(args, targets) {
						t.Fatal(args)
					}
					calls++
					if calls == 1 {
						return tc.first
					}
					return tc.second
				})
				raw, e := json.Marshal(r)
				if e != nil || bytes.Contains(raw, []byte("private-case")) || r.passed() != tc.accept || slices.Contains(r.Inconsistent, "x") != tc.changed || calls != tc.calls || r.FullFallback != (targets[0] == "./...") {
					t.Fatal(calls, r)
				}
			}
		})
	}
	for _, expected := range [][]string{nil, {"x", "z"}} {
		r := repeatFresh([]string{"./..."}, expected, func([]string) sample { return pass })
		if r.First.Valid || r.passed() {
			t.Fatal("unchecked package list")
		}
	}
}
