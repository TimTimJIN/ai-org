package dev

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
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
	dir := t.TempDir()
	t.Setenv("EXAMPLE_API_KEY", "test")
	t.Setenv("AI_ORG_TOKEN_FILE", "test")
	if e := os.WriteFile(filepath.Join(dir, "job-fixture.mode"), []byte("root"), 0600); e != nil {
		t.Fatal(e)
	}
	var out bytes.Buffer
	e := runCheck(dir, []string{os.Args[0], "-test.run=^TestJobChild$"}, &out, 1200*time.Millisecond)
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
