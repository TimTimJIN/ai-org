package main

import (
	"ai-org/native/extensions/autopilot"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A second turn runs another case in another folder while the first still works.
func TestTurnsTogether(t *testing.T) {
	id, other, cases, folder := scheduledFixture(t)
	first := projectOf(t, folder)
	second := t.TempDir()
	putFile(t, filepath.Join(second, ".ai-org.json"), `{"case":"`+other+`"}`)
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-q", "-m", "x"}} {
		check(t, exec.Command("git", append([]string{"-C", second, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + filepath.Join(second, "no-hooks")}, args...)...).Run())
	}
	b, _ := json.Marshal(map[string]any{"entries": []any{map[string]any{"case": id, "project": first}, map[string]any{"case": other, "project": second}}})
	putFile(t, filepath.Join(folder, "schedule.json"), string(b))
	root, err := os.OpenRoot(folder)
	check(t, err)
	defer root.Close()
	limits := func(n string) {
		putFile(t, filepath.Join(folder, "limits.json"), `{"max_parallel":`+n+`,"windows":[{"start":"00:00","end":"12:00","mode":"watch"},{"start":"12:00","end":"00:00","mode":"watch"}]}`)
	}
	permit := func(string, string, int) bool { return true }
	tick := func(work func(id string)) (autopilot.Decision, error) {
		return simulateTick(t.Context(), root, cases, permit, func(_ context.Context, id, _ string, _ int) error { work(id); return nil })
	}
	limits("1")
	ran := 0
	d, err := tick(func(got string) {
		if d, err := tick(func(string) { t.Error("two at once") }); err != nil || d.Why != "lock" {
			t.Error(d, err)
		}
		limits("2")
		inner, err := tick(func(got string) {
			ran++
			if got != other {
				t.Error(got)
			}
			if d, err := tick(func(string) { t.Error("three at once") }); err != nil || d.Why != "lock" {
				t.Error(d, err)
			}
		})
		if err != nil || inner.Action != "ran" || got != id {
			t.Error(inner, err, got)
		}
	})
	if err != nil || d.Action != "ran" || ran != 1 {
		t.Fatal(d, err, ran)
	}
	left, _ := filepath.Glob(filepath.Join(folder, "LOCK*"))
	days, _ := filepath.Glob(filepath.Join(folder, "runs", "*.jsonl"))
	holds, _ := filepath.Glob(filepath.Join(folder, "holds", "*"))
	if len(left) != 0 || len(days) != 1 || len(holds) != 0 {
		t.Fatal(left, days, holds)
	}
	raw, err := os.ReadFile(days[0])
	check(t, err)
	if strings.Count(string(raw), `"event":"start"`) != 2 || strings.Count(string(raw), `"kind":"done"`) != 2 {
		t.Fatal(string(raw))
	}
}
