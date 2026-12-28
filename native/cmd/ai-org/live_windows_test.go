package main

import (
	"ai-org/native/extensions/autopilot"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestScheduledHoldReadback(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	check(t, err)
	defer root.Close()
	check(t, root.Mkdir("holds", 0700))
	id := "case-" + strings.Repeat("a", 32)
	for _, row := range []string{"", "{", `{"case":"a","run_id":"older","kind":"blocked"}`,
		`{"case":"b","run_id":"now","kind":"blocked"}`, `{"case":"a","run_id":"now","kind":"timeout"}`,
		`{"case":"a","run_id":"now","kind":"blocked"}`} {
		if row != "" {
			putFile(t, filepath.Join(dir, "holds", id+".json"), strings.ReplaceAll(row, `"a"`, `"`+id+`"`))
		}
		if (autopilot.ConfirmScheduledHold(root, id, "now") == nil) != (row == `{"case":"a","run_id":"now","kind":"blocked"}`) {
			t.Fatal(row)
		}
	}
}

func TestRunTurnsFailures(t *testing.T) {
	for _, phase := range []string{"hold", "ownership", "end", "cleanup", "log", "cancel", "none", "stop", "budget", "held"} {
		t.Run(phase, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			fault := errors.New(phase)
			calls, logs := 0, 0
			next := func(done ...string) (autopilot.Decision, error) {
				calls++
				if calls > 3 || len(done) != calls-1 {
					t.Fatalf("unexpected selection %d: %v", calls, done)
				}
				d := autopilot.Decision{Action: "ran", Case: strconv.Itoa(calls), Why: "blocked"}
				if calls <= 2 {
					return d, errors.Join(errRelayHeld, nil)
				}
				if !slices.Equal(done, []string{"1", "2"}) {
					t.Fatal(done)
				}
				switch phase {
				case "cancel":
					cancel()
					return d, errRelayHeld
				case "none", "stop", "budget", "held":
					return autopilot.Decision{Action: "none", Why: phase}, nil
				case "ownership", "cleanup":
					return d, fault
				case "log":
					return d, errRelayHeld
				}
				return d, errors.Join(errors.Join(errRelayHeld, fault), nil)
			}
			err := runTurns(ctx, next, func(d autopilot.Decision, e error) error {
				logs++
				if errors.Is(e, fault) && (d.Case != "3" || d.Why != "hold_failed") {
					t.Fatal("failure not attributed to case 3", d)
				}
				if phase == "log" && logs == 3 {
					return fault
				}
				return nil
			})
			injected := slices.Contains([]string{"hold", "ownership", "end", "cleanup", "log"}, phase)
			if err == nil || calls != 3 || logs < 2 || errors.Is(err, fault) != injected || strings.Count(err.Error(), errRelayHeld.Error()) < 2 {
				t.Fatal(calls, logs, err)
			}
		})
	}
}

func TestOnlyRelayHeld(t *testing.T) {
	held := errors.Join(errors.Join(errRelayHeld, nil), nil)
	if !onlyRelayHeld(held) {
		t.Fatal("clean hold lost")
	}
	for _, err := range []error{nil, errors.New(errRelayHeld.Error()), errors.Join(held, os.ErrPermission),
		errors.Join(errors.Join(os.ErrClosed, held)), errors.Join(held, held)} {
		if onlyRelayHeld(err) {
			t.Fatalf("unsafe continuation after %v", err)
		}
	}
}

// The command the scheduler runs, with stand-ins for both AIs.
func TestTickLog(t *testing.T) {
	if apart(t) {
		return
	}
	id, _, cases, folder := scheduledFixture(t)
	relayFixture(t, id, cases, folder)
	last := func() (row struct {
		Action, Why, Case, Error string
		Skipped                  []string
	}) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(folder, "tick.log"))
		check(t, err)
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		check(t, json.Unmarshal([]byte(lines[len(lines)-1]), &row))
		return
	}
	relays := func() int {
		logs, _ := filepath.Glob(filepath.Join(cases, id, "relay", "*", "events.jsonl"))
		return len(logs)
	}
	tick := func() error { return run([]string{"autopilot", "tick", "--log"}, io.Discard) }

	putFile(t, filepath.Join(folder, "STOP"), "")
	if err := tick(); err != nil || last().Action != "none" || last().Why != "stop" || relays() != 0 {
		t.Fatal(err, last())
	}
	check(t, os.Remove(filepath.Join(folder, "STOP")))
	hold := filepath.Join(folder, "holds", id+".json")
	putFile(t, hold, "{}")
	if err := tick(); err != nil || last().Action != "none" || len(last().Skipped) != 1 || relays() != 0 {
		t.Fatal(err, last())
	}
	check(t, os.Remove(hold))
	t.Setenv("AI_ORG_AUTOPILOT_RUN", "20261226-000000-aaaa")
	if tick() == nil || relays() != 0 {
		t.Fatal("nested")
	}
	check(t, os.Unsetenv("AI_ORG_AUTOPILOT_RUN"))
	if err := tick(); err != nil || last().Action != "ran" || last().Why != "done" || last().Case != id || relays() != 1 {
		t.Fatal(err, last())
	}
	if _, err := os.Stat(filepath.Join(folder, "LOCK")); err == nil {
		t.Fatal("LOCK left")
	}
	putFile(t, filepath.Join(folder, "schedule.json"), "broken")
	if err := tick(); err == nil || last().Action != "error" || last().Error == "" || relays() != 1 {
		t.Fatal(err, last())
	}
}

