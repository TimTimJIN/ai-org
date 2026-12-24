package main

import (
	"testing"
	"time"
)

func TestParallelPartitions(t *testing.T) {
	for _, mode := range []string{"hit", "miss", "failed", "cached-required", "invalid", "missing"} {
		ready := make(chan struct{})
		started := make(chan struct{})
		run := func(names []string, allow bool) sample {
			name := names[0]
			if (name == reusable) != allow {
				t.Error("wrong cache policy")
			}
			if allow {
				close(ready)
				select {
				case <-started:
				case <-time.After(3 * time.Second):
					t.Error("no fresh run")
				}
			} else {
				close(started)
				select {
				case <-ready:
				case <-time.After(3 * time.Second):
					t.Error("not concurrent")
				}
			}
			s := sample{Valid: true, Passed: 1, Milliseconds: 9999999, outcomes: map[string]string{name: "pass"}, tests: map[string]map[string]string{name: {"T": "pass"}}}
			if !allow {
				if mode == "cached-required" {
					s.Cached = 1
				}
				return s
			}
			switch mode {
			case "hit":
				s.Cached = 1
			case "failed":
				s.Passed = 0
				s.Failed = []string{name}
				s.outcomes[name] = "fail"
				s.tests[name]["T"] = "fail"
			case "invalid":
				s.Valid = false
			case "missing":
				s.outcomes = nil
			}
			return s
		}
		s := runPartitions([]string{module}, []string{reusable}, run)
		if s.Valid != (mode == "hit" || mode == "miss" || mode == "failed") {
			t.Fatal(mode, s)
		}
		if s.Valid && (s.Milliseconds >= 9999999 || !s.covers([]string{module, reusable}) || (s.Cached == 1) != (mode == "hit") || (len(s.Failed) == 1) != (mode == "failed") || s.tests[reusable]["T"] != s.outcomes[reusable]) {
			t.Fatal(mode, s)
		}
	}
}
