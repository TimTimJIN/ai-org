package main

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

const cid = "case-00000000000000000000000000000000"

func synthetic(t *testing.T) release {
	r := release{Data: t.TempDir(), Base: t.TempDir(), From: "v1.0.0", To: "v1.0.1", Revision: strings.Repeat("1", 40)}
	for _, tag := range []string{r.From, r.To} {
		must(t, os.Mkdir(filepath.Join(r.Base, tag), 0700))
	}
	must(t, os.MkdirAll(filepath.Join(r.Data, "cases", cid), 0700))
	must(t, os.WriteFile(filepath.Join(r.Data, "cases", cid, "TASK.json"), []byte(`{"id":"`+cid+`","title":"test","schema_version":1,"objective":"test","acceptance":"test","created_at":"2026-12-22T00:00:00+00:00"}`), 0600))
	must(t, os.Mkdir(filepath.Join(r.Data, "autopilot"), 0700))
	must(t, os.WriteFile(r.pointer(), []byte(filepath.Join(r.Base, r.From)), 0600))
	return r
}
func TestReleaseLock(t *testing.T) {
	for _, mode := range []string{"success", "error", "rename", "remove", "write", "nested", "panic"} {
		t.Run(mode, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "release.lock")
			attempt := func() error {
				switch mode {
				case "rename":
					if os.Rename(path, path+".other") == nil {
						t.Fatal("moved active lock")
					}
				case "remove":
					if os.Remove(path) == nil {
						t.Fatal("removed active lock")
					}
				case "write":
					if os.WriteFile(path, []byte("changed"), 0600) == nil {
						t.Fatal("wrote active lock")
					}
				case "nested":
					if exclusive(path, func() error { t.Fatal("nested"); return nil }) != busy {
						t.Fatal("not busy")
					}
				case "error":
					return invalid
				case "panic":
					panic("interrupted")
				}
				return nil
			}
			if mode == "panic" {
				defer func() {
					if recover() != "interrupted" || absent(path) || exclusive(path, func() error { return nil }) != busy {
						t.Fatal("interruption must block")
					}
				}()
			}
			err := exclusive(path, attempt)
			if mode == "error" && err != invalid || mode != "error" && err != nil || !absent(path) {
				t.Fatal("wrong result", err)
			}
			must(t, exclusive(path, func() error { return nil }))
		})
	}
}

func TestSwitch(t *testing.T) {
	for _, mode := range []string{"ok", "pre", "post", "conflict", "rollback-fail"} {
		t.Run(mode, func(t *testing.T) {
			r := synthetic(t)
			n := 0
			check := func(tag string) error {
				n++
				if mode == "pre" && n == 2 {
					return invalid
				}
				if mode == "conflict" && n == 3 {
					must(t, replace(r.pointer(), []byte("outside")))
					return invalid
				}
				if mode == "post" && n == 3 || mode == "rollback-fail" && n >= 3 {
					return invalid
				}
				return nil
			}
			e := r.idle(func() error { return r.switchVersion(check, "1 file") })
			if (e == nil) != (mode == "ok") {
				t.Fatal(e)
			}
			v, err := r.current()
			if mode == "conflict" {
				if err == nil {
					t.Fatal(v)
				}
				return
			}
			must(t, err)
			if mode == "ok" {
				if v != r.To || previous(r.Base) != r.From {
					t.Fatal(v)
				}
			} else if v != r.From {
				t.Fatal(v)
			}
			if mode != "pre" {
				b, e := os.ReadFile(filepath.Join(r.Base, "release-history.jsonl"))
				must(t, e)
				if strings.Count(string(b), "\n") != 2 || strings.Contains(string(b), r.Data) {
					t.Fatal(string(b))
				}
			}
			if mode == "rollback-fail" && !strings.Contains(e.Error(), "unconfirmed") {
				t.Fatal(e)
			}
		})
	}
}
func TestGuards(t *testing.T) {
	r := synthetic(t)
	fail := func() error { t.Fatal("unexpected activation"); return nil }
	p := filepath.Join(r.Base, "release.lock")
	must(t, exclusive(p, func() error {
		if exclusive(p, fail) != busy {
			t.Fatal("nested")
		}
		return nil
	}))
	if r.prepare() == nil {
		t.Fatal("unchecked")
	}
	must(t, replace(r.pointer(), []byte("../"+r.To)))
	if _, e := r.current(); e == nil {
		t.Fatal("relative path")
	}
	lock := filepath.Join(r.Data, "autopilot", "LOCK")
	must(t, os.WriteFile(lock, nil, 0600))
	if r.idle(fail) != busy {
		t.Fatal("worker")
	}
	must(t, os.Remove(lock))
	s, e := casestore.Open(filepath.Join(r.Data, "cases"), cid)
	must(t, e)
	_, e = editing.New(s).Acquire("Codex synthetic")
	must(t, e)
	must(t, s.Close())
	if r.idle(fail) != busy {
		t.Fatal("editing")
	}
}