// One start works through the schedule, each case once, whether or not a case
// gets blocked, and leaves the rest to a stop.
func TestTickLogContinues(t *testing.T) {
	together(t)
	for _, held := range []bool{false, true} {
		t.Run(strconv.FormatBool(held), func(t *testing.T) {
			if apart(t) {
				return
			}
			id, other, cases, folder := scheduledFixture(t)
			dir, _, _ := relayFixture(t, id, cases, folder)
			first, second := projectOf(t, folder), t.TempDir()
			putFile(t, filepath.Join(second, ".ai-org.json"), `{"case":"`+other+`","status_files":[],"check":["git","rev-parse","--verify","HEAD"]}`)
			for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-q", "-m", "x"}} {
				if out, err := exec.Command("git", append([]string{"-C", second, "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + filepath.Join(second, "no-hooks")}, args...)...).CombinedOutput(); err != nil {
					t.Fatal(err, string(out))
				}
			}
			putFile(t, filepath.Join(cases, other, "ROLES.json"), `{"case_id":"`+other+`","plan":"claude-implements","implementer":"Claude Code","reviewer":"Codex","alternate":true,"schema_version":1}`)
			b, _ := json.Marshal(map[string]any{"entries": []any{map[string]any{"case": id, "project": first}, map[string]any{"case": other, "project": second}}})
			putFile(t, filepath.Join(folder, "schedule.json"), string(b))
			if held {
				putFile(t, filepath.Join(dir, "blocked"), id)
			}
			err := run([]string{"autopilot", "tick", "--log"}, io.Discard)
			if (err != nil) != held {
				t.Fatal(err)
			}
			raw, e := os.ReadFile(filepath.Join(folder, "tick.log"))
			check(t, e)
			want := []string{id + " done", other + " done"}
			if held {
				want[0] = id + " blocked"
			}
			got := []string{}
			for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
				var row struct{ Action, Why, Case string }
				check(t, json.Unmarshal([]byte(line), &row))
				if row.Action != "ran" {
					t.Fatal(line)
				}
				got = append(got, row.Case+" "+row.Why)
			}
			if !slices.Equal(got, want) {
				t.Fatal(got, string(raw))
			}
			if _, err := os.Stat(filepath.Join(folder, "holds", id+".json")); (err == nil) != held {
				t.Fatal("hold", err)
			}
		})
	}
}

// Nothing but the process holding the reservation starts a relay, even one that
// copies its environment and arguments.
func TestRelayRunRefused(t *testing.T) {
	id, other, cases, folder := scheduledFixture(t)
	const name = "20261226-000000-aaaa"
	exe, err := os.Executable()
	check(t, err)
	t.Setenv("AI_ORG_TEST_AI", t.TempDir())
	t.Setenv("AI_ORG_CONFIG", "")
	t.Setenv("AI_ORG_RELAY_CLAUDE", exe)
	t.Setenv("AI_ORG_RELAY_CODEX", exe)
	result := filepath.Join(folder, "results", name+".json")
	check(t, os.MkdirAll(filepath.Dir(result), 0700))
	const reserved, wrong = "予約からだけ", "予約と違います"
	for _, x := range []struct {
		env, lock, id, result, want string
		pid                         int
	}{
		{name, "", id, result, reserved, 0},
		{"", name, id, result, reserved, os.Getpid()},
		{name, "20261226-000000-bbbb", id, result, reserved, os.Getpid()},
		{name, name, id, result, reserved, os.Getppid()},
		{name, name, other, result, wrong, os.Getpid()},
		{name, name, id, result + "x", wrong, os.Getpid()},
		{name, name, id, result, "引数が不正", os.Getpid()}, // Accepted, and then without a task.
	} {
		lock := filepath.Join(folder, "LOCK")
		os.Remove(lock)
		if x.lock != "" {
			putFile(t, lock, `{"run_id":"`+x.lock+`","pid":`+strconv.Itoa(x.pid)+`,"case":"`+id+`"}`)
		}
		c := exec.Command(exe, "relay", "run", "--case", x.id, "--project", cases, "--result-file", x.result)
		c.Env = append(os.Environ(), "AI_ORG_AUTOPILOT_RUN="+x.env)
		if out, err := c.CombinedOutput(); err == nil || !strings.Contains(string(out), x.want) {
			t.Error(x, err, string(out))
		}
	}
}
