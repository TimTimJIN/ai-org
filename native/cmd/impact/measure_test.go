package main

import (
	"slices"
	"testing"
)

func TestResults(t *testing.T) {
	r := parseResults([]byte(`{"Action":"output","Package":"x","Output":"ok  x (cached)"}
{"Action":"pass","Test":"x","Package":"x"}
{"Action":"pass","Package":"x"}
{"Action":"skip","Package":"y"}`), true)
	if !r.Valid || r.Passed != 1 || r.Cached != 1 || r.Skipped != 1 {
		t.Fatal(r)
	}
	if parseResults(nil, true).Valid || parseResults([]byte(`{"Action":"pass","Package":"x"}`), false).Valid {
		t.Fatal("bad output")
	}
}
func TestCompare(t *testing.T) {
	var calls int
	run := func(targets []string) sample {
		calls++
		if targets[0] == "./..." {
			return sample{Milliseconds: 100, Valid: true, Passed: 2}
		}
		return sample{Milliseconds: 60, Valid: true, Passed: 1}
	}
	r := compare([]string{"x.go"}, []string{"x"}, run)
	if calls != 2 || r.SavedPercent == nil || *r.SavedPercent != 40 {
		t.Fatal(r)
	}
	r = compare(nil, []string{"./..."}, run)
	if calls != 3 || r.SavedPercent != nil || r.Selected != 2 {
		t.Fatal(r)
	}
	r = compare(nil, []string{"x"}, func(a []string) sample {
		if a[0] == "x" {
			return sample{Valid: true, Passed: 1}
		}
		return sample{Valid: true, Failed: []string{"y"}}
	})
	if !slices.Equal(r.Missed, []string{"y"}) || r.SavedPercent != nil {
		t.Fatal(r)
	}
}
