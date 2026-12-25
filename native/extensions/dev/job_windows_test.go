package dev

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestJobChild(t *testing.T) {
	data, _ := os.ReadFile("job-fixture.mode")
	mode := string(data)
	if mode == "" {
		return
	}
	if mode == "root" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestJobChild$")
		if os.Getenv("AI_ORG_TOKEN_FILE") != "" || os.Getenv("EXAMPLE_API_KEY") != "" {
			t.Fatal("parent environment leaked")
		}
		if e := os.WriteFile("job-fixture.mode", []byte("writer"), 0600); e != nil {
			t.Fatal(e)
		}
		if e := cmd.Start(); e != nil {
			t.Fatal(e)
		}
		return
	}
	f, e := os.Create("writer-active")
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	for i := 0; i < 500; i++ {
		if _, e = f.WriteString("x"); e != nil {
			t.Fatal(e)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func TestJobTimeout(t *testing.T) {
	for _, probe := range []bool{false, true} {
		t.Run(map[bool]string{true: "doctor", false: "check"}[probe], func(t *testing.T) { jobTimeout(t, probe) })
	}
}
func jobTimeout(t *testing.T, probe bool) {
	dir := t.TempDir()
	t.Setenv("EXAMPLE_API_KEY", "test")
	t.Setenv("AI_ORG_TOKEN_FILE", "test")
	if e := os.WriteFile(filepath.Join(dir, "job-fixture.mode"), []byte("root"), 0600); e != nil {
		t.Fatal(e)
	}
	var out bytes.Buffer
	args := []string{os.Args[0], "-test.run=^TestJobChild$"}
	var e error
	if probe {
		e = RunProbe(context.Background(), dir, args, []string{"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "TEMP=" + dir, "TMP=" + dir}, &out, 1600*time.Millisecond)
	} else {
		e = runCheck(dir, args, &out, 1600*time.Millisecond)
	}
	if e == nil {
		t.Fatal("orphan not detected")
	}
	p := filepath.Join(dir, "writer-active")
	a, e := os.Stat(p)
	if e != nil || a.Size() == 0 {
		t.Fatal("writer never started", e, out.String())
	}
	time.Sleep(150 * time.Millisecond)
	b, e := os.Stat(p)
	if e != nil || b.Size() != a.Size() {
		t.Fatal("descendant still writing")
	}
}

func TestCommandLine(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"npm.cmd", "a b.exe"} {
		if e := os.WriteFile(filepath.Join(dir, name), nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
	node, script := filepath.Join(dir, "node.exe"), filepath.Join(dir, "node_modules", "npm", "bin", "npm-cli.js")
	spaced := filepath.Join(dir, "a b.exe")
	for _, v := range []struct {
		argv       []string
		path, line string
	}{
		{[]string{filepath.Join(dir, "npm.cmd"), "test"}, node, syscall.EscapeArg(node) + " " + syscall.EscapeArg(script) + " test"},
		{[]string{`.\a b.exe`, "", `x"y`}, spaced, `"` + spaced + `" "" x\"y`},
	} {
		path, line, e := commandLine(dir, v.argv)
		if e != nil || path != v.path || line != v.line {
			t.Error(path, line, e)
		}
	}
	if _, _, e := commandLine(dir, []string{`.\none.exe`}); e == nil {
		t.Error("missing program accepted")
	}
}
