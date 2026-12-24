package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Give each probe its own synthetic root. Even the positive control must
// never depend on clearing another probe's stop or hold.
func checkWatchRoutes(dir, program, id, thread string, put func(string, string), invoke func(string, string, ...string) ([]byte, error)) int {
	const active = "status = \"ACTIVE\"\n"
	target := "target_thread_id = \"" + thread + "\""
	cases := []struct {
		name, gate, marker, config string
		watchAge, pulseAge         time.Duration
	}{
		{"unconfirmed", "case_blocked", "", active + target, 0, 0},
		{"active", "", "", active + target, 0, 0},
		{"paused", "paused", "", "status = \"PAUSED\"\n" + target, 0, 0},
		{"duplicate-status", "paused", "", active + active + target, 0, 0},
		{"wrong-thread", "wrong_thread", "", active + "target_thread_id = \"other\"", 0, 0},
		{"duplicate-thread", "wrong_thread", "", active + target + "\n" + target, 0, 0},
		{"stop", "stopped", "autopilot/STOP", active + target, 0, 0},
		{"relay", "stopped", "cases/" + id + "/relay/STOP", active + target, 0, 0},
		{"hold", "held", "autopilot/holds/" + id + ".json", active + target, 0, 0},
		{"local", "held", "state.hold", active + target, 0, 0},
		{"missing", "missing_automation", "", "", 0, 0},
		{"stale", "watch_notify", "", active + target, 10 * time.Minute, 0},
		{"future-watch", "invalid_clock_or_missing", "", active + target, -time.Hour, 0},
		{"future-worker", "invalid_clock_or_missing", "", active + target, 0, -time.Hour},
	}
	for _, tc := range cases {
		base := "watch-" + tc.name + "/"
		root := filepath.Join(dir, base)
		// Copy only the disposable case after the synthetic start/finish
		// pair has confirmed its direction. Resume alone leaves it blocked.
		if tc.gate == "case_blocked" {
			put(base+"cases/"+id+"/TASK.json", string(read(filepath.Join(dir, "cases", id, "TASK.json"))))
			prepareSyntheticCase(filepath.Join(root, "cases"), id)
		} else if err := os.CopyFS(filepath.Join(root, "cases", id), os.DirFS(filepath.Join(dir, "cases", id))); err != nil {
			panic(err)
		}
		if tc.config != "" {
			put(base+"cfg", tc.config)
		}
		if tc.marker != "" {
			put(base+tc.marker, "blocked")
		}
		now := time.Now()
		for ext, age := range map[string]time.Duration{"watch": tc.watchAge, "pulse": tc.pulseAge} {
			put(base+"state."+ext, "prior")
			at := now.Add(-age)
			if err := os.Chtimes(filepath.Join(root, "state."+ext), at, at); err != nil {
				panic(err)
			}
		}
		pulse := filepath.Join(root, "state.pulse")
		stamp := func() time.Time {
			info, err := os.Stat(pulse)
			if err != nil {
				panic(err)
			}
			return info.ModTime()
		}
		before := stamp()
		run := func(mode string) ([]byte, error) {
			return invoke(program, "", mode, root, filepath.Join(root, "state"), filepath.Join(root, "cfg"), id, thread)
		}
		want := tc.gate
		if want == "" {
			want = "healthy"
		}
		out, err := run("check")
		if err != nil || strings.TrimSpace(string(out)) != want || !stamp().Equal(before) || string(read(pulse)) != "prior" {
			panic(fmt.Sprintf("unexpected check: %s want %s got %q err %v", tc.name, want, out, err))
		}
		out, err = run("pulse")
		if len(out) != 0 {
			panic("unexpected pulse output: " + tc.name)
		}
		if tc.gate == "" {
			at, parseErr := time.Parse(time.RFC3339Nano, string(read(pulse)))
			if err != nil || parseErr != nil || at.Before(now) || at.After(time.Now()) {
				panic("valid pulse rejected")
			}
			continue
		}
		reason := "blocked: " + tc.gate
		if tc.watchAge != 0 || tc.pulseAge != 0 {
			reason = "watch stale or missing, or clock invalid"
		}
		exit, ok := err.(*exec.ExitError)
		if !ok || exit.ExitCode() != 1 || strings.TrimSpace(string(exit.Stderr)) != reason || !stamp().Equal(before) || string(read(pulse)) != "prior" {
			panic("invalid rejection: " + tc.name)
		}
		if tc.marker != "" && string(read(filepath.Join(root, tc.marker))) != "blocked" {
			panic("gate changed: " + tc.name)
		}
	}
	fmt.Println("Isolated watch scenarios passed", len(cases))
	return 2 * len(cases)
}
