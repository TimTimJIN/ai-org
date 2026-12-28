package dev

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func classifyWriter(a, b os.FileInfo, err error, n int) string {
	switch {
	case n < 0:
		return "unknown"
	case n > 0:
		return "orphan"
	case errors.Is(err, os.ErrPermission):
		return "denied"
	case errors.Is(err, os.ErrNotExist):
		return "missing"
	case errors.Is(err, syscall.Errno(1117)):
		return "io"
	case err != nil || b == nil:
		return "unknown"
	case a.Size() != b.Size():
		return "size"
	}
	return "ok"
}
func exerciseCleanup(t *testing.T, p string, a os.FileInfo, runErr error) {
	var failure *jobFailure
	if !errors.As(runErr, &failure) || failure.remaining != 0 || failure.requested.After(failure.checked) || errors.Is(runErr, ErrStopUnconfirmed) {
		t.Fatalf("cleanup unconfirmed: %v", runErr)
	}
	t.Logf("runner=%v", runErr)
	remaining := failure.remaining
	time.Sleep(150 * time.Millisecond)
	for _, want := range []string{"ok", "denied", "missing", "io", "unknown", "orphan", "size"} {
		t.Run(want, func(t *testing.T) {
			n := remaining
			var inject error
			switch want {
			case "denied":
				inject = syscall.ERROR_ACCESS_DENIED
			case "missing":
				inject = syscall.ERROR_FILE_NOT_FOUND
			case "io":
				inject = syscall.Errno(1117)
			case "unknown":
				inject = errors.New("unclassified")
			case "orphan":
				n = 1
			case "size":
				f, e := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
				if e != nil {
					t.Fatal(e)
				}
				_, e = f.WriteString("y")
				ce := f.Close()
				if e != nil || ce != nil {
					t.Fatal(e, ce)
				}
			}
			var b os.FileInfo
			var err error
			if inject != nil {
				err = &os.PathError{Op: "stat", Path: "fixture", Err: inject}
			} else {
				b, err = os.Stat(p)
			}
			got := classifyWriter(a, b, err, n)
			next := 0
			dir := t.TempDir()
			if got == "ok" {
				cmd := exec.Command(os.Args[0], "-test.run=^TestNextMarker$")
				cmd.Dir = dir
				cmd.Env = []string{"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "P241_MARK=1"}
				if e := cmd.Run(); e != nil {
					t.Fatal(e)
				}
			}
			if _, e := os.Stat(filepath.Join(dir, "started")); e == nil {
				next++
			} else if !os.IsNotExist(e) {
				t.Fatal(e)
			}
			after := "unavailable"
			if b != nil {
				after = fmt.Sprintf("%d@%s", b.Size(), b.ModTime().Format(time.RFC3339Nano))
			}
			t.Logf("before=%d@%s after=%s err=%v jobs=%d got=%s stop=%t next=%d", a.Size(), a.ModTime().Format(time.RFC3339Nano), after, err, n, got, got != "ok", next)
			if got != want || (next == 1) != (want == "ok") {
				t.Fatal("unexpected decision")
			}
		})
	}
}
func TestNextMarker(t *testing.T) {
	if os.Getenv("P241_MARK") == "1" {
		if e := os.WriteFile("started", []byte("1"), 0600); e != nil {
			t.Fatal(e)
		}
	}
}

func TestUnconfirmedStop(t *testing.T) {
	runErr := errors.New("runner")
	denied := errors.New("cannot terminate")
	query := errors.New("count unknown")
	for _, x := range []struct {
		name        string
		kill, count error
	}{
		{"kill", denied, nil}, {"query", nil, query}, {"both", denied, query},
	} {
		t.Run(x.name, func(t *testing.T) {
			ops := jobControl{func(uintptr) (int, error) { return 0, x.count }, func(uintptr) error { return x.kill }}
			_, err := ops.settle(1, runErr, time.Now(), 0)
			if !errors.Is(err, ErrStopUnconfirmed) || !errors.Is(err, runErr) || x.kill != nil && !errors.Is(err, x.kill) || x.count != nil && !errors.Is(err, x.count) {
				t.Fatal(err)
			}
		})
	}
	// A query failure cannot be mistaken for grace expiry.
	calls := 0
	ops := jobControl{func(uintptr) (int, error) {
		calls++
		if calls == 1 {
			return -1, query
		}
		return 0, nil
	}, func(uintptr) error { return nil }}
	err, stuck := ops.settle(1, nil, time.Now(), time.Second)
	if !errors.Is(err, query) || stuck != nil {
		t.Fatal(err, stuck)
	}
}

func TestShutdownDeadline(t *testing.T) {
	ops := jobControl{count: func(uintptr) (int, error) { return 1, nil }}
	if n, err := ops.wait(1, time.Now().Add(-time.Millisecond)); n != 1 || err == nil {
		t.Fatal(n, err)
	}
	ops.count = func(uintptr) (int, error) { return 0, nil }
	if n, err := ops.wait(1, time.Now()); n != 0 || err != nil {
		t.Fatal(n, err)
	}
}
