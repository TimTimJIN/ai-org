package autopilot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"testing"
	"time"
)

// Terminate an isolated worker after a pending step is durable but before
// completion. Neither the next worker nor the monitor may clear its lock.
func TestDrainCrash(t *testing.T) {
	const id = "case-0123456789abcdef0123456789abcdef"
	const step = "interrupted"
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if len(os.Args) > 2 && os.Args[len(os.Args)-2] == "--drain-child" {
		dir := os.Args[len(os.Args)-1]
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		c := Continuous{Root: root, Case: id, Next: func(context.Context) (string, error) { return step, nil },
			Run: func(context.Context, string) error {
				b := Board{Owner: "worker", Revision: 1, Pending: step, Items: []Work{{ID: step}}}
				if e := SaveBoard(dir, b.Owner, b); e != nil {
					return e
				}
				os.Exit(71)
				return nil
			}}
		t.Fatal(c.Drain(ctx))
	}
	dir := t.TempDir()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDrainCrash$", "--", "--drain-child", dir)
	out, err := cmd.CombinedOutput()
	if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 71 {
		t.Fatalf("child %v: %s", err, out)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	lock := "continuous-" + id + ".lock"
	c := Continuous{Root: root, Case: id, Next: func(context.Context) (string, error) { t.Fatal("unexpected replay"); return "", nil },
		Run: func(context.Context, string) error { t.Fatal("unexpected execution"); return nil }}
	if !errors.Is(c.Drain(ctx), ErrBlocked) || !present(root, lock) {
		t.Fatal("lost stale lock")
	}
	b, e := LoadBoard(dir, 1)
	if e != nil {
		t.Fatal(e)
	}
	s, e := b.Select("worker", time.Now())
	if e != nil || s.Action != "reconcile" || s.ID != step {
		t.Fatal(s, e)
	}
	b.Revision++
	b.Pending = ""
	if SaveBoard(dir, "worker", b) == nil {
		t.Fatal("unchecked recovery")
	}
	// Simulate an operator confirming the pending effect already succeeded.
	b.Reconciled = &Resolution{Revision: 1, ID: step, Evidence: "checked"}
	b.Items[0].Commit = "abc1234"
	raw := []byte(`{"Revision":1,"ID":"interrupted","Owner":"worker","Summary":"effect confirmed","Checked":"` + time.Now().Format(time.RFC3339Nano) + `"}`)
	if err = root.WriteFile("resolution-checked.json", raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err = SaveBoard(dir, "worker", b); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(c.Drain(ctx), ErrBlocked) {
		t.Fatal("receipt released lock")
	}
	if err = root.WriteFile("STOP", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err = root.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(c.Drain(ctx), ErrBlocked) || !present(root, "STOP") {
		t.Fatal("stop cleared")
	}
	if err = root.Remove("STOP"); err != nil {
		t.Fatal(err)
	}
	checked := false
	c.Next = func(context.Context) (string, error) {
		reloaded, err := LoadBoard(dir, 2)
		if err != nil {
			return "", err
		}
		next, err := reloaded.Select("worker", time.Now())
		if err != nil || next.ID != step || next.Action != "criteria" {
			t.Fatal(next, err)
		}
		checked = true
		return "", nil
	}
	if err = c.Drain(ctx); err != nil || !checked || present(root, lock) {
		t.Fatal(err, checked)
	}
}

// A worker can exit after publishing acceptance but before releasing
// ownership. The accepted work must survive and never be selected again.
func TestDrainExitAfterAcceptance(t *testing.T) {
	const id = "case-0123456789abcdef0123456789abcdef"
	const lock = "continuous-" + id + ".lock"
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if len(os.Args) > 2 && os.Args[len(os.Args)-2] == "--accepted-child" {
		dir := os.Args[len(os.Args)-1]
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		c := Continuous{Root: root, Case: id,
			Next: func(context.Context) (string, error) { return "accept", nil },
			Run: func(context.Context, string) error {
				b, err := LoadBoard(dir, 1)
				if err != nil {
					return err
				}
				b.Revision++
				b.Items[0].Accepted = true
				if err := SaveBoard(dir, b.Owner, b); err != nil {
					return err
				}
				os.Exit(72)
				return nil
			}}
		t.Fatal(c.Drain(ctx))
	}
	dir := t.TempDir()
	b := Board{Owner: "worker", Revision: 1, Items: []Work{
		{ID: "first", Commit: "abc1234", Criteria: true, Tests: true, Claude: true, Gemini: true, Released: true},
		{ID: "second", Requires: []string{"first"}},
	}}
	if err := SaveBoard(dir, b.Owner, b); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDrainExitAfterAcceptance$", "--", "--accepted-child", dir)
	out, err := cmd.CombinedOutput()
	if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 72 {
		t.Fatalf("child %v: %s", err, out)
	}
	start := time.Now()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	c := Continuous{Root: root, Case: id,
		Next: func(context.Context) (string, error) { t.Fatal("unexpected selection"); return "", nil },
		Run:  func(context.Context, string) error { t.Fatal("unexpected execution"); return nil }}
	if !errors.Is(c.Drain(ctx), ErrBlocked) || !present(root, lock) {
		t.Fatal("stale lock not retained")
	}
	for rev := 1; rev <= 2; rev++ {
		saved, err := LoadBoard(dir, rev)
		b.Revision = rev
		b.Items[0].Accepted = rev == 2
		if err != nil || !reflect.DeepEqual(saved, b) {
			t.Fatal(rev, saved, err)
		}
	}
	// Simulated operator clearance in the private test directory only.
	if err := root.Remove(lock); err != nil {
		t.Fatal(err)
	}
	var ran []string
	c.Next = func(context.Context) (string, error) {
		if len(ran) != 0 {
			return "", nil
		}
		saved, err := LoadBoard(dir, 2)
		if err != nil {
			return "", err
		}
		next, err := saved.Select(b.Owner, time.Now())
		return next.ID, err
	}
	c.Run = func(_ context.Context, step string) error {
		ran = append(ran, step)
		return nil
	}
	if err := c.Drain(ctx); err != nil || len(ran) != 1 || ran[0] != "second" || present(root, lock) {
		t.Fatal(err, ran)
	}
	t.Logf("checked resume us %d", time.Since(start).Microseconds())
}

func TestDrain(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	ctx := context.Background()
	n := 0
	c := Continuous{Root: root, Case: "case-0123456789abcdef0123456789abcdef"}
	c.Next = func(context.Context) (string, error) {
		if n == 1000 {
			return "", nil
		}
		return fmt.Sprint(n), nil
	}
	c.Run = func(context.Context, string) error {
		if n == 0 && !errors.Is(c.Drain(ctx), ErrBlocked) {
			t.Fatal("duplicate")
		}
		n++
		return nil
	}
	if err = c.Drain(ctx); err != nil || n != 1000 {
		t.Fatal(err, n)
	}
	c.Next = func(context.Context) (string, error) { return "repeat", nil }
	if err = c.Drain(ctx); !errors.Is(err, ErrBlocked) || n != 1001 {
		t.Fatal(err, n)
	}
	c.Next = func(context.Context) (string, error) { return "later", root.WriteFile("STOP", nil, 0600) }
	if err = c.Drain(ctx); !errors.Is(err, ErrBlocked) || n != 1001 {
		t.Fatal(err, n)
	}
	if err = root.Remove("STOP"); err != nil {
		t.Fatal(err)
	}
	if err = root.Mkdir("holds", 0700); err != nil {
		t.Fatal(err)
	}
	if err = root.WriteFile("holds/"+c.Case+".json", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(c.Drain(ctx), ErrBlocked) || present(root, "STOP") {
		t.Fatal("hold")
	}
}
func TestObserve(t *testing.T) {
	now := time.Now()
	for age, want := range map[int]string{0: "testing", 179: "testing", 180: "worker_suspect", 300: "worker_recovery_review", 540: "worker_notify"} {
		if got := Observe(now, now.Add(-time.Duration(age)*time.Second), now, false, true); got != want {
			t.Fatal(age, got)
		}
	}
	if Observe(now, now, now.Add(-time.Hour), false, false) != "watch_notify" || Observe(now, now, now.Add(-time.Hour), true, false) != "paused" {
		t.Fatal("watch")
	}
}

func TestDrainStopAtEmptySelection(t *testing.T) {
	for _, reason := range []string{"STOP", "LOCK", "hold", "cancel"} {
		t.Run(reason, func(t *testing.T) {
			root, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			id := "case-0123456789abcdef0123456789abcdef"
			calls := 0
			c := Continuous{Root: root, Case: id, Next: func(context.Context) (string, error) {
				calls++
				if reason == "cancel" {
					cancel()
					return "", nil
				}
				file := reason
				if reason == "hold" {
					if err := root.Mkdir("holds", 0700); err != nil {
						t.Fatal(err)
					}
					file = "holds/" + id + ".json"
				}
				return "", root.WriteFile(file, nil, 0600)
			}, Run: func(context.Context, string) error { t.Fatal("execution after stop"); return nil }}
			for range 2 {
				if !errors.Is(c.Drain(ctx), ErrBlocked) || calls != 1 || present(root, "continuous-"+id+".lock") {
					t.Fatal(reason, calls)
				}
			}
		})
	}
}

func TestDrainOwnership(t *testing.T) {
	for _, stage := range []string{"select", "execute", "empty"} {
		t.Run(stage, func(t *testing.T) {
			root, e := os.OpenRoot(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			defer root.Close()
			lock := "continuous-" + a + ".lock"
			replace := func() {
				if e := root.WriteFile(lock, []byte("another owner"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			calls, ran := 0, 0
			c := Continuous{Root: root, Case: a, Next: func(context.Context) (string, error) {
				calls++
				if stage != "execute" {
					replace()
				}
				if stage == "empty" || calls > 1 {
					return "", nil
				}
				return "sample", nil
			}, Run: func(context.Context, string) error {
				ran++
				if stage == "execute" {
					replace()
				}
				return nil
			}}
			err := c.Drain(context.Background())
			data, e := root.ReadFile(lock)
			if !errors.Is(err, ErrBlocked) || e != nil || string(data) != "another owner" || calls != 1 || (ran == 1) != (stage == "execute") {
				t.Fatal(err, e, calls, ran)
			}
			if !errors.Is(c.Drain(context.Background()), ErrBlocked) || calls != 1 {
				t.Fatal("replayed")
			}
		})
	}
}
