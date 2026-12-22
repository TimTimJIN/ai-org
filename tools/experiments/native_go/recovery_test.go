package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Exercise process termination, not power loss. Partial writes stay in
// uniquely named staging files and must never become the active record.
func TestCrashRecovery(t *testing.T) {
	fixture(t)
	exe, err := os.Executable()
	must(err)
	points := 0
	for idx, op := range []string{"acquire", "request_pause", "acknowledge_pause", "resume", "confirm_direction", "release"} {
		for _, point := range []string{"partial", "before", "after"} {
			if op == "release" && point == "partial" {
				continue
			}
			putFile("owner", nil)
			putFile("control", nil)
			rid := randomHex(16)
			args := map[string]string{"agent": "trial", "request_id": rid, "direction": "再開"}
			steps := []string{"acquire", "request_pause", "acknowledge_pause", "resume", "confirm_direction", "release"}
			for _, name := range steps[:idx] {
				r := step(request{Op: name, Args: args, Fresh: rid})
				if r["error"] != nil {
					t.Fatal("setup", name, r["error"])
				}
				if name == "acquire" {
					args["token"] = r["token"].(string)
				}
			}
			file := "control.json"
			if op == "acquire" || op == "release" {
				file = "owner.json"
			}
			old := read(file)
			staged, err := filepath.Glob("stage-*.tmp")
			must(err)
			q := request{Op: op, Args: args, Crash: point, Fresh: rid}
			line, e := json.Marshal(q)
			must(e)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestWorker$")
			cmd.Env = append(os.Environ(), "AI_ORG_SYNTHETIC_WORKER=yes")
			cmd.Stdin = bytes.NewReader(append(line, '\n'))
			err = cmd.Run()
			cancel()
			if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 77 {
				t.Fatal(op, point, err)
			}
			current := read(file)
			if (point == "after") == bytes.Equal(old, current) {
				t.Fatal("publication", op, point)
			}
			// A fresh process must be able to take the gate and read the state.
			restarted := exec.Command(exe, "-test.run=^TestWorker$")
			restarted.Env = cmd.Env
			restarted.Stdin = bytes.NewBufferString("{\"op\":\"view\"}\n")
			reply, e := restarted.Output()
			must(e)
			decoded, f := pyLoads(bytes.SplitN(reply, []byte("\n"), 2)[0])
			if f != nil || decoded.(object)["error"] != nil {
				t.Fatal("restart", op, point)
			}
			if point != "after" {
				q.Crash = ""
				if r := step(q); r["error"] != nil {
					t.Fatal("retry", op, point, r["error"])
				}
			} else {
				if op == "release" && current != nil {
					t.Fatal("release left owner")
				}
				q.Crash = ""
				repeat := step(q)
				// Confirmation is deliberately idempotent for this claim.
				if op == "confirm_direction" && repeat["error"] != nil ||
					op != "confirm_direction" && repeat["error"] != "value" ||
					!bytes.Equal(current, read(file)) {
					t.Fatal("unexpected replay", op, repeat["error"])
				}
			}
			remaining, err := filepath.Glob("stage-*.tmp")
			must(err)
			want := len(staged)
			if point != "after" && op != "release" {
				want++
			}
			if len(remaining) != want {
				t.Fatal("unexpected staging files", op, point, len(remaining), want)
			}
			points++
		}
	}
	if points != 17 {
		t.Fatal(points)
	}
	t.Log("17 process exits, publication and restart verified")
}
