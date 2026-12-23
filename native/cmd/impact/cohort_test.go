package main

import "testing"

func TestCohort(t *testing.T) {
	const leaf = module + "/leaf"
	pkgs := []pkg{{ImportPath: module}, {ImportPath: leaf, GoFiles: []string{"x.go", "y.go"}}, {ImportPath: module + "/other"}}
	changes := [][]string{{"leaf/x.go"}, {"missing.go"}, {"leaf/y.go"}, nil}
	calls := 0
	timed := func(targets []string) sample {
		calls++
		s := sample{Valid: true, Passed: 2, Milliseconds: 60, outcomes: map[string]string{module: "pass", leaf: "pass"}}
		if targets[0] == "./..." {
			s.Milliseconds = 100
			s.Passed++
			s.outcomes[module+"/other"] = "pass"
		}
		return s
	}
	c, ok := replay(pkgs, changes, timed)
	if !ok || calls != 2 || c.Fallbacks != 2 || c.Groups[0].Result.Changed != 2 || len(c.Groups) != 2 || *c.EstimatedSavedPercent != 20 {
		t.Fatal(c)
	}
	c, ok = replay(pkgs, [][]string{nil}, timed)
	if !ok || calls != 3 || *c.EstimatedSavedPercent != 0 {
		t.Fatal(c)
	}
	for _, mode := range []string{"cached", "missing", "changed", "slow", "invalid"} {
		c, ok = replay(pkgs, changes, func(targets []string) sample {
			s := timed(targets)
			if targets[0] == "./..." {
				switch mode {
				case "cached":
					s.Cached++
				case "missing":
					delete(s.outcomes, module+"/other")
				case "invalid":
					s.Valid = false
				}
			} else {
				switch mode {
				case "changed":
					s.tests = map[string]map[string]string{leaf: {"case": "skip"}}
				case "slow":
					s.Milliseconds = 150
				}
			}
			return s
		})
		if mode == "slow" {
			if !ok || *c.EstimatedSavedPercent != -25 {
				t.Fatal(c)
			}
			continue
		}
		if ok || c.EstimatedSavedPercent != nil {
			t.Fatal(mode, c)
		}
	}
	if _, ok = replay(pkgs, nil, timed); ok {
		t.Fatal("empty history")
	}
}
