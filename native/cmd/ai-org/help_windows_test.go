package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestSessionUsage(t *testing.T) {
	t.Setenv("AI_ORG_DATA", "relative")
	for _, cmd := range []string{"", "report", "attention", "acceptance", "template", "intake", "batch", "preview", "allocate", "start", "status", "guard", "pause-ack", "finish"} {
		for _, flag := range []string{"-h", "--help"} {
			args := []string{flag}
			if cmd != "" {
				args = []string{cmd, flag}
			}
			var out bytes.Buffer
			if e := run(args, &out); e != nil || !strings.Contains(out.String(), "使い方: ai-org "+cmd) {
				t.Fatal(args, e)
			}
			if cmd != "" && cmd != "report" && cmd != "attention" && cmd != "acceptance" && cmd != "template" && cmd != "intake" && cmd != "batch" && cmd != "preview" && cmd != "allocate" && !strings.Contains(out.String(), "--token-file") {
				t.Fatal(cmd)
			}
		}
	}
	for _, args := range [][]string{nil, {"other", "--help"}, {"status", "--unknown"}, {"report", "--bad"},
		{"report", "--out", "--help"}, {"start", "--case", "abc", "--agent", "-h"},
		{"guard", "--case", "abc", "--help"}, {"guard", "--help", "--case", "abc"}, {"start", "--case", "abc"}, {"finish"}, {"pause-ack"}} {
		if !errors.Is(run(args, io.Discard), errArguments) {
			t.Fatal(args)
		}
	}
	if !errors.Is(run([]string{"status", "--help"}, brokenHelp{}), io.ErrClosedPipe) {
		t.Fatal("output error")
	}
}

type brokenHelp struct{}

func (brokenHelp) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestCommandExitCodes(t *testing.T) {
	if os.Getenv("TEST_SESSION_HELP") == "child" {
		os.Args = append([]string{os.Args[0]}, os.Args[3:]...)
		main()
		return
	}
	for _, tc := range []struct {
		args []string
		want int
	}{
		{[]string{"status", "--help"}, 0},
		{[]string{"status", "--unknown"}, 2},
		{[]string{"guard", "--case", "abc", "--help"}, 2},
		{[]string{"guard", "--case", "abc"}, 1},
	} {
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestCommandExitCodes$", "--"}, tc.args...)...)
		cmd.Env = append(os.Environ(), "TEST_SESSION_HELP=child", "AI_ORG_DATA=relative", "AI_ORG_TOKEN_FILE=")
		b, e := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.want || (tc.want == 0 && !bytes.Contains(b, []byte("使い方:"))) {
			t.Fatal(tc.args, e)
		}
	}
}
