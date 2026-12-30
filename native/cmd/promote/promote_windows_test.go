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
	must(t, os.WriteFile(filepath.Join(r.Data, "autopilot", "STOP"), nil, 0600))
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

// A switch needs the stop and no reservation, before and after its record is out.
func TestQuiet(t *testing.T) {
	for _, mode := range []string{"no stop", "stop folder", "LOCK", "LOCK-2", "LOCK-3", "relay"} {
		disturb := func(r release) {
			stop := filepath.Join(r.Data, "autopilot", "STOP")
			switch mode {
			case "no stop":
				must(t, os.Remove(stop))
			case "stop folder":
				must(t, os.Remove(stop))
				must(t, os.Mkdir(stop, 0700))
			case "relay":
				must(t, os.Mkdir(filepath.Join(r.Data, "relay"), 0700))
				must(t, os.WriteFile(filepath.Join(r.Data, "relay", "LOCK"), nil, 0600))
			default:
				must(t, os.WriteFile(filepath.Join(r.Data, "autopilot", mode), nil, 0600))
			}
		}
		t.Run(mode, func(t *testing.T) {
			r := synthetic(t)
			disturb(r)
			if r.idle(func() error { t.Fatal("switched"); return nil }) == nil {
				t.Fatal("allowed")
			}
			// The same during the checks, after the first look has passed.
			r = synthetic(t)
			n := 0
			e := r.idle(func() error {
				return r.switchVersion(func(string) error {
					if n++; n == 2 {
						disturb(r)
					}
					return nil
				}, "fixture")
			})
			v, err := r.current()
			must(t, err)
			if e == nil || n != 2 || v != r.From || !absent(filepath.Join(r.Base, "release-pending.json")) || previous(r.Base) != "" || !absent(filepath.Join(r.Base, "release-history.jsonl")) {
				t.Fatal(e, n, v)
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

func TestMissingPending(t *testing.T) {
	for _, result := range []string{"begin", "manual-intervention", "broken"} {
		r := synthetic(t)
		if result == "broken" {
			must(t, os.WriteFile(filepath.Join(r.Base, "release-history.jsonl"), []byte("broken\n"), 0600))
		} else {
			if result != "begin" {
				must(t, r.record("begin", ""))
			}
			must(t, r.record(result, ""))
			must(t, r.record("activation-failed", ""))
		}
		if r.switchVersion(func(string) error { return nil }, "") == nil {
			t.Error(result)
		}
	}
}

func TestConfirmRecovery(t *testing.T) {
	for _, mode := range []string{"ok", "deleted", "wrong-pointer", "wrong-previous", "wrong-revision", "wrong-pending", "check-old", "check-new", "no-stop", "changed"} {
		t.Run(mode, func(t *testing.T) {
			r := synthetic(t)
			n := 0
			if r.switchVersion(func(string) error {
				n++
				if n >= 3 {
					return invalid
				}
				return nil
			}, "fixture") == nil {
				t.Fatal("expected failure")
			}
			pending := filepath.Join(r.Base, "release-pending.json")
			stop := filepath.Join(r.Data, "autopilot", "STOP")
			switch mode {
			case "deleted":
				must(t, os.Remove(pending))
			case "wrong-pointer":
				must(t, replace(r.pointer(), []byte(filepath.Join(r.Base, r.To))))
			case "wrong-previous":
				must(t, replace(filepath.Join(r.Base, "release-previous.txt"), []byte(r.To)))
			case "wrong-revision":
				r.Revision = strings.Repeat("2", 40)
			case "wrong-pending":
				must(t, replace(pending, []byte("{}")))
			case "no-stop":
				must(t, os.Remove(stop))
			}
			err := r.confirmRecovery(func(tag string) error {
				if mode == "check-old" && tag == r.From || mode == "check-new" && tag == r.To {
					return invalid
				}
				if mode == "changed" {
					must(t, replace(r.pointer(), []byte(filepath.Join(r.Base, r.To))))
				}
				return nil
			})
			ok := mode == "ok" || mode == "deleted"
			if (err == nil) != ok || blocked(r.Base) == ok || absent(stop) != (mode == "no-stop") {
				t.Fatal(err)
			}
			if ok && !absent(pending) {
				t.Fatal("pending left")
			}
		})
	}
}
