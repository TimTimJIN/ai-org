package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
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
	invoke(ai, "work-state", false)
	invoke(hub, "status", false)
	invoke(hub, "recover", false)
	for _, bad := range []string{"", "%MISSING%/foo", "bad\npath", "C:relative"} {
		write(pointer, []byte(bad))
		invoke(ai, "status", false)
	}
}

func TestReadOnlyNames(t *testing.T) {
	for _, args := range [][]string{nil, {"start", "--case", sampleID}, {"status", "--case", sampleID, "--token-file", "other"}, {"status", "--case", "invalid"}, {"status", "--case", sampleID, "--json", "extra"}} {
		if allowed("ai_org.exe", args) {
			t.Fatal(args)
		}
	}
	if allowed("other.exe", []string{"status", "--case", sampleID}) {
		t.Fatal("unknown launcher")
	}
}
