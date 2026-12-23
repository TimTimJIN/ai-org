package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// Only native-module paths are relevant here. Required repository-wide checks
// are run separately and cannot be disabled by this command.
func changedFiles() []string {
	var files []string
	for _, args := range [][]string{{"diff", "--relative", "--no-renames", "--name-only", "-z", "HEAD", "--", "."}, {"ls-files", "--others", "--exclude-standard", "-z", "--", "."}} {
		b, e := exec.Command("git", args...).Output()
		if e != nil {
			return nil
		}
		for _, f := range bytes.Split(b, []byte{0}) {
			if len(f) > 0 {
				files = append(files, string(f))
			}
		}
	}
	slices.Sort(files)
	return files
}

type sample struct {
	outcomes                map[string]string
	tests                   map[string]map[string]string
	Milliseconds            int64
	Passed, Cached, Skipped int
	Failed                  []string
	Valid                   bool
}
type comparison struct {
	FullFirst                bool
	Inconsistent             []string
	Changed, Selected        int
	FullFallback             bool
	SelectedFresh, FullFresh sample
	Missed                   []string
	SavedPercent             *float64
}

// Keep individual results in memory only. Package-level success can hide
// skipped or missing tests in one of the two runs.
func (s *sample) observe(pkg, test, action string) bool {
	if pkg == "" {
		return false
	}
	group := s.tests[pkg]
	switch action {
	case "run":
		if group == nil {
			group = map[string]string{}
			s.tests[pkg] = group
		}
		if group[test] != "" {
			return false
		}
		group[test] = action
	case "pass", "skip", "fail":
		if group[test] != "run" {
			return false
		}
		group[test] = action
	}
	return true
}

func parseResults(raw []byte, ok bool) sample {
	r := sample{outcomes: map[string]string{}, tests: map[string]map[string]string{}}
	done := map[string]bool{}
	cache := map[string]bool{}
	for _, line := range bytes.Split(raw, []byte{'\n'}) {
		if len(line) == 0 {
			continue
		}
		var v struct{ Action, Test, Package, Output string }
		if json.Unmarshal(line, &v) != nil {
			return sample{}
		}
		if v.Test != "" {
			if done[v.Package] || !r.observe(v.Package, v.Test, v.Action) {
				return sample{}
			}
			continue
		}
		if v.Action == "output" && strings.HasSuffix(strings.TrimSpace(v.Output), "(cached)") && strings.HasPrefix(v.Output, "ok  ") {
			cache[v.Package] = true
		}
		if v.Action != "pass" && v.Action != "skip" && v.Action != "fail" {
			continue
		}
		if v.Package == "" || done[v.Package] {
			return sample{}
		}
		done[v.Package] = true
		r.outcomes[v.Package] = v.Action
		switch v.Action {
		case "pass":
			r.Passed++
			if cache[v.Package] {
				r.Cached++
			}
		case "skip":
			r.Skipped++
		case "fail":
			r.Failed = append(r.Failed, v.Package)
		}
	}
	for name, group := range r.tests {
		for _, action := range group {
			if action == "run" || action == "fail" && r.outcomes[name] != "fail" {
				return sample{}
			}
		}
		if !done[name] {
			return sample{}
		}
	}
	r.Valid = len(done) > 0 && ok == (len(r.Failed) == 0)
	return r
}
func timed(targets []string) sample {
	return timeTests(targets, false)
}
func timeTests(targets []string, allowCache bool) sample {
	args := []string{"test", "-json", "-timeout=5m"}
	if !allowCache {
		args = append(args, "-count=1")
	}
	start := time.Now()
	raw, err := exec.Command("go", append(args, targets...)...).Output()
	elapsed := time.Since(start).Milliseconds()
	r := parseResults(raw, err == nil)
	r.Milliseconds = elapsed
	return r
}
func (s sample) covers(expected []string) bool {
	if len(expected) == 0 || len(expected) != len(s.outcomes) {
		return false
	}
	seen := map[string]bool{}
	for _, name := range expected {
		if seen[name] || s.outcomes[name] == "" {
			return false
		}
		seen[name] = true
	}
	return true
}
func compare(files, targets, all []string, run func([]string) sample) comparison {
	return orderedComparison(files, targets, all, run, false)
}
func orderedComparison(files, targets, all []string, run func([]string) sample, reverse bool) comparison {
	r := comparison{FullFirst: reverse, Changed: len(files), Selected: len(targets), FullFallback: slices.Contains(targets, "./...")}
	if reverse {
		r.FullFresh = run([]string{"./..."})
	}
	if !r.FullFallback {
		r.SelectedFresh = run(targets)
		r.SelectedFresh.Valid = r.SelectedFresh.Valid && r.SelectedFresh.covers(targets)
	}
	if !reverse {
		r.FullFresh = run([]string{"./..."})
	}
	if len(all) > 0 {
		r.FullFresh.Valid = r.FullFresh.Valid && r.FullFresh.covers(all)
	}
	if r.FullFallback {
		r.SelectedFresh = r.FullFresh
		r.Selected = r.FullFresh.Passed + r.FullFresh.Skipped + len(r.FullFresh.Failed)
	}
	for name, action := range r.SelectedFresh.outcomes {
		if other, ok := r.FullFresh.outcomes[name]; !ok {
			r.FullFresh.Valid = false
		} else if action != other || !maps.Equal(r.SelectedFresh.tests[name], r.FullFresh.tests[name]) {
			r.Inconsistent = append(r.Inconsistent, name)
		}
	}
	slices.Sort(r.Inconsistent)
	for _, name := range r.FullFresh.Failed {
		if !slices.Contains(targets, name) && !r.FullFallback {
			r.Missed = append(r.Missed, name)
		}
	}
	a, b := r.SelectedFresh, r.FullFresh
	if !r.FullFallback && len(r.Inconsistent) == 0 && a.Valid && b.Valid && a.Passed+a.Skipped == len(targets) && len(a.Failed)+len(b.Failed)+a.Cached+b.Cached == 0 && a.Milliseconds > 0 && b.Milliseconds > 0 {
		v := 100 * (1 - float64(a.Milliseconds)/float64(b.Milliseconds))
		r.SavedPercent = &v
	}
	return r
}

// In paired measurements even a fallback needs two independent full runs.
// Use the expanded package list for result validation only.
func pairedComparison(files, targets, all []string, run func([]string) sample, reverse bool) comparison {
	if !slices.Contains(targets, "./...") {
		return orderedComparison(files, targets, all, run, reverse)
	}
	r := orderedComparison(files, all, all, func([]string) sample {
		return run([]string{"./..."})
	}, reverse)
	r.FullFallback = true
	return r
}

func printComparison(files, targets []string, pkgs []pkg, reverse, paired bool) {
	var all []string
	for _, p := range pkgs {
		all = append(all, p.ImportPath)
	}
	compareRuns := orderedComparison
	if paired {
		if len(all) == 0 {
			fmt.Fprintln(os.Stderr, "cannot validate paired results without a package list")
			os.Exit(1)
		}
		compareRuns = pairedComparison
	}
	r := compareRuns(files, targets, all, timed, reverse)
	if err := json.NewEncoder(os.Stdout).Encode(r); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if !r.SelectedFresh.Valid || !r.FullFresh.Valid || len(r.SelectedFresh.Failed)+len(r.FullFresh.Failed) != 0 || ((paired || !r.FullFallback) && r.SavedPercent == nil) {
		os.Exit(1)
	}
}
