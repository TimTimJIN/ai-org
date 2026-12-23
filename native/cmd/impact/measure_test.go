package main

import (
	"slices"
	"strings"
	"testing"
)

func TestResults(t *testing.T) {
	r := parseResults([]byte(`{"Action":"output","Package":"x","Output":"ok  x (cached)"}
{"Action":"run","Test":"x","Package":"x"}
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
			return sample{Milliseconds: 100, Valid: true, Passed: 2, outcomes: map[string]string{"x": "pass", "y": "pass"}}
		}
		return sample{Milliseconds: 60, Valid: true, Passed: 1, outcomes: map[string]string{"x": "pass"}}
	}
	all := []string{"x", "y"}
	r := compare([]string{"x.go"}, []string{"x"}, all, run)
	if calls != 2 || r.SavedPercent == nil || *r.SavedPercent != 40 {
		t.Fatal(r)
	}
	r = compare(nil, []string{"./..."}, all, run)
	if calls != 3 || r.SavedPercent != nil || r.Selected != 2 {
		t.Fatal(r)
	}
	r = compare(nil, []string{"x"}, all, func(a []string) sample {
		if a[0] == "x" {
			return sample{Valid: true, Passed: 1, outcomes: map[string]string{"x": "pass"}}
		}
		return sample{Valid: true, Failed: []string{"x", "y"}, outcomes: map[string]string{"x": "fail", "y": "fail"}}
	})
	if !slices.Equal(r.Missed, []string{"y"}) || !slices.Equal(r.Inconsistent, []string{"x"}) || r.SavedPercent != nil {
		t.Fatal(r)
	}
	r = compare(nil, []string{"z"}, all, run)
	if r.SelectedFresh.Valid || r.SavedPercent != nil {
		t.Fatal(r)
	}
	r = compare(nil, []string{"x"}, []string{"x", "z"}, run)
	if r.FullFresh.Valid || r.SavedPercent != nil {
		t.Fatal(r)
	}
}

func TestReverseOrder(t *testing.T) {
	var calls []string
	run := func(targets []string) sample {
		calls = append(calls, targets[0])
		return sample{Valid: true, Passed: 1, Milliseconds: 1, outcomes: map[string]string{"x": "pass"}}
	}
	for _, tc := range []struct {
		target string
		want   []string
	}{
		{"x", []string{"./...", "x"}}, {"./...", []string{"./..."}},
	} {
		calls = nil
		r := orderedComparison(nil, []string{tc.target}, []string{"x"}, run, true)
		if !r.FullFirst || !slices.Equal(calls, tc.want) || (r.SavedPercent == nil) != r.FullFallback {
			t.Fatal(r, calls)
		}
	}
}

func TestHiddenSkip(t *testing.T) {
	test := `{"Action":"run","Test":"subcase","Package":"x"}
{"Action":"pass","Test":"subcase","Package":"x"}
`
	skip := `{"Action":"run","Test":"subcase","Package":"x"}
{"Action":"skip","Test":"subcase","Package":"x"}
`
	pkg := `{"Action":"pass","Package":"x"}
`
	for _, v := range []string{test, test + test + pkg, pkg + test,
		strings.SplitAfterN(test, "\n", 2)[0] + pkg, strings.SplitAfterN(test, "\n", 2)[1] + pkg,
		strings.Replace(test, "pass", "fail", 1) + pkg} {
		if parseResults([]byte(v), true).Valid {
			t.Fatal("incomplete or duplicate result")
		}
	}
	for _, other := range []string{test, skip, ""} {
		r := compare(nil, []string{"x"}, []string{"x"}, func(args []string) sample {
			raw := test
			if args[0] == "./..." {
				raw = other
			}
			s := parseResults([]byte(raw+pkg), true)
			s.Milliseconds = 10
			return s
		})
		if (r.SavedPercent != nil) != (other == test) || (len(r.Inconsistent) > 0) != (other != test) {
			t.Fatal(r)
		}
	}
}
