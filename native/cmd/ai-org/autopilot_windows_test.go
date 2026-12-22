package main

import (
	"ai-org/native/extensions/autopilot"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAutopilotDryRun(t *testing.T) {
	id, _ := setup(t)
	dir := t.TempDir()
	check(t, exec.Command("git", "init", "-q", dir).Run())
	root := os.Getenv("AI_ORG_DATA")
	folder := filepath.Join(root, "autopilot")
	check(t, os.Mkdir(folder, 0700))
	check(t, os.WriteFile(filepath.Join(folder, "limits.json"), []byte(`{"windows":[{"start":"00:00","end":"12:00","mode":"watch"},{"start":"12:00","end":"00:00","mode":"watch"}]}`), 0600))
	schedule, _ := json.Marshal(map[string]any{"entries": []any{map[string]any{"case": id, "project": dir, "task": "confidential"}}})
	check(t, os.WriteFile(filepath.Join(folder, "schedule.json"), schedule, 0600))
	preview := func(want string) {
		var buf bytes.Buffer
		check(t, run([]string{"autopilot", "tick", "--dry-run"}, &buf))
		if !strings.Contains(buf.String(), want) || strings.Contains(buf.String(), "confidential") {
			t.Fatal(buf.String())
		}
	}
	preview("no_candidate")
	check(t, os.WriteFile(filepath.Join(dir, ".ai-org.json"), []byte(`{"case":"`+id+`"}`), 0600))
	preview("no_candidate") // The registration is still untracked.
	git := func(args ...string) {
		t.Helper()
		check(t, exec.Command("git", append([]string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + filepath.Join(dir, "no-hooks")}, args...)...).Run())
	}
	git("add", ".ai-org.json")
	git("commit", "-q", "-m", "register")
	preview("would_run")
	r, e := os.OpenRoot(folder)
	check(t, e)
	defer r.Close()
	for _, change := range []bool{false, true} {
		d, recheck, e := selectCandidate(r, filepath.Join(root, "cases"))
		check(t, e)
		if d.Action != "would_run" {
			t.Fatal(d)
		}
		if change {
			git("switch", "-q", "-c", "other")
		}
		d = autopilot.Confirm(d, recheck)
		if (d.Why == "git_changed" && d.Action == "none") != change {
			t.Fatal(d)
		}
	}
	caseDir := filepath.Join(root, "cases", id)
	if _, e := os.Stat(filepath.Join(caseDir, ".editing")); !os.IsNotExist(e) {
		t.Fatal("dry run wrote editing state")
	}
	relay := filepath.Join(caseDir, "relay")
	check(t, os.Mkdir(relay, 0700))
	for _, name := range []string{"STOP", "PENDING", "RUNNING"} {
		path := filepath.Join(relay, name)
		check(t, os.WriteFile(path, []byte("test"), 0600))
		preview("no_candidate")
		check(t, os.Remove(path))
	}
	command(t, "start", id, "--agent", "Codex test")
	preview("no_candidate")
	if run([]string{"autopilot", "tick"}, &bytes.Buffer{}) == nil {
		t.Fatal("live enabled")
	}
}
