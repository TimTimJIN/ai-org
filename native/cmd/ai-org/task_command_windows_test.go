package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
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
	for local, want := range map[string]bool{t.TempDir(): false, "": false} {
		t.Setenv("LOCALAPPDATA", local)
		var out bytes.Buffer
		check(t, run([]string{"autopilot", "task-command"}, &out))
		var r struct {
			Command   string
			Installed bool `json:"uses_installed_version"`
			Ready     bool
		}
		check(t, json.Unmarshal(out.Bytes(), &r))
		if r.Installed != want || r.Ready || !strings.Contains(r.Command, filepath.Base(base)) {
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
	if run([]string{"autopilot", "task-command", "--install"}, io.Discard) == nil || run([]string{"autopilot", "tick", "--log"}, io.Discard) == nil {
		t.Error("has a live entry")
	}
}
