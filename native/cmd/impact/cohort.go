package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

type group struct {
	Changes int
	Targets []string
	Result  comparison
}
type cohort struct {
	Changes, Fallbacks    int
	Groups                []group
	EstimatedSavedPercent *float64
}

// Replay path sets on a single checkout. Each distinct selection is timed
// once against a shared fresh full run. The weighted result is an estimate,
// not historical runtime or a replacement for mandatory full verification.
func replay(pkgs []pkg, changes [][]string, run func([]string) sample) (cohort, bool) {
	var c cohort
	if len(pkgs) == 0 || len(changes) == 0 {
		return c, false
	}
	var all []string
	for _, p := range pkgs {
		all = append(all, p.ImportPath)
	}
	c.Changes = len(changes)
	indexes := map[string]int{}
	for _, files := range changes {
		targets := selectTests(pkgs, files)
		key := strings.Join(targets, "\x00")
		i, ok := indexes[key]
		if !ok {
			i = len(c.Groups)
			indexes[key] = i
			c.Groups = append(c.Groups, group{Targets: targets})
		}
		c.Groups[i].Changes++
		c.Groups[i].Result.Changed += len(files)
	}
	full := run([]string{"./..."})
	if !full.Valid || !full.covers(all) || full.Cached != 0 || len(full.Failed) != 0 || full.Milliseconds <= 0 {
		return c, false
	}
	shared := func(targets []string) sample {
		if targets[0] == "./..." {
			return full
		}
		return run(targets)
	}
	var saved float64
	for i := range c.Groups {
		g := &c.Groups[i]
		// Count changed paths across the group, including repeated paths.
		paths := g.Result.Changed
		g.Result = orderedComparison(nil, g.Targets, all, shared, true)
		g.Result.Changed = paths
		if g.Result.FullFallback {
			c.Fallbacks += g.Changes
			continue
		}
		if g.Result.SavedPercent == nil {
			return c, false
		}
		saved += float64(g.Changes) * *g.Result.SavedPercent
	}
	saved /= float64(c.Changes)
	c.EstimatedSavedPercent = &saved
	return c, true
}

func printCohort(pkgs []pkg) bool {
	var changes [][]string
	raw, err := io.ReadAll(os.Stdin)
	if err != nil || json.Unmarshal(raw, &changes) != nil {
		fmt.Fprintln(os.Stderr, "expected JSON array of module-relative path sets")
		return false
	}
	c, ok := replay(pkgs, changes, timed)
	return json.NewEncoder(os.Stdout).Encode(c) == nil && ok
}
