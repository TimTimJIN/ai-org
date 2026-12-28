package dev

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func probeEnv(root string) []string {
	return []string{"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "TEMP=" + root, "TMP=" + root}
}

func TestProbeSleeper(t *testing.T) {
	if os.Getenv(diagnosticMarker) != "1" {
		return
	}
	if err := os.WriteFile("child.pid", []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(12 * time.Second)
}
func TestProbeSupervisor(t *testing.T) {
	if os.Getenv("AIORG_TEST_SUPERVISOR") != "yes" {
		return
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	err = RunDiagnostic(context.Background(), dir, "version", []string{os.Args[0], "-test.run=^TestProbeSleeper$"}, probeEnv(dir), io.Discard, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
}
func TestSupervisorCrash(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestProbeSupervisor$")
	cmd.Dir = dir
	cmd.Env = append(probeEnv(dir), "AIORG_TEST_SUPERVISOR=yes")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	var pid int
	until := time.Now().Add(5 * time.Second)
	for pid == 0 && time.Now().Before(until) {
		b, _ := os.ReadFile(filepath.Join(dir, "child.pid"))
		pid, _ = strconv.Atoi(string(b))
		time.Sleep(10 * time.Millisecond)
	}
	if pid <= 0 {
		t.Fatal("probe not started")
	}
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(h)
	if n, e := syscall.WaitForSingleObject(h, 0); e != nil || n != syscall.WAIT_TIMEOUT {
		t.Fatal("child exited early")
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if n, e := syscall.WaitForSingleObject(h, 5000); e != nil || n != syscall.WAIT_OBJECT_0 {
		t.Fatal("orphan", n, e)
	}
	// Never infer permission to take over the original reservation.
	if RunDiagnostic(context.Background(), dir, "version", []string{os.Args[0], "-test.run=^TestBoundedDiagnosticChild$"}, probeEnv(dir), io.Discard, time.Second) == nil {
		t.Fatal("stale reservation reused")
	}
}

func TestProbeLimitParent(t *testing.T) {
	if os.Getenv("AIORG_LIMIT_TEST") != "yes" {
		return
	}
	var children []*exec.Cmd
	defer func() {
		for _, cmd := range children {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	for slot := 2; slot <= 17; slot++ {
		cmd := exec.Command(os.Args[0], "-test.run=^TestLimitSleeper$")
		cmd.Env = []string{"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "AIORG_SLOT=" + strconv.Itoa(slot)}
		err := cmd.Start()
		if err == nil {
			children = append(children, cmd)
		}
		if slot <= 16 && err != nil {
			t.Fatal(slot, err)
		}
		if slot == 17 && err == nil {
			t.Fatal("17th process started")
		}
	}
}
func TestLimitSleeper(t *testing.T) {
	if os.Getenv("AIORG_SLOT") != "" {
		time.Sleep(10 * time.Second)
	}
}
func TestDiagnosticJobLimit(t *testing.T) {
	if testing.Short() {
		return
	}
	dir := t.TempDir()
	env := append(probeEnv(dir), "AIORG_LIMIT_TEST=yes")
	err := RunDiagnostic(context.Background(), dir, "version", []string{os.Args[0], "-test.run=^TestProbeLimitParent$"}, env, io.Discard, 9*time.Second)
	if err != nil {
		t.Fatal("job boundary:", err)
	}
}

func TestJobFlags(t *testing.T) {
	for _, limit := range []uint32{0, 16} {
		job, err := newJob(limit)
		if err != nil {
			t.Fatal(err)
		}
		defer syscall.CloseHandle(syscall.Handle(job))
		var actual extendedLimits
		ok, _, err := queryJob.Call(job, 9, uintptr(unsafe.Pointer(&actual)), unsafe.Sizeof(actual), 0)
		if ok == 0 {
			t.Fatal(err)
		}
		// KILL_ON_JOB_CLOSE, no explicit or silent breakaway.
		if actual.basic.flags&0x3800 != 0x2000 || actual.basic.count != limit {
			t.Fatal(actual.basic)
		}
	}
}
