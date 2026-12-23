package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWatch(t *testing.T) {
	d := t.TempDir()
	m := monitor{d, filepath.Join(d, "test"), filepath.Join(d, "cfg"), "case-test", "here"}
	put := func(path, s string) {
		t.Helper()
		if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(path, []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
	}
	expect := func(s string) {
		t.Helper()
		if a := m.gate(); a != s {
			t.Fatal(a, s)
		}
	}
	expect("case_blocked")
	p := filepath.Join(d, "cases", m.id)
	control := filepath.Join(p, ".editing", "work-control.json")
	put(control, `{"state":"active","request_id":"a","confirmation":{"at":"2026-01-01T00:00:00Z"}}`)
	put(filepath.Join(p, "TASK.json"), "{}")
	expect("missing_automation")
	put(m.config, `status = "PAUSED"`)
	expect("paused")
	put(m.config, `status = "ACTIVE"`)
	expect("wrong_thread")
	put(m.config, "status = \"ACTIVE\"\ntarget_thread_id = \"here\"")
	expect("")
	if m.run("pulse") == nil {
		t.Fatal("missing watch")
	}
	if e := m.tick(); e != nil {
		t.Fatal(e)
	}
	if e := m.run("pulse"); e != nil {
		t.Fatal(e)
	}
	if m.sample(time.Now(), stamp(m.state+".watch")) != "healthy" {
		t.Fatal("pulse")
	}
	old := time.Now().Add(-10 * time.Minute)
	if m.sample(time.Now(), old) != "watch_notify" {
		t.Fatal("resume")
	}
	if e := os.Chtimes(m.state+".pulse", old, old); e != nil {
		t.Fatal(e)
	}
	if m.sample(time.Now(), time.Now()) != "worker_notify" {
		t.Fatal("worker")
	}
	put(control, "{")
	expect("case_blocked")
	put(filepath.Join(d, "autopilot", "holds", m.id+".json"), "")
	expect("held")
	put(filepath.Join(p, "relay", "STOP"), "")
	expect("stopped")
	if m.run("pulse") == nil || !stamp(m.state+".pulse").Before(time.Now().Add(-time.Minute)) {
		t.Fatal("stop")
	}
}
