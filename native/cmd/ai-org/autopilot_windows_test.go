package main

import (
	"ai-org/native/extensions/autopilot"
	"ai-org/native/extensions/relay"
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// writeSchedule allows one case at any time, and returns the schedule.
func writeSchedule(t *testing.T, folder, id, project string) []byte {
	t.Helper()
	check(t, os.WriteFile(filepath.Join(folder, "limits.json"), []byte(`{"windows":[{"start":"00:00","end":"12:00","mode":"watch"},{"start":"12:00","end":"00:00","mode":"watch"}]}`), 0600))
	schedule, _ := json.Marshal(map[string]any{"entries": []any{map[string]any{"case": id, "project": project, "task": "confidential"}}})
	check(t, os.WriteFile(filepath.Join(folder, "schedule.json"), schedule, 0600))
	return schedule
}

func TestAutopilotDryRun(t *testing.T) {
	id, _ := setup(t)
	dir := t.TempDir()
	check(t, exec.Command("git", "init", "-q", dir).Run())
	root := os.Getenv("AI_ORG_DATA")
	folder := filepath.Join(root, "autopilot")
	check(t, os.Mkdir(folder, 0700))
	schedule := writeSchedule(t, folder, id, dir)
	preview := func(want string) {
		var buf bytes.Buffer
		check(t, run([]string{"autopilot", "tick", "--dry-run"}, &buf))
		if !strings.Contains(buf.String(), want) || strings.Contains(buf.String(), "confidential") {
			t.Fatal(buf.String())
		}
	}
	preview("no_candidate")
	check(t, os.WriteFile(filepath.Join(dir, ".ai-org.json"), []byte(`{"case":"`+id+`"}`), 0600))
	preview("no_candidate") // The registration is still untracked.
	git := func(args ...string) {
		t.Helper()
		check(t, exec.Command("git", append([]string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + filepath.Join(dir, "no-hooks")}, args...)...).Run())
	}
	git("add", ".ai-org.json")
	git("commit", "-q", "-m", "register")
	preview("would_run")
	t.Run("BoundRelay", func(t *testing.T) { checkRelayBinding(t, dir, id) })
	r, e := os.OpenRoot(folder)
	check(t, e)
	defer r.Close()
	// These parts only read the project. Each has a store of its own, so they run together.
	part := func(t *testing.T) (string, string, *os.Root) {
		t.Helper()
		t.Parallel()
		root := t.TempDir()
		sampleCases(t, root)
		folder := filepath.Join(root, "autopilot")
		check(t, os.Mkdir(folder, 0700))
		writeSchedule(t, folder, id, dir)
		r, e := os.OpenRoot(folder)
		check(t, e)
		t.Cleanup(func() { r.Close() })
		return root, folder, r
	}
	// Both journals must agree. A clean slate keeps the later cases eligible.
	records := func(t *testing.T, r *os.Root, starts, ends int, held bool) {
		t.Helper()
		folder := r.Name()
		root := filepath.Dir(folder)
		mirror := filepath.Join(root, "cases", id, "autopilot.jsonl")
		var rows []byte
		names, e := filepath.Glob(filepath.Join(folder, "runs", "*.jsonl"))
		check(t, e)
		for _, name := range names {
			b, e := os.ReadFile(name)
			check(t, e)
			rows = append(rows, b...)
		}
		copied, e := os.ReadFile(mirror)
		if e != nil && !os.IsNotExist(e) || !bytes.Equal(rows, copied) {
			t.Fatal("journals differ", e)
		}
		text := string(rows)
		if strings.Count(text, `"event":"start"`) != starts || strings.Count(text, `"event":"end"`) != ends || strings.Contains(text, "confidential") {
			t.Fatal(text)
		}
		if ends == 1 && strings.Contains(text, `"hold":true`) != held || starts == 1 && strings.Count(text, `"project":`) != 1 {
			t.Fatal(text)
		}
		if _, e = os.Stat(filepath.Join(folder, "holds", id+".json")); (e == nil) != held {
			t.Fatal("hold", e)
		}
		if held {
			// A held case must not be selected again by the same schedule.
			d, _, e := selectCandidate(r, filepath.Join(root, "cases"))
			if e != nil || d.Action == "would_run" {
				t.Fatal("restarted", d, e)
			}
		}
		for _, name := range []string{"holds", "runs", "results"} {
			check(t, os.RemoveAll(filepath.Join(folder, name)))
		}
		if e = os.Remove(mirror); e != nil && !os.IsNotExist(e) {
			t.Fatal(e)
		}
	}
	t.Run("Parts", func(t *testing.T) {
		t.Run("Monitor", func(t *testing.T) {
			root, _, r := part(t)
			for _, mode := range []string{"ok", "stop", "hold", "swap", "cancel", "exit"} {
				t.Run("Monitor-"+mode, func(t *testing.T) {
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					calls := 0
					err := stageReserved(ctx, r, filepath.Join(root, "cases"), func(i, m string, n int) bool { return i == id && m == "watch" && n > 0 },
						func(c context.Context, i, m string, n int) error {
							calls++
							scenario := "process-stop"
							if mode == "ok" || mode == "exit" {
								scenario = "process-" + mode
							}
							reply, e := queueProcess(t, c, scenario, relay.Target{Step: "implement"}, "fixture go scheduled result", func() {
								switch mode {
								case "stop":
									check(t, r.WriteFile("STOP", nil, 0600))
								case "hold":
									check(t, r.MkdirAll("holds", 0700))
									check(t, r.WriteFile("holds/"+id+".json", nil, 0600))
								case "swap":
									check(t, r.Rename("LOCK", "LOCK.old"))
									check(t, r.WriteFile("LOCK", []byte("other"), 0600))
								case "cancel":
									cancel()
								}
							})
							if _, stat := r.Stat("LOCK"); stat != nil {
								t.Fatal("released before child returned")
							}
							if mode == "ok" && !strings.Contains(reply, "READY_FOR_REVIEW result") {
								t.Fatal("missing reply")
							}
							return e
						})
					switch mode {
					case "stop":
						check(t, r.Remove("STOP"))
					case "swap":
						b, e := r.ReadFile("LOCK")
						if e != nil || string(b) != "other" {
							t.Fatal("lost replacement")
						}
						check(t, r.Remove("LOCK"))
						check(t, r.Remove("LOCK.old"))
					}
					if _, e := r.Stat("LOCK"); !os.IsNotExist(e) || calls != 1 || (err == nil) != (mode == "ok") {
						t.Fatal(calls, err, e)
					}
					ends := 1
					if mode == "swap" { // The replaced reservation is not written for.
						ends = 0
					}
					records(t, r, 1, ends, mode != "ok")
				})
			}
		})
		t.Run("Owned", func(t *testing.T) {
			root, folder, r := part(t)
			for _, mode := range []string{"normal", "stopped", "swapped", "release-failure", "revoked"} {
				t.Run("Owned-"+mode, func(t *testing.T) {
					cases := filepath.Join(root, "cases")
					lock := filepath.Join(folder, "LOCK")
					swap := func() { check(t, os.Rename(lock, lock+".old")); check(t, os.WriteFile(lock, []byte("other"), 0600)) }
					permits, sent := 0, 0
					err := stageReserved(context.Background(), r, cases, func(i, m string, n int) bool {
						permits++
						if permits == 2 {
							d, _, err := selectCandidate(r, cases)
							check(t, err)
							if d.Action != "none" || d.Why != "lock" {
								t.Fatal(d)
							}
							switch mode {
							case "stopped":
								check(t, r.WriteFile("STOP", nil, 0600))
							case "swapped":
								swap()
							case "revoked":
								return false
							}
						}
						return i == id && m == "watch" && n > 0
					}, func(context.Context, string, string, int) error {
						sent++
						if mode == "release-failure" {
							swap()
						}
						return nil
					})
					if mode == "stopped" {
						check(t, r.Remove("STOP"))
					}
					if mode == "swapped" || mode == "release-failure" {
						b, e := r.ReadFile("LOCK")
						if e != nil || string(b) != "other" {
							t.Fatal("foreign lock lost")
						}
						check(t, r.Remove("LOCK"))
						check(t, r.Remove("LOCK.old"))
					}
					if _, e := os.Stat(lock); !os.IsNotExist(e) {
						t.Fatal("lock remains")
					}
					want := 0
					if mode == "normal" || mode == "release-failure" {
						want = 1
					}
					if (err == nil) != (mode == "normal") || sent != want || permits != 2 {
						t.Fatal(err, sent, permits)
					}
					ends := 0
					if mode == "normal" {
						ends = 1
					}
					records(t, r, want, ends, mode == "release-failure")
				})
			}
		})
		t.Run("Stage", func(t *testing.T) {
			root, folder, r := part(t)
			for _, scenario := range []string{"normal", "revoked", "stop-at-reservation", "stop-at-permit", "cancel"} {
				t.Run("Stage-"+scenario, func(t *testing.T) {
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					stop := filepath.Join(folder, "STOP")
					flag := filepath.Join(t.TempDir(), "reservation")
					sent, checks, releases := 0, 0, 0
					err := stageCandidate(ctx, r, filepath.Join(root, "cases"), func() (func() error, error) {
						f, e := os.OpenFile(flag, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
						if e != nil {
							return nil, e
						}
						check(t, f.Close())
						if scenario == "stop-at-reservation" {
							check(t, os.WriteFile(stop, nil, 0600))
						}
						if scenario == "cancel" {
							cancel()
						}
						return func() error { releases++; return os.Remove(flag) }, nil
					},
						func(i, m string, n int) bool {
							checks++
							if checks == 2 && scenario == "stop-at-permit" {
								check(t, os.WriteFile(stop, nil, 0600))
							}
							return i == id && m == "watch" && n > 0 && !(checks == 2 && scenario == "revoked")
						},
						func(c context.Context, i, m string, n int) error {
							sent++
							_, e := os.Stat(flag)
							check(t, e)
							return c.Err()
						})
					if _, e := os.Stat(flag); !os.IsNotExist(e) || releases != 1 {
						t.Fatal("release", e, releases)
					}
					if strings.HasPrefix(scenario, "stop-") {
						check(t, os.Remove(stop))
					}
					if scenario == "normal" {
						if err != nil || sent != 1 || checks != 2 {
							t.Fatal(err, sent, checks)
						}
					} else if err == nil || sent != 0 {
						t.Fatal(err, sent)
					}
				})
			}
		})
	})

	for _, change := range []bool{false, true} {
		d, recheck, e := selectCandidate(r, filepath.Join(root, "cases"))
		check(t, e)
		if d.Action != "would_run" {
			t.Fatal(d)
		}
		if change {
			git("switch", "-q", "-c", "other")
		}
		d = autopilot.Confirm(d, recheck)
		if change && (d.Why != "git_changed" || d.Action != "none") || !change && d.Action != "would_run" {
			t.Fatal(d)
		}
	}
	caseDir := filepath.Join(root, "cases", id)
	if _, e := os.Stat(filepath.Join(caseDir, ".editing")); !os.IsNotExist(e) {
		t.Fatal("dry run wrote editing state")
	}
	relay := filepath.Join(caseDir, "relay")
	check(t, os.Mkdir(relay, 0700))
	cases := filepath.Dir(caseDir)
	selectCheck := func() func() {
		t.Helper()
		d, recheck, err := selectCandidate(r, cases)
		check(t, err)
		if d.Action != "would_run" || d.Case != id {
			t.Fatal(d)
		}
		return func() {
			t.Helper()
			got := autopilot.Confirm(d, recheck)
			if got.Action != "none" || got.Why != "blocked" || got.Case != id {
				t.Fatal(got)
			}
		}
	}
	holds := filepath.Join(folder, "holds")
	t.Run("ScheduleRevoked", func(t *testing.T) {
		blocked := selectCheck()
		check(t, r.WriteFile("schedule.json", []byte(`{"entries":[]}`), 0600))
		blocked()
		check(t, r.WriteFile("schedule.json", schedule, 0600))
	})
	continuousLock := filepath.Join(folder, "continuous-"+id+".lock")
	for _, path := range []string{
		continuousLock,
		filepath.Join(folder, "STOP"), filepath.Join(folder, "LOCK"), holds,
		filepath.Join(holds, id+".json"), filepath.Join(relay, "STOP"),
		filepath.Join(relay, "PENDING"), filepath.Join(relay, "RUNNING"),
	} {
		t.Run(filepath.Base(path), func(t *testing.T) {
			blocked := selectCheck()
			check(t, os.MkdirAll(filepath.Dir(path), 0700))
			check(t, os.WriteFile(path, []byte("test"), 0600))
			blocked()
			if filepath.Dir(path) == relay || path == continuousLock {
				preview("no_candidate")
			}
			check(t, os.Remove(path))
		})
	}
	blocked := selectCheck()
	store, e := casestore.Open(cases, id)
	check(t, e)
	m := editing.New(store)
	_, e = m.RequestPause()
	check(t, e)
	blocked()
	status, e := m.Observe()
	check(t, e)
	_, e = m.Resume(*status.RequestID, "再開")
	check(t, e)
	status, e = m.Observe()
	check(t, e)
	if status.State != "active" || !status.Needs || status.Owner != nil {
		t.Fatal(status)
	}
	blocked()
	check(t, store.Close())
	control := filepath.Join(caseDir, ".editing", "work-control.json")
	check(t, os.Remove(control))
	blocked = selectCheck()
	check(t, os.WriteFile(control, []byte("{"), 0600))
	blocked()
	check(t, os.Remove(control))
	blocked = selectCheck()
	command(t, "start", id, "--agent", "Codex test")
	blocked()
	preview("no_candidate")
	if run([]string{"autopilot", "tick"}, &bytes.Buffer{}) == nil {
		t.Fatal("live enabled")
	}
}
func TestQueueLogNotPublic(t *testing.T) {
	id := "case-" + strings.Repeat("a", 32)
	for _, args := range [][]string{{"tick", "--queue", id, "--log"}, {"tick", "--log", "--queue", id}} {
		var out bytes.Buffer
		if autopilotCommand(args, &out) != autopilot.ErrBlocked || out.Len() != 0 {
			t.Fatal("public log request")
		}
	}
}
func TestAutopilotControls(t *testing.T) {
	id, _ := setup(t)
	folder := filepath.Join(os.Getenv("AI_ORG_DATA"), "autopilot")
	stop, hold := filepath.Join(folder, "STOP"), filepath.Join(folder, "holds", id+".json")
	do := func(want string, args ...string) {
		t.Helper()
		var out bytes.Buffer
		e := run(append([]string{"autopilot"}, args...), &out)
		if (e == nil) != (want != "") || strings.TrimSpace(out.String()) != want {
			t.Fatal(args, e, out.String())
		}
	}
	do(`{"relay_stops":[],"stopped":true}`, "stop") // Also creates the folder.
	check(t, os.MkdirAll(filepath.Dir(hold), 0700))
	check(t, os.WriteFile(hold, []byte(`{"case":"`+id+`"}`), 0600))
	t.Setenv("AI_ORG_AUTOPILOT_RUN", "run")
	do("", "resume")
	do("", "release-hold", "--case", id)
	do(`{"relay_stops":[],"stopped":true}`, "stop")
	t.Setenv("AI_ORG_AUTOPILOT_RUN", "")
	for _, args := range [][]string{{"stop", "x"}, {"resume", "--force"}, {"release-hold"}, {"release-hold", id}, {"release-hold", "--case", "../x"}, {"release-hold", "--case", id, "--note"}} {
		do("", args...)
	}
	for _, path := range []string{stop, hold} {
		_, e := os.Stat(path)
		check(t, e)
	}
	do(`{"relay_stops_cleared":[],"resumed":true}`, "resume")
	do("", "resume")
	do(`{"released":"`+id+`"}`, "release-hold", "--case", id, "--note", "確認")
	do("", "release-hold", "--case", id)
}

func TestAutopilotLimits(t *testing.T) {
	setup(t)
	folder := filepath.Join(os.Getenv("AI_ORG_DATA"), "autopilot")
	do := func(want string, args ...string) {
		t.Helper()
		var out bytes.Buffer
		e := run(append([]string{"autopilot", "limits"}, args...), &out)
		if (e == nil) != (want != "") || !strings.Contains(out.String(), want) || e != nil && out.Len() != 0 {
			t.Fatal(args, e, out.String())
		}
	}
	do(`"max_runs_per_day": 6`, "show")
	if _, e := os.Stat(folder); e == nil {
		t.Fatal("show created the folder")
	}
	do(`"mode": "watch"`, "set", "--window", "09:00-12:00:watch", "--window=22:00-06:00:unattended", "--max-reviews", "4")
	do(`"max_reviews": 4`, "show")
	for _, args := range [][]string{{}, {"show", "x"}, {"set"}, {"set", "x"}, {"set", "--run-minutes"}, {"set", "--run-minutes", "1"}, {"set", "--run-minutes", "9x"},
		{"set", "--other", "1"}, {"set", "--window", "9:00-12:00:watch"}, {"set", "--window", "09:00-12:00:"}, {"set", "--window", "09:00-12:00:watch", "--max-reviews", "0"}} {
		do("", args...)
	}
	t.Setenv("AI_ORG_AUTOPILOT_RUN", "run")
	do("", "set", "--max-reviews", "5")
	do(`"max_reviews": 4`, "show")
}

func TestAutopilotSchedule(t *testing.T) {
	id, other := setup(t)
	folder, project := filepath.Join(os.Getenv("AI_ORG_DATA"), "autopilot"), t.TempDir()
	do := func(ok bool, want string, args ...string) {
		t.Helper()
		var out bytes.Buffer
		e := run(append([]string{"autopilot", "schedule"}, args...), &out)
		if (e == nil) != ok || !strings.Contains(out.String(), want) || e != nil && out.Len() != 0 {
			t.Fatal(args, e, out.String())
		}
	}
	do(true, "[]", "list")
	do(false, "", "remove", "--case", id)
	file := filepath.Join(project, "file")
	check(t, os.WriteFile(file, nil, 0600))
	for _, args := range [][]string{{}, {"list", "x"}, {"list", "--case", id}, {"add"}, {"add", "--case", id}, {"add", "--project", project}, {"remove"}, {"remove", id}, {"remove", "--case", id, "--project", project},
		{"add", "--case", "case-" + strings.Repeat("f", 32), "--project", project}, {"add", "--case", "../x", "--project", project},
		{"add", "--case", id, "--project", filepath.Join(project, "none")}, {"add", "--case", id, "--project", file}} {
		do(false, "", args...)
	}
	if _, e := os.Stat(folder); e == nil {
		t.Fatal("a refused command created the folder")
	}
	do(false, "", "add", "--case", id, "--project", project, "--rounds", "6")
	do(false, "", "add", "--case", id, "--project", project, "--mode", "night")
	do(true, `"task":"続き"`, "add", "--case", id, "--project", project, "--task", "続き", "--mode", "watch", "--rounds", "2")
	do(true, `"task":null`, "add", "--case", other, "--project", project)
	do(true, `"rounds":2`, "list")
	t.Setenv("AI_ORG_AUTOPILOT_RUN", "run")
	do(false, "", "remove", "--case", id)
	do(false, "", "add", "--case", id, "--project", project)
	do(true, id, "list")
	t.Setenv("AI_ORG_AUTOPILOT_RUN", "")
	do(true, `{"removed":"`+id+`"}`, "remove", "--case", id)
	do(true, other, "list")
	do(false, "", "remove", "--case", id)
}
