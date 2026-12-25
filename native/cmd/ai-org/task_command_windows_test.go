package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTaskCommand(t *testing.T) {
	for program, want := range map[string]string{
		`C:\a\ai-org.exe`:   `schtasks /Create /TN "ai-org autopilot" /SC MINUTE /MO 15 /IT /F /TR "C:\a\ai-org.exe autopilot tick --log"`,
		`C:\a b\ai-org.exe`: `schtasks /Create /TN "ai-org autopilot" /SC MINUTE /MO 15 /IT /F /TR "\"C:\a b\ai-org.exe\" autopilot tick --log"`,
	} {
		if got, err := registration(program); err != nil || got != want {
			t.Error(got, err)
		}
	}
	for _, program := range []string{`ai-org.exe`, `C:\%x%\a.exe`, `C:\` + strings.Repeat("a", 250) + `.exe`} {
		if got, err := registration(program); err == nil {
			t.Error("accepted", got)
		}
	}
	exe, err := os.Executable()
	check(t, err)
	exe, err = filepath.EvalSymlinks(exe)
	check(t, err)
	base := filepath.Dir(exe)
	t.Setenv("PATH", "") // It must not start anything.
	if run([]string{"autopilot", "task-command"}, io.Discard) == nil {
		t.Error("registers a program that is not there")
	}
	for _, name := range []string{windowProgram, consoleProgram} {
		path := filepath.Join(base, name)
		check(t, os.WriteFile(path, nil, 0600))
		defer os.Remove(path)
	}
	for local, want := range map[string]bool{t.TempDir(): false, "": false} {
		t.Setenv("LOCALAPPDATA", local)
		var out bytes.Buffer
		check(t, run([]string{"autopilot", "task-command"}, &out))
		var r struct {
			Command   string
			Installed bool `json:"uses_installed_version"`
		}
		check(t, json.Unmarshal(out.Bytes(), &r))
		if r.Installed != want || !strings.Contains(r.Command, filepath.Base(base)) || !strings.Contains(r.Command, windowProgram) {
			t.Error(out.String())
		}
	}
	local, err := filepath.EvalSymlinks(t.TempDir())
	check(t, err)
	check(t, os.MkdirAll(filepath.Join(local, "ai-org", "v1"), 0700))
	t.Setenv("LOCALAPPDATA", local)
	if !installedVersion(filepath.Join(local, "ai-org", "v1", "ai-org.exe")) || installedVersion(filepath.Join(local, "ai-org2", "ai-org.exe")) {
		t.Error("installed version")
	}
	if run([]string{"autopilot", "task-command", "--install"}, io.Discard) == nil {
		t.Error("registers")
	}
}

// Every command states how many arguments it takes. Anything else is refused
// before a file is opened.
func TestAutopilotArguments(t *testing.T) {
	t.Setenv("AI_ORG_DATA", t.TempDir())
	accepted := map[string][]int{
		"tick": {1, 3}, "status": {1}, "queue-plan": {1, 2}, "queue-health": {1}, "queue-end": {2},
		"queue-pending": {3}, "queue-verify": {3}, "queue-begin": {3}, "queue-confirm": {7}, "queue-save": {7}, "unknown": {},
	}
	for name, counts := range accepted {
		for n := range 10 {
			args := append([]string{name}, strings.Split(strings.Repeat("--dry-run,", n), ",")[:n]...)
			err := autopilotCommand(args, io.Discard)
			if err == nil || (err != errUsage) != slices.Contains(counts, n) {
				t.Error(name, n, err)
			}
		}
	}
	if autopilotCommand(nil, io.Discard) != errUsage || autopilotCommand([]string{"doctor", "--other"}, io.Discard) != errUsage {
		t.Error("usage")
	}
}
