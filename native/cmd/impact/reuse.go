package main

import (
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Only the pure impact suite opts into bounded Go result reuse. In particular
// the root filesystem checks, real tools, OS and integration suites stay fresh.
const reusable = module + "/cmd/impact"
const windowKey = "AI_ORG_IMPACT_WINDOW"

func cacheWindow(now time.Time) string {
	return strconv.FormatInt(now.Unix()/900, 10)
}

// A user-supplied test filter can exclude the window probe. In that case
// do not rely on a previously cached success.
func cacheEligible(flags string, err error) bool {
	return err == nil && strings.TrimSpace(flags) == ""
}

func testCommand(args []string) *exec.Cmd {
	cmd := exec.Command("go", args...)
	// TestCacheWindow records this input in the Go test cache dependency log.
	// The normal Go build and test dependency checks still apply.
	if slices.Contains(args, reusable) && !slices.Contains(args, "-count=1") {
		flags, err := exec.Command("go", "env", "GOFLAGS").Output()
		if !cacheEligible(string(flags), err) {
			cmd.Args = append([]string{cmd.Args[0], "test", "-count=1"}, args[1:]...)
		} else {
			cmd.Env = append(cmd.Environ(), windowKey+"="+cacheWindow(time.Now()))
		}
	}
	return cmd
}

func partitions(targets []string) (fresh, cached []string) {
	for _, name := range targets {
		if name == reusable {
			cached = append(cached, name)
		} else {
			fresh = append(fresh, name)
		}
	}
	return
}

// Measure the entire second pass, including all mandatory fresh packages.
func timedReuse(targets []string, allow bool) sample {
	fresh, cached := partitions(targets)
	if !allow || len(cached) == 0 {
		return timed(targets)
	}
	if len(fresh) == 0 {
		return timeTests(cached, true)
	}
	return runPartitions(fresh, cached, timeTests)
}

func runPartitions(fresh, cached []string, run func([]string, bool) sample) sample {
	start := time.Now()
	done := make(chan sample, 1)
	go func() { done <- run(cached, true) }()
	a := run(fresh, false)
	b := <-done
	elapsed := time.Since(start).Milliseconds()
	if !a.Valid || !a.covers(fresh) || a.Cached != 0 {
		return sample{}
	}
	if !b.Valid || !b.covers(cached) {
		return sample{}
	}
	a.outcomes[reusable] = b.outcomes[reusable]
	a.tests[reusable] = b.tests[reusable]
	a.Cached = b.Cached
	a.Passed += b.Passed
	a.Skipped += b.Skipped
	a.Failed = append(a.Failed, b.Failed...)
	a.Milliseconds = elapsed
	return a
}
