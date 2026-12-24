package relay

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Simulate a process disappearing during either delivery. All endpoints are
// local fakes. This tests the receipt, not the caller's case lock.
func TestPendingProcessExit(t *testing.T) {
	o := Options{Implementer: "codex", MaxReviews: 2, MaxInputChars: 5000}
	if len(os.Args) == 3 && os.Args[1] == "-test.run=^TestPendingProcessExit$" && (os.Args[2] == "implement" || os.Args[2] == "review") {
		step := os.Args[2]
		dir, err := os.OpenRoot(".")
		if err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
		send := func(_ context.Context, target Target, prompt string) (string, error) {
			id := strings.Fields(prompt)[3]
			if target.Step == step {
				fmt.Println(target.Step, target.Endpoint, id)
				var b [1]byte
				if _, err := io.ReadFull(os.Stdin, b[:]); err != nil || b[0] != '!' {
					return "", ErrStopped
				}
				os.Exit(41)
			}
			return "synthetic\nRELAY: READY_FOR_REVIEW " + id, nil
		}
		Run(t.Context(), dir, o, "synthetic", map[string]Send{"codex": send, "claude-code": send})
		t.Fatal("child returned")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{"implement", "review"} {
		for _, method := range []string{"exit", "kill"} {
			t.Run(step+"/"+method, func(t *testing.T) {
				path := t.TempDir()
				dir, err := os.OpenRoot(path)
				if err != nil {
					t.Fatal(err)
				}
				defer dir.Close()
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, exe, "-test.run=^TestPendingProcessExit$", step)
				cmd.Dir = path
				cmd.Env = []string{}
				out, err := cmd.StdoutPipe()
				if err != nil {
					t.Fatal(err)
				}
				in, err := cmd.StdinPipe()
				if err != nil {
					t.Fatal(err)
				}
				if err = cmd.Start(); err != nil {
					t.Fatal(err)
				}
				defer func() {
					if cmd.ProcessState == nil {
						cancel()
						_ = cmd.Wait()
					}
				}()
				line, err := bufio.NewReader(out).ReadString('\n')
				fields := strings.Fields(line)
				if err != nil || len(fields) != 3 || fields[0] != step {
					t.Fatal("child did not reach fake send", err)
				}
				check := func() {
					t.Helper()
					send := func(context.Context, Target, string) (string, error) {
						t.Fatal("duplicate delivery")
						return "", ErrStopped
					}
					r, err := Run(ctx, dir, o, "other", map[string]Send{"codex": send, "claude-code": send})
					if err != ErrPending || r != (Result{}) {
						t.Fatal("retry was not blocked", err)
					}
					b, err := dir.ReadFile(pending)
					if err != nil || string(b) != line {
						t.Fatal("receipt changed", err)
					}
				}
				check()
				if method == "kill" {
					if err = cmd.Process.Kill(); err != nil {
						t.Fatal(err)
					}
				} else if _, err = in.Write([]byte("!")); err != nil {
					t.Fatal(err)
				}
				var exit *exec.ExitError
				if err = cmd.Wait(); !errors.As(err, &exit) || ctx.Err() != nil || (method == "exit" && exit.ExitCode() != 41) || (method == "kill" && exit.ExitCode() == 41) {
					t.Fatal("unexpected exit", err)
				}
				check()
			})
		}
	}
}
