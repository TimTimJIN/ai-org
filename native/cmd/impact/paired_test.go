package main

import "testing"

func TestPairedFallback(t *testing.T) {
	for _, reverse := range []bool{true, false} {
		for _, mode := range []string{"ok", "cached", "missing", "mismatch", "failure", "zero"} {
			calls := 0
			r := pairedComparison(nil, []string{"./..."}, []string{module}, func(targets []string) sample {
				calls++
				if len(targets) != 1 || targets[0] != "./..." {
					t.Fatal(targets)
				}
				s := sample{Valid: true, Passed: 1, Milliseconds: 100, outcomes: map[string]string{module: "pass"}}
				if calls == 2 {
					s.Milliseconds = 200
					switch mode {
					case "cached":
						s.Cached = 1
					case "missing":
						s.outcomes = nil
					case "mismatch":
						s.tests = map[string]map[string]string{module: {"T": "skip"}}
					case "failure":
						s.Failed = []string{module}
					case "zero":
						s.Milliseconds = 0
					}
				}
				return s
			}, reverse)
			if calls != 2 || !r.FullFallback || r.FullFirst != reverse || (r.SavedPercent != nil) != (mode == "ok") {
				t.Fatal(mode, r)
			}
			want := 50.0
			if reverse {
				want = -100
			}
			if mode == "ok" && *r.SavedPercent != want {
				t.Fatal(r)
			}
		}
	}
}
