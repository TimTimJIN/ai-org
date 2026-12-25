package main

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestStaleChild is the scheduler process that TestRecoverKilled kills.
func TestStaleChild(t *testing.T) {
	id := os.Getenv("AI_ORG_TEST_STALE")
	if id == "" {
		t.Skip("child process only")
	}
	data := os.Getenv("AI_ORG_DATA")
	r, e := os.OpenRoot(filepath.Join(data, "autopilot"))
	check(t, e)
	e = stageReserved(context.Background(), r, filepath.Join(data, "cases"), func(string, string, int) bool { return true }, func(context.Context, string, string, int) error {
		fmt.Println("child-ready")
		select {}
	})
	t.Fatal("returned", e)
}

// scheduledFixture is one scheduled case with a bound, committed project.
func scheduledFixture(t *testing.T) (id, other, cases, folder string) {
	t.Helper()
	// A run is not started once the day of its reservation is over.
	now := time.Now()
	if left := time.Until(time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())); left < 30*time.Second {
		time.Sleep(left)
	}
	id, other = setup(t)
	t.Setenv("USERPROFILE", t.TempDir()) // Never the real saved token.
	data, project := os.Getenv("AI_ORG_DATA"), t.TempDir()
	cases, folder = filepath.Join(data, "cases"), filepath.Join(data, "autopilot")
	putFile(t, filepath.Join(project, ".ai-org.json"), `{"case":"`+id+`"}`)
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-q", "-m", "x"}} {
		check(t, exec.Command("git", append([]string{"-C", project, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + filepath.Join(project, "no-hooks")}, args...)...).Run())
	}
	putFile(t, filepath.Join(folder, "limits.json"), `{"windows":[{"start":"00:00","end":"12:00","mode":"watch"},{"start":"12:00","end":"00:00","mode":"watch"}]}`)
	b, _ := json.Marshal(map[string]any{"entries": []any{map[string]any{"case": id, "project": project}}})
	putFile(t, filepath.Join(folder, "schedule.json"), string(b))
	return
}

func putFile(t *testing.T, path, text string) {
	t.Helper()
	check(t, os.MkdirAll(filepath.Dir(path), 0700))
	check(t, os.WriteFile(path, []byte(text), 0600))
}

func TestRecoverKilled(t *testing.T) {
	id, other, cases, folder := scheduledFixture(t)

	child := exec.Command(os.Args[0], "-test.run=^TestStaleChild$", "-test.v")
	child.Env = append(os.Environ(), "AI_ORG_TEST_STALE="+id)
	pipe, e := child.StdoutPipe()
	check(t, e)
	check(t, child.Start())
	defer child.Process.Kill()
	lines, seen := bufio.NewScanner(pipe), false
	for !seen && lines.Scan() {
		seen = strings.Contains(lines.Text(), "child-ready")
	}
	if !seen {
		t.Fatal("child never started")
	}
	r, e := os.OpenRoot(folder)
	check(t, e)
	defer r.Close()
	exists := func(path string) bool { _, e := os.Stat(path); return e == nil }
	lock, hold := filepath.Join(folder, "LOCK"), filepath.Join(folder, "holds", id+".json")
	if action, e := recoverStale(r, cases); action != "wait" || e != nil || !exists(lock) || exists(hold) {
		t.Fatal("touched a live run", action, e)
	}
	check(t, child.Process.Kill())
	_ = child.Wait()

	// The relay of this run left its mark and claim. Another case has its own.
	raw, e := os.ReadFile(lock)
	check(t, e)
	var l struct {
		Run string `json:"run_id"`
	}
	check(t, json.Unmarshal(raw, &l))
	putFile(t, filepath.Join(folder, "results", l.Run+".json"), `{"outcome":"started","run_id":"relay9"}`)
	mark := filepath.Join(cases, id, "relay", "RUNNING")
	putFile(t, mark, `{"run":"relay9","pid":`+fmt.Sprint(child.Process.Pid)+`,"at":"2020-01-01T00:00:00"}`)
	owner := func(id string) string {
		store, e := casestore.Open(cases, id)
		check(t, e)
		defer store.Close()
		o, e := editing.New(store).InspectOwner()
		check(t, e)
		if o == nil {
			return ""
		}
		return o.Agent
	}
	command(t, "start", id, "--agent", "Codex relay relay9")
	command(t, "start", other, "--agent", "Codex relay relay9")

	action, e := recoverStale(r, cases)
	if action != "recover" || e != nil || exists(lock) || exists(mark) || !exists(hold) || owner(id) != "" || owner(other) == "" {
		t.Fatal(action, e, owner(id), owner(other))
	}
	names, _ := filepath.Glob(filepath.Join(folder, "runs", "*.jsonl"))
	if len(names) != 1 {
		t.Fatal(names)
	}
	daily, e := os.ReadFile(names[0])
	check(t, e)
	mirror, e := os.ReadFile(filepath.Join(cases, id, "autopilot.jsonl"))
	check(t, e)
	if string(daily) != string(mirror) || strings.Count(string(daily), "\n") != 2 || !strings.Contains(string(daily), `"kind":"crash"`) {
		t.Fatal(string(daily))
	}
	if d, _, e := selectCandidate(r, cases); e != nil || d.Action != "none" || d.Why == "lock" {
		t.Fatal("not held", d, e)
	}
	// After the operator releases the hold the schedule works again.
	check(t, autopilotCommand([]string{"release-hold", "--case", id}, &strings.Builder{}))
	if d, _, e := selectCandidate(r, cases); e != nil || d.Action != "would_run" || d.Case != id {
		t.Fatal(d, e)
	}
}

