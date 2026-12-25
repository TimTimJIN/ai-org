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

func TestRecoverKilled(t *testing.T) {
	id, other := setup(t)
	data := os.Getenv("AI_ORG_DATA")
	cases, folder, project := filepath.Join(data, "cases"), filepath.Join(data, "autopilot"), t.TempDir()
	put := func(path, text string) {
		t.Helper()
		check(t, os.MkdirAll(filepath.Dir(path), 0700))
		check(t, os.WriteFile(path, []byte(text), 0600))
	}
	put(filepath.Join(project, ".ai-org.json"), `{"case":"`+id+`"}`)
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-q", "-m", "x"}} {
		check(t, exec.Command("git", append([]string{"-C", project, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + filepath.Join(project, "no-hooks")}, args...)...).Run())
	}
	put(filepath.Join(folder, "limits.json"), `{"windows":[{"start":"00:00","end":"12:00","mode":"watch"},{"start":"12:00","end":"00:00","mode":"watch"}]}`)
	b, _ := json.Marshal(map[string]any{"entries": []any{map[string]any{"case": id, "project": project}}})
	put(filepath.Join(folder, "schedule.json"), string(b))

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
	put(filepath.Join(folder, "results", l.Run+".json"), `{"outcome":"started","run_id":"relay9"}`)
	mark := filepath.Join(cases, id, "relay", "RUNNING")
	put(mark, `{"run":"relay9","pid":`+fmt.Sprint(child.Process.Pid)+`,"at":"2020-01-01T00:00:00"}`)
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
