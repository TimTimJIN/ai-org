package autopilot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"
)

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