func TestTidyRelayKeepsOthers(t *testing.T) {
	id, _ := setup(t)
	cases := filepath.Join(os.Getenv("AI_ORG_DATA"), "cases")
	mark := filepath.Join(cases, id, "relay", "RUNNING")
	check(t, os.MkdirAll(filepath.Dir(mark), 0700))
	check(t, os.WriteFile(mark, []byte(`{"run":"other"}`), 0600))
	command(t, "start", id, "--agent", "Claude Code relay relay90")
	for _, run := range []string{"", "relay9", "0"} {
		notes, e := tidyRelay(cases, id, run)
		_, stat := os.Stat(mark)
		if e != nil || len(notes) != 0 || stat != nil {
			t.Fatal(run, notes, e, stat)
		}
	}
}

func TestSimulateTick(t *testing.T) {
	id, _, cases, folder := scheduledFixture(t)
	r, e := os.OpenRoot(folder)
	check(t, e)
	defer r.Close()
	ctx, runs, allow, result := context.Background(), 0, true, error(nil)
	turn := func(ok bool, action, why string, ran int) {
		t.Helper()
		before := runs
		d, e := simulateTick(ctx, r, cases, func(string, string, int) bool { return allow }, func(_ context.Context, got, _ string, _ int) error {
			if got != id {
				t.Error("wrong case", got)
			}
			runs++
			return result
		})
		if (e == nil) != ok || d.Action != action || d.Why != why || runs-before != ran {
			t.Fatal(d, e, runs-before)
		}
	}
	lock, stop, hold := filepath.Join(folder, "LOCK"), filepath.Join(folder, "STOP"), filepath.Join(folder, "holds", id+".json")
	turn(true, "ran", "", 1)
	allow = false
	turn(false, "", "", 0) // Without permission nothing is reserved either.
	if _, e = os.Stat(lock); e == nil {
		t.Fatal("LOCK left")
	}
	allow = true

	// A leftover of a dead scheduler, seen while stopped, then outside the window.
	stale := `{"pid":0,"started":1,"run_id":"r1","case":"` + id + `","day":"2026-01-02"}`
	putFile(t, lock, stale)
	putFile(t, stop, "{}")
	turn(true, "none", "stop", 0)
	check(t, os.Remove(stop))
	limits := filepath.Join(folder, "limits.json")
	open, e := os.ReadFile(limits)
	check(t, e)
	putFile(t, limits, `{"windows":[]}`)
	if b, _ := os.ReadFile(lock); string(b) != stale {
		t.Fatal("settled while stopped")
	}
	turn(true, "recovered", "", 0)
	turn(true, "none", "outside", 0)
	check(t, os.WriteFile(limits, open, 0600))
	turn(true, "none", "no_candidate", 0) // Held.
	check(t, os.Remove(hold))

	// A live scheduler, or a record that cannot be read, is left alone.
	putFile(t, lock, `{"pid":`+fmt.Sprint(os.Getpid())+`,"started":"unknown","run_id":"r2","case":"`+id+`","day":"2026-01-02"}`)
	turn(true, "none", "lock", 0)
	putFile(t, lock, "{")
	turn(true, "none", "lock", 0) // Still young.
	old := time.Now().Add(-time.Hour)
	check(t, os.Chtimes(lock, old, old))
	turn(false, "", "", 0)
	turn(false, "", "", 0)
	if b, _ := os.ReadFile(lock); string(b) != "{" {
		t.Fatal("damaged record changed")
	}
	check(t, os.Remove(lock))

	result = context.DeadlineExceeded // A failed run holds its case.
	turn(false, "ran", "", 1)
	turn(true, "none", "no_candidate", 0)
	if _, e = os.Stat(hold); e != nil {
		t.Fatal("not held")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	check(t, os.Remove(hold))
	ctx = cancelled
	turn(false, "", "", 0)
}
