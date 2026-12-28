package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const sampleID = "case-00000000000000000000000000000001"

func TestForward(t *testing.T) {
	base := t.TempDir()
	data := filepath.Join(base, "sample data")
	folder := filepath.Join(data, "cases", sampleID)
	if e := os.MkdirAll(folder, 0700); e != nil {
		t.Fatal(e)
	}
	write := func(name string, b []byte) {
		t.Helper()
		if e := os.WriteFile(name, b, 0700); e != nil {
			t.Fatal(e)
		}
	}
	write(filepath.Join(folder, "TASK.json"), []byte(`{"id":"`+sampleID+`","title":"sample","created_at":"t","objective":"o","acceptance":"a","schema_version":1}`))
	build := func(name, path string) {
		t.Helper()
		if out, e := exec.Command("go", "build", "-trimpath", "-o", name, path).CombinedOutput(); e != nil {
			t.Fatal(e, string(out))
		}
	}
	ai := filepath.Join(data, "ai_org.exe")
	hub := filepath.Join(data, "workspace_hub.exe")
	build(ai, ".")
	b, e := os.ReadFile(ai)
	if e != nil {
		t.Fatal(e)
	}
	write(hub, b)
	first, second := filepath.Join(base, "version 1"), filepath.Join(base, "更新 2")
	binary := func(dir string) string { return filepath.Join(dir, "native", "ai-org.exe") }
	build(binary(first), "../ai-org")
	pointer := filepath.Join(data, "ai-org-home.txt")
	invoke := func(exe, cmd string, ok bool) {
		t.Helper()
		args := []string{cmd, "--case", sampleID}
		if cmd == "status" {
			args = append(args, "--json")
		}
		c := exec.Command(exe, args...)
		c.Dir = base
		c.Env = []string{"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "PATH=" + data, "USERPROFILE=" + base, "TEMP=" + base, "TMP=" + base, "AI_ORG_DATA=" + base, "AI_ORG_HOME=" + first, "SAMPLE_ROOT=" + base}
		raw, err := c.Output()
		if (err == nil) != ok {
			t.Fatal(cmd, ok, err)
		}
		if ok {
			var state struct{ Phase string }
			if json.Unmarshal(raw, &state) != nil || state.Phase != "active" {
				t.Fatal("state", string(raw))
			}
		}
	}
	invoke(ai, "status", true)
	write(pointer, []byte("\ufeff../version 1\r\n"))
	invoke(hub, "work-state", true)
	write(pointer, []byte("%SAMPLE_ROOT%/更新 2"))
	invoke(ai, "status", false)
	if e = os.MkdirAll(filepath.Dir(binary(second)), 0700); e != nil {
		t.Fatal(e)
	}
	b, e = os.ReadFile(binary(first))
	if e != nil {
		t.Fatal(e)
	}
	write(binary(second), b)
	invoke(ai, "status", true)
	invoke(hub, "work-state", true)
	write(pointer, []byte(first))
	invoke(ai, "status", true)
	t.Run("Autopilot", func(t *testing.T) {
		exe := filepath.Join(data, "autopilot.exe")
		forward, err := os.ReadFile(ai)
		if err != nil {
			t.Fatal(err)
		}
		write(exe, forward)
		root := filepath.Join(data, "autopilot")
		if e := os.MkdirAll(filepath.Join(root, "holds"), 0700); e != nil {
			t.Fatal(e)
		}
		write(filepath.Join(root, "STOP"), nil)
		write(filepath.Join(root, "holds", sampleID+".json"), []byte("{}"))
		probe := func(path string, args ...string) []byte {
			c := exec.Command(path, args...)
			c.Dir = base
			c.Env = []string{"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "PATH=" + data, "USERPROFILE=" + base, "TEMP=" + base, "TMP=" + base, "AI_ORG_DATA=" + base}
			raw, err := c.Output()
			if err != nil {
				t.Fatal(args, err)
			}
			return raw
		}
		for _, dir := range []string{first, second, first} {
			write(pointer, []byte(dir))
			var v struct{ Stopped, Held bool }
			if json.Unmarshal(probe(exe, "controls", "--case", sampleID), &v) != nil || !v.Stopped || !v.Held {
				t.Fatal("controls")
			}
			var d struct{ Action, Why string }
			if json.Unmarshal(probe(exe, "tick", "--dry-run"), &d) != nil || d.Action != "none" || d.Why != "stop" {
				t.Fatal("tick")
			}
			for _, args := range [][]string{{"tick", "--queue", sampleID, "--dry-run"}, {"tick", "--dry-run", "--queue", sampleID}} {
				var q struct{ Action, Why, Case string }
				if json.Unmarshal(probe(exe, args...), &q) != nil || q.Action != "none" || q.Why != "stopped" || q.Case != sampleID {
					t.Fatal("queue preview")
				}
			}
		}
		files, e := os.ReadDir(root)
		if e != nil || len(files) != 2 {
			t.Fatal("unexpected side effects")
		}
	})
	t.Run("Casework", func(t *testing.T) { caseworkAcrossVersions(t, base, data, pointer, first, second) })
	invoke(ai, "work-state", false)
	invoke(hub, "status", false)
	invoke(hub, "recover", false)
	for _, bad := range []string{"", "%MISSING%/foo", "bad\npath", "C:relative"} {
		write(pointer, []byte(bad))
		invoke(ai, "status", false)
	}
}

func TestCaseworkNames(t *testing.T) {
	for _, v := range []struct {
		name string
		args []string
		want string
	}{
		{"ai_org.exe", []string{"start", "--agent", "a", "--case", sampleID}, "start --agent a --case " + sampleID},
		{"AI_ORG.EXE", []string{"finish", "--turn-done"}, "finish --turn-done"},
		{"workspace_hub.exe", []string{"recover", "--case", sampleID}, "recover --case " + sampleID},
		{"workspace_hub.exe", nil, "desktop"},
		{"hub_ui.exe", nil, "desktop"},
		{"app.exe", nil, "chat-relay"},
		{"APP.EXE", nil, "chat-relay"},
		{"knowledge.exe", []string{"export", "x"}, "knowledge export x"},
		{"ai_org.exe", nil, ""},
		{"ai_org.exe", []string{"recover"}, ""},
		{"ai_org.exe", []string{"dev", "finish"}, ""},
		{"ai_org.exe", []string{"autopilot", "stop"}, ""},
		{"workspace_hub.exe", []string{"start"}, ""},
		{"workspace_hub.exe", []string{"desktop"}, ""},
		{"app.exe", []string{"start"}, ""},
		{"app.exe", []string{"chat-relay"}, ""},
		{"hub_ui.exe", []string{"chat-relay"}, ""},
		{"other.exe", []string{"start"}, ""},
		{"other.exe", nil, ""},
		{"knowledge.exe", nil, ""},
	} {
		got, err := forwarded(v.name, v.args)
		if strings.Join(got, " ") != v.want || (err == nil) != (v.want != "") {
			t.Error(v.name, v.args, got, err)
		}
	}
	for _, cmd := range []string{"claim", "release"} {
		if _, err := forwarded("workspace_hub.exe", []string{cmd, "--case", sampleID}); err != errToken {
			t.Error(cmd, err)
		}
	}
}

// A conversation that started before the version changed can still work and
// return its claim after it.
func caseworkAcrossVersions(t *testing.T, base, data, pointer, first, second string) {
	folder := filepath.Join(data, "cases", sampleID)
	token := filepath.Join(base, "sample.token")
	run := func(exe, input string, ok bool, args ...string) string {
		t.Helper()
		c := exec.Command(filepath.Join(data, exe), args...)
		c.Dir = base
		c.Env = []string{"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "PATH=" + data, "USERPROFILE=" + base, "TEMP=" + base, "TMP=" + base, "AI_ORG_DATA=" + base}
		c.Stdin = strings.NewReader(input)
		raw, err := c.CombinedOutput()
		if (err == nil) != ok {
			t.Fatal(exe, args, err, string(raw))
		}
		return string(raw)
	}
	choose := func(dir string) {
		t.Helper()
		if err := os.WriteFile(pointer, []byte(dir), 0600); err != nil {
			t.Fatal(err)
		}
	}
	held := func() bool {
		t.Helper()
		var v struct{ Mine bool }
		if err := json.Unmarshal([]byte(run("ai_org.exe", "", true, "status", "--json", "--token-file", token, "--case", sampleID)), &v); err != nil {
			t.Fatal(err)
		}
		return v.Mine
	}
	for _, name := range []string{"STATUS.md", "note.txt"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("# 作業状況\n\n更新: "+time.Now().Format("2006-01-02")+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	choose(first)
	run("ai_org.exe", "", true, "start", "--case", sampleID, "--agent", "sample", "--token-file", token)
	secret, err := os.ReadFile(token)
	if err != nil {
		t.Fatal(err)
	}
	if out := run("ai_org.exe", "", false, "start", "--case", sampleID, "--agent", "other", "--token-file", token+"2"); strings.Contains(out, strings.TrimSpace(string(secret))) {
		t.Fatal("token shown")
	}
	choose(second)
	if !held() {
		t.Fatal("claim lost with the version")
	}
	run("ai_org.exe", "", true, "guard", "--case", sampleID, "--token-file", token)
	run("ai_org.exe", "", false, "guard", "--case", sampleID, "--token-file", token+"2")
	run("workspace_hub.exe", "", true, "snapshot", "--case", sampleID, "--token-file", token, "note.txt")
	if out := run("workspace_hub.exe", "", false, "release", "--case", sampleID, "--token", "x"); !strings.Contains(out, "start・finish") {
		t.Fatal(out)
	}
	if !held() {
		t.Fatal("refused command released the claim")
	}
	run("ai_org.exe", "", true, "finish", "--case", sampleID, "--token-file", token, "--status-unchanged")
	if _, err := os.Stat(token); !os.IsNotExist(err) {
		t.Fatal("token remains", err)
	}
	run("ai_org.exe", "", false, "finish", "--case", sampleID, "--token-file", token, "--status-unchanged")
	draft := strings.TrimSpace(run("workspace_hub.exe", `{"title":"見本","objective":"o","acceptance":"a"}`, true, "queue-draft"))
	if len(strings.Fields(draft)) != 1 {
		t.Fatal(draft)
	}
	run("workspace_hub.exe", "", true, "confirm-draft", "--draft", draft, "--agent", "sample")
	if out := run("ai_org.exe", "", true, "report"); !strings.Contains(out, "見本") {
		t.Fatal(out)
	}
	choose(first)
}

func TestAutopilotDenied(t *testing.T) {
	for _, args := range [][]string{nil, {"tick", "--queue", sampleID}, {"tick", "--queue", sampleID, "--log"}, {"tick", "--queue", "bad", "--dry-run"}, {"tick", "--dry-run", "--queue", "bad"}, {"tick", "--queue", sampleID, "--dry-run", "--log"}, {"tick"}, {"tick", "--log"}, {"tick", "--dry-run", "--log"}, {"tick", "--live"}, {"status", "--case", sampleID}, {"controls", "--case", "invalid"}, {"controls", "--case", sampleID, "extra"}, {"queue-begin", sampleID}, {"doctor", "--live"}, {"autopilot", "tick", "--dry-run"}, {"recover", "--case", sampleID}} {
		if v, e := forwarded("autopilot.exe", args); e == nil || v != nil {
			t.Fatal(args)
		}
	}
	for _, name := range []string{"other.exe", "ai_org.exe", "workspace_hub.exe"} {
		if _, e := forwarded(name, []string{"tick", "--dry-run"}); e == nil {
			t.Fatal(name)
		}
	}
}
