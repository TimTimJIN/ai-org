package main

import (
	"bytes"
	"encoding/json"
	"fmt"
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
	Milliseconds            int64
	Passed, Cached, Skipped int
	Failed                  []string
	Valid                   bool
}
type comparison struct {
	Changed, Selected        int
	FullFallback             bool
	SelectedFresh, FullFresh sample
	Missed                   []string
	SavedPercent             *float64
}

func parseResults(raw []byte, ok bool) sample {
	var r sample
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
	r.Valid = len(done) > 0 && ok == (len(r.Failed) == 0)
	return r
}
func timed(targets []string) sample {
	start := time.Now()
	raw, err := exec.Command("go", append([]string{"test", "-json", "-count=1", "-timeout=5m"}, targets...)...).Output()
	elapsed := time.Since(start).Milliseconds()
	r := parseResults(raw, err == nil)
	r.Milliseconds = elapsed
	return r
}
func compare(files, targets []string, run func([]string) sample) comparison {
	r := comparison{Changed: len(files), Selected: len(targets), FullFallback: slices.Contains(targets, "./...")}
	if !r.FullFallback {
		r.SelectedFresh = run(targets)
	}
	r.FullFresh = run([]string{"./..."})
	if r.FullFallback {
		r.SelectedFresh = r.FullFresh
		r.Selected = r.FullFresh.Passed + r.FullFresh.Skipped + len(r.FullFresh.Failed)
	}
	for _, name := range r.FullFresh.Failed {
		if !slices.Contains(r.SelectedFresh.Failed, name) {
			r.Missed = append(r.Missed, name)
		}
	}
	a, b := r.SelectedFresh, r.FullFresh
	if !r.FullFallback && a.Valid && b.Valid && a.Passed+a.Skipped == len(targets) && len(a.Failed)+len(b.Failed)+a.Cached+b.Cached == 0 && b.Milliseconds > 0 {
		v := 100 * (1 - float64(a.Milliseconds)/float64(b.Milliseconds))
		r.SavedPercent = &v
	}
	return r
}
func printComparison(files, targets []string) {
	r := compare(files, targets, timed)
	if err := json.NewEncoder(os.Stdout).Encode(r); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if !r.SelectedFresh.Valid || !r.FullFresh.Valid || len(r.SelectedFresh.Failed)+len(r.FullFresh.Failed) != 0 || (!r.FullFallback && r.SavedPercent == nil) {
		os.Exit(1)
	}
}
