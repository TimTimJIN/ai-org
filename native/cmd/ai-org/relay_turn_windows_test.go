package main

import (
	"ai-org/native/extensions/autopilot"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestFakeRelay is the relay program of TestRelayTurn. It calls no model.
func TestFakeRelay(t *testing.T) {
	mode := os.Getenv("AI_ORG_TEST_RELAY")
	if mode == "" {
		t.Skip("child process only")
	}
	args := flag.Args()
	value := func(name string) string { return args[slices.Index(args, name)+1] }
	id, result, data := value("--case"), value("--result-file"), os.Getenv("AI_ORG_DATA")
	put := func(path, text string) {
		if os.WriteFile(path, []byte(text), 0600) != nil {
			os.Exit(9)
		}
	}
	finish := func(outcome, kind string, code int) {
		b, _ := json.Marshal(map[string]any{"outcome": outcome, "kind": kind, "reason": "why " + kind, "run_id": "fake1", "run_dir": `C:\r`})
		put(result, string(b))
		if code >= 0 {
			os.Exit(code)
		}
	}
	cwd, _ := os.Getwd()
	if args[0] != "run" || !strings.EqualFold(cwd, value("--project")) || os.Getenv("AI_ORG_AUTOPILOT_RUN")+".json" != filepath.Base(result) || args[len(args)-1] != "--next" {
		os.Exit(8)
	}
	mark := filepath.Join(data, "cases", id, "relay", "RUNNING")
	occupy := func() {
		if os.MkdirAll(filepath.Dir(mark), 0700) != nil || run([]string{"start", "--case", id, "--agent", "Codex relay fake1", "--token-file", filepath.Join(data, "fake.token")}, io.Discard) != nil {
			os.Exit(7)
		}
		put(mark, `{"run":"fake1","pid":`+fmt.Sprint(os.Getpid())+`,"at":"`+time.Now().Format(time.RFC3339)+`"}`)
	}
	switch mode {
	case "done":
		// A working relay holds the case and its own mark for longer than a check.
		occupy()
		time.Sleep(600 * time.Millisecond)
		if e := errors.Join(os.Remove(mark), run([]string{"finish", "--case", id, "--token-file", filepath.Join(data, "fake.token"), "--status-unchanged"}, io.Discard)); e != nil {
			fmt.Println(e)
			os.Exit(6)
		}
		finish("done", "done", 0)
	case "stop-placed":
		put(filepath.Join(data, "autopilot", "STOP"), "{}")
		time.Sleep(600 * time.Millisecond)
		finish("done", "done", 0)
	case "time_limit", "usage_limit":
		finish("stopped", mode, 1)
	case "crash":
		fmt.Println("last words", os.Getenv("CLAUDE_CODE_OAUTH_TOKEN"))
		os.Exit(3)
	case "left":
		finish("started", "", -1)
		occupy()
		os.Exit(1)
	case "hang", "lock-lost":
		finish("started", "", -1)
		occupy()
		child := exec.Command(os.Args[0], "-test.run=^TestFakeRelay$", "run", "--case", id, "--result-file", result, "--project", cwd, "--next")
		child.Env = append(os.Environ(), "AI_ORG_TEST_RELAY=sleep")
		if child.Start() != nil {
			os.Exit(5)
		}
		put(filepath.Join(data, "child.pid"), fmt.Sprint(child.Process.Pid))
		if mode == "lock-lost" {
			put(filepath.Join(data, "autopilot", "LOCK"), "{}")
		}
		time.Sleep(time.Minute)
	case "sleep":
		time.Sleep(time.Minute)
	}
	os.Exit(4)
}

func TestRelayTurn(t *testing.T) {
	together(t)
	for _, x := range []struct {
		mode, kind string
		ok, held   bool
		notes      int
	}{
		{"done", "done", true, false, 0},
		{"stop-placed", "done", true, false, 0},
		{"time_limit", "time_limit", true, false, 0},
		{"usage_limit", "usage_limit", false, true, 0},
		{"crash", "crash", false, true, 0},
		{"left", "crash", false, true, 2},
		{"hang", "interrupted", false, true, 2},
		{"lock-lost", "", false, true, 0},
		{"no-program", "interrupted", false, true, 0},
	} {
		t.Run(x.mode, func(t *testing.T) {
			if apart(t) {
				return
			}
			id, _, cases, folder := scheduledFixture(t)
			data := os.Getenv("AI_ORG_DATA")
			t.Setenv("AI_ORG_TEST_RELAY", x.mode)
			r, e := os.OpenRoot(folder)
			check(t, e)
			defer r.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			pidFile := filepath.Join(data, "child.pid")
			if x.mode == "hang" {
				go func() {
					for ctx.Err() == nil {
						if b, _ := os.ReadFile(pidFile); len(b) != 0 {
							cancel()
						}
						time.Sleep(20 * time.Millisecond)
					}
				}()
			}
			if x.mode == "crash" {
				c, e := userToken()
				check(t, e)
				check(t, c.save(fakeToken, time.Now()))
			}
			program := os.Args[0]
			if x.mode == "no-program" {
				program = filepath.Join(data, "none.exe")
			}
			began := time.Now()
			d, e := turn(ctx, r, cases, func(string, string, int) bool { return true }, relaySink(r, cases, []string{program, "-test.run=^TestFakeRelay$"}))
			if (e == nil) != x.ok || d.Action != "ran" || x.mode != "lock-lost" && d.Why != x.kind || time.Since(began) > 30*time.Second {
				t.Fatal(d, e, time.Since(began))
			}
			exists := func(path string) bool { _, e := os.Stat(path); return e == nil }
			hold := filepath.Join(folder, "holds", id+".json")
			if exists(hold) != x.held {
				t.Fatal("hold", !x.held)
			}
			if b, e := os.ReadFile(pidFile); e == nil {
				if out, _ := exec.Command("tasklist", "/FI", "PID eq "+string(b), "/NH").Output(); bytes.Contains(out, b) {
					t.Fatal("grandchild survived")
				}
			}
			names, _ := filepath.Glob(filepath.Join(folder, "runs", "*.jsonl"))
			if len(names) != 1 {
				t.Fatal(names)
			}
			daily, e := os.ReadFile(names[0])
			check(t, e)
			results, _ := filepath.Glob(filepath.Join(folder, "results", "*"))
			if x.mode == "lock-lost" { // Not ours any more: keep the evidence, end nothing.
				if b, _ := os.ReadFile(filepath.Join(folder, "LOCK")); string(b) != "{}" || bytes.Contains(daily, []byte(`"end"`)) || len(results) != 1 || !exists(filepath.Join(cases, id, "relay", "RUNNING")) || !exists(filepath.Join(data, "fake.token")) {
					t.Fatal(string(b), string(daily), results)
				}
				return
			}
			if exists(filepath.Join(folder, "LOCK")) || len(results) != 0 || exists(filepath.Join(cases, id, "relay", "RUNNING")) {
				t.Fatal("left behind", results)
			}
			lines := bytes.Split(bytes.TrimSpace(daily), []byte("\n"))
			var end struct {
				Event, Kind, Reason string
				Hold                bool
				Notes               []string
				Relay               *string `json:"relay_run_id"`
				Exit                *int    `json:"exit_code"`
			}
			check(t, json.Unmarshal(lines[len(lines)-1], &end))
			named := x.mode != "crash" && x.mode != "no-program"
			killed := x.mode == "hang" || x.mode == "no-program"
			if len(lines) != 2 || end.Event != "end" || end.Kind != x.kind || end.Hold != x.held || len(end.Notes) != x.notes || (end.Relay != nil) != named || (end.Exit == nil) != killed {
				t.Fatal(string(daily))
			}
			if x.mode == "crash" && (!strings.Contains(end.Reason, "last words [token]") || bytes.Contains(daily, []byte("Zz9"))) {
				t.Fatal(end.Reason)
			}
			if x.held {
				b, _ := os.ReadFile(hold)
				if !strings.Contains(string(b), `"kind":"`+x.kind+`"`) {
					t.Fatal(string(b))
				}
			}
			if x.mode == "stop-placed" {
				return
			}
			// The next turn either may run the case again or finds it held.
			next, _, e := selectCandidate(r, cases)
			if e != nil || (next.Action == "would_run") == x.held {
				t.Fatal(next, e)
			}
		})
	}
	for _, relay := range [][]string{nil, {"relay.exe"}} {
		if _, e := relaySink(nil, "", relay)(autopilot.Decision{}, ""); e == nil {
			t.Error("accepted", relay)
		}
	}
}
