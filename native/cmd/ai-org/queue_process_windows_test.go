package main

import (
	"ai-org/native/extensions/autopilot"
	"ai-org/native/extensions/relay"
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Only the child receives a scenario. No provider, workspace or inherited CLI
// configuration is needed to exercise real process exits and cancellation.
func TestQueueSyntheticChild(t *testing.T) {
	mode := os.Getenv("QUEUE_TEST_CHILD")
	if mode == "" {
		t.Skip("subprocess only")
	}
	prompt, e := io.ReadAll(io.LimitReader(os.Stdin, 8192))
	fields := strings.Fields(string(prompt))
	step := os.Getenv("QUEUE_TEST_STEP")
	if e != nil || len(fields) < 4 || (step != "implement" && step != "review") {
		t.Fatal("invalid fixture")
	}
	marker := "READY_FOR_REVIEW"
	if step == "review" {
		marker = "APPROVED"
	}
	fmt.Println("started", os.Getpid(), step)
	if mode == "process-interrupt" || mode == "process-review-interrupt" && step == "review" || stopDuringChild(mode, step) {
		time.Sleep(30 * time.Second)
		os.Exit(9)
	}
	if mode == "process-truncated" {
		fmt.Print("partial")
		os.Exit(0)
	}
	fmt.Println("sample")
	fmt.Println("RELAY:", marker, fields[3])
	if mode == "process-exit" || mode == "process-review-exit" && step == "review" {
		os.Exit(17)
	}
	os.Exit(0)
}

func stopDuringChild(mode, step string) bool {
	return mode == "process-stop" || mode == "process-review-stop" && step == "review"
}

func queueProcess(t *testing.T, ctx context.Context, mode string, target relay.Target, prompt string, stop func()) (string, error) {
	t.Helper()
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	child, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(child, exe, "-test.run=^TestQueueSyntheticChild$")
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "TEMP=" + cmd.Dir, "TMP=" + cmd.Dir, "PATH=" + cmd.Dir, "USERPROFILE=" + cmd.Dir, "LOCALAPPDATA=" + cmd.Dir, "QUEUE_TEST_CHILD=" + mode, "QUEUE_TEST_STEP=" + target.Step}
	cmd.Stdin = strings.NewReader(prompt)
	out, e := cmd.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	r := bufio.NewReader(out)
	line, err := r.ReadString('\n')
	started := err == nil && line == fmt.Sprintf("started %d %s\n", cmd.Process.Pid, target.Step)
	interrupt := mode == "process-interrupt" || mode == "process-review-interrupt" && target.Step == "review"
	if interrupt || !started {
		cancel()
	} else if stopDuringChild(mode, target.Step) {
		stop()
	}
	reply, readErr := io.ReadAll(r)
	waitErr := cmd.Wait()
	if !started || cmd.ProcessState == nil || child.Err() == context.DeadlineExceeded {
		t.Fatalf("child did not acknowledge %s", target.Step)
	}
	if stopDuringChild(mode, target.Step) && ctx.Err() != context.Canceled {
		t.Fatal("stop not propagated to child context")
	}
	if interrupt || stopDuringChild(mode, target.Step) {
		if waitErr == nil || cmd.ProcessState.Success() || len(reply) != 0 {
			t.Fatal("interruption failed")
		}
		return "", autopilot.ErrBlocked
	}
	if readErr != nil {
		t.Fatal(readErr)
	}
	if mode == "process-exit" || mode == "process-review-exit" && target.Step == "review" {
		if cmd.ProcessState.ExitCode() != 17 || !strings.Contains(string(reply), "RELAY:") {
			t.Fatal("missing reply before failed exit")
		}
		return "", autopilot.ErrBlocked
	}
	if waitErr != nil {
		t.Fatal(waitErr)
	}
	return string(reply), nil
}
