package autopilot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Only sample the calling test process. No real worker or relay is involved.
type processSample struct {
	WorkingSet uint64
	Handles    uint32
}

var (
	kernelResources = syscall.NewLazyDLL("kernel32.dll")
	readMemory      = kernelResources.NewProc("K32GetProcessMemoryInfo")
	readHandles     = kernelResources.NewProc("GetProcessHandleCount")
)

func sampleSelf(t *testing.T) processSample {
	t.Helper()
	h, err := syscall.GetCurrentProcess()
	if err != nil {
		t.Fatal(err)
	}
	var mem struct {
		Size, Faults  uint32
		Peak, Working uintptr
		Rest          [6]uintptr
	}
	mem.Size = uint32(unsafe.Sizeof(mem))

	var count uint32
	if ok, _, e := readMemory.Call(uintptr(h), uintptr(unsafe.Pointer(&mem)), uintptr(mem.Size)); ok == 0 {
		t.Fatal(e)
	}
	if ok, _, e := readHandles.Call(uintptr(h), uintptr(unsafe.Pointer(&count))); ok == 0 {
		t.Fatal(e)
	}
	if count == 0 || mem.Working == 0 {
		t.Fatal("empty resource sample")
	}
	return processSample{uint64(mem.Working), count}
}

type crashSample struct {
	ChildStart, ChildPending, ParentBefore, ParentAfter processSample
	KillToExitMicros, KillToBlockedMicros               int64
}

func TestIsolatedWorkerResources(t *testing.T) {
	const id = "case-1234567890abcdef1234567890abcdef"
	const item = "example"
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if len(os.Args) > 2 && os.Args[len(os.Args)-2] == "--resource-child" {
		dir := os.Args[len(os.Args)-1]
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		c := Continuous{Root: root, Case: id, Next: func(context.Context) (string, error) { return item, nil }}
		s := crashSample{ChildStart: sampleSelf(t)}
		c.Run = func(context.Context, string) error {
			b := Board{Revision: 1, Owner: "isolated", Pending: item, Items: []Work{{ID: item}}}
			if err := SaveBoard(dir, b.Owner, b); err != nil {
				return err
			}
			s.ChildPending = sampleSelf(t)
			if err := json.NewEncoder(os.Stdout).Encode(s); err != nil {
				return err
			}
			<-ctx.Done()
			return ctx.Err()
		}
		t.Fatal(c.Drain(ctx))
	}
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	before := sampleSelf(t)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestIsolatedWorkerResources$", "--", "--resource-child", dir)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	var s crashSample
	if err = json.NewDecoder(out).Decode(&s); err != nil {
		t.Fatal(err)
	}
	s.ParentBefore = before
	if s.ChildPending.Handles == 0 || s.ChildStart.WorkingSet == 0 {
		t.Fatal("missing child sample")
	}
	saved, err := os.ReadFile(boardPath(dir, 1))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err = cmd.Wait(); err == nil || ctx.Err() != nil {
		t.Fatal("expected isolated termination")
	}
	s.KillToExitMicros = time.Since(start).Microseconds()
	c := Continuous{Root: root, Case: id, Next: func(context.Context) (string, error) { t.Fatal("replayed"); return "", nil }, Run: func(context.Context, string) error { t.Fatal("duplicate"); return nil }}
	if !errors.Is(c.Drain(ctx), ErrBlocked) {
		t.Fatal("unsafe restart")
	}
	b, err := LoadBoard(dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	next, err := b.Select("isolated", time.Now())
	if err != nil || next.ID != item || next.Action != "reconcile" {
		t.Fatal(next, err)
	}
	s.KillToBlockedMicros = time.Since(start).Microseconds()
	after, err := os.ReadFile(boardPath(dir, 1))
	if err != nil || !bytes.Equal(saved, after) || !present(root, "continuous-"+id+".lock") {
		t.Fatal("lost checkpoint or lock")
	}
	if _, err = os.Lstat(boardPath(dir, 2)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected revision")
	}
	s.ParentAfter = sampleSelf(t)
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("resource-sample %s", data)
}
