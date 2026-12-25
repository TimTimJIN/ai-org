package autopilot

import (
	"ai-org/native/extensions/relay"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestNativeQueueHost(t *testing.T) {
	for _, mode := range []string{"lost-end", "changed-start", "duplicate-end", "late-start", "rollback", "overtime", "shortened", "drain", "between", "schedule", "complete", "busy", "stop", "stop-before-launch", "stop-during", "cancel", "missing", "wrong", "uncertain", "replaced", "reentry"} {
		t.Run(mode, func(t *testing.T) {
			open := func() *os.Root {
				r, e := os.OpenRoot(t.TempDir())
				if e != nil {
					t.Fatal(e)
				}
				t.Cleanup(func() { r.Close() })
				return r
			}
			root, cases, transport := open(), open(), open()
			if e := cases.Mkdir(a, 0700); e != nil {
				t.Fatal(e)
			}
			put := func(name, data string) {
				if err := root.WriteFile(name, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			at := time.Date(2026, 12, 23, 2, 0, 0, 0, time.Local)
			tasks := `{"case":"` + a + `","project":"fixture","steps":[{"id":"one","task":"first sample"},{"id":"two","task":"second sample"}]}`
			base := "queue-" + a
			put(base+".json", tasks)
			put(base+".state.json", fmt.Sprintf(`{"next":0,"pending":"","digest":"%x"}`, sha256.Sum256([]byte(tasks))))
			if mode == "busy" {
				put("LOCK", "other")
			}
			if mode == "stop" {
				put("STOP", "")
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls, sent := 0, 0
			host := QueueHost{Root: root, Cases: cases, Case: a, Now: func() time.Time { return at }, Ready: func(dir string) bool {
				if mode == "between" && calls == 1 && !present(root, "LOCK") {
					put("STOP", "")
				}
				if (mode == "late-start" || mode == "shortened") && calls == 0 && present(root, "runs/2026-12-23.jsonl") {
					offset := 59
					if mode == "late-start" {
						offset = 60
					}
					at = time.Date(2026, 12, 23, 2, offset, 0, 0, time.Local)
				}
				if mode == "schedule" && present(root, "runs/2026-12-23.jsonl") {
					put("schedule.json", `{"entries":[{"case":"`+a+`","project":"fixture"}]}`)
				}
				if mode == "stop-before-launch" && present(root, "runs/2026-12-23.jsonl") {
					put("STOP", "")
				}
				if calls == 1 && present(root, base+".state.json.committing") && (mode == "lost-end" || mode == "changed-start" || mode == "duplicate-end") {
					path := a + "/" + caseJournal
					data, err := cases.ReadFile(path)
					if err != nil || strings.Count(string(data), "\n") != 2 {
						t.Fatal("missing fixture", err)
					}
					lines := strings.Split(string(data), "\n")
					switch mode {
					case "lost-end":
						lines[1] = ""
					case "changed-start":
						lines[0] = strings.Replace(lines[0], "fixture", "another", 1)
					case "duplicate-end":
						lines = append(lines, lines[1], "")
					}
					if err = cases.WriteFile(path, []byte(strings.Join(lines, "\n")), 0600); err != nil {
						t.Fatal(err)
					}
				}
				return dir == "fixture"
			}}
			host.Run = func(ctx context.Context, job Invocation) (string, error) {
				calls++
				if mode == "shortened" && calls == 1 {
					deadline, ok := ctx.Deadline()
					if !ok || time.Until(deadline) > time.Minute || time.Until(deadline) <= 0 {
						t.Fatal("reservation ignored")
					}
				}
				if job.Case != a || job.Project != "fixture" || job.Minutes != 60 || job.TurnMinutes != 30 || job.Task != []string{"first sample", "second sample"}[calls-1] {
					t.Fatal(job)
				}
				if mode == "reentry" {
					if _, e := host.Execute(ctx); e == nil {
						t.Fatal("recursive admission")
					}
				}
				send := func(ctx context.Context, target relay.Target, prompt string) (string, error) {
					sent++
					if mode == "uncertain" {
						return "", fmt.Errorf("no reply")
					}
					marker := "READY_FOR_REVIEW"
					if target.Step == "review" {
						marker = "APPROVED"
					}
					return "sample\nRELAY: " + marker + " " + strings.Fields(prompt)[3], nil
				}
				result, err := relay.Run(ctx, transport, relay.Options{Implementer: "codex", MaxReviews: job.MaxReviews, MaxInputChars: 5000}, job.Task, map[string]relay.Send{"codex": send, "claude-code": send})
				if err != nil || !result.Approved {
					return "", ErrBlocked
				}
				if mode != "shortened" {
					at = at.Add(time.Minute)
				}
				switch mode {
				case "rollback":
					at = at.Add(-2 * time.Minute)
				case "overtime":
					at = at.Add(time.Hour)
				case "cancel":
					cancel()
				case "stop-during":
					put("STOP", "")
				case "missing":
					return "receipt", nil
				case "replaced":
					put("LOCK", "foreign")
				}
				if err := os.WriteFile(job.ResultPath, []byte(`{"kind":"done","outcome":"done","run_id":"receipt"}`), 0600); err != nil {
					t.Fatal(err)
				}
				if mode == "wrong" {
					return "different", nil
				}
				return "receipt", nil
			}
			if mode == "drain" || mode == "between" {
				n, e := host.Drain(ctx)
				if mode == "drain" {
					if n != 2 || e != nil || sent != 4 {
						t.Fatal(n, e, sent)
					}
					if more, err := host.Drain(ctx); more != 0 || err != nil || calls != 2 {
						t.Fatal(more, err, calls)
					}
				} else if n != 1 || e == nil || calls != 1 || !present(root, "STOP") {
					t.Fatal(n, e, calls)
				}
				return
			}
			pos, err := host.Execute(ctx)
			switch mode {
			case "complete", "reentry", "shortened":
				if err != nil || pos.Next != 1 {
					t.Fatal(pos, err)
				}
				pos, err = host.Execute(ctx)
				if err != nil || pos.Next != 2 || calls != 2 || sent != 4 {
					t.Fatal(pos, err, calls, sent)
				}
				if _, e := host.Execute(ctx); e == nil || calls != 2 {
					t.Fatal("completed work repeated")
				}
				day, e := root.ReadFile("runs/2026-12-23.jsonl")
				mirror, e2 := cases.ReadFile(a + "/autopilot.jsonl")
				if e != nil || e2 != nil || string(day) != string(mirror) || strings.Count(string(day), "\n") != 4 {
					t.Fatal("records")
				}
			case "late-start", "busy", "stop", "stop-before-launch", "schedule":
				if err == nil || calls != 0 {
					t.Fatal(err, calls)
				}
			case "lost-end", "changed-start", "duplicate-end":
				if err == nil || calls != 1 {
					t.Fatal("advanced despite divergence")
				}
				if _, retry := host.Execute(context.Background()); retry == nil || calls != 1 {
					t.Fatal("replayed")
				}
			case "replaced":
				if b, _ := root.ReadFile("LOCK"); err == nil || string(b) != "foreign" {
					t.Fatal("ownership lost")
				}
			default:
				if err == nil || calls != 1 || !held(root, a) {
					t.Fatal(err, calls)
				}
				if _, e := host.Execute(context.Background()); e == nil || calls != 1 {
					t.Fatal("retry")
				}
				if mode == "uncertain" && (!present(transport, "PENDING") || sent != 1) {
					t.Fatal("lost receipt")
				}
			}
			if mode != "busy" && mode != "replaced" && present(root, "LOCK") {
				t.Fatal("lock leak")
			}
			var state Position
			raw, _ := root.ReadFile(base + ".state.json")
			if json.Unmarshal(raw, &state) != nil || err != nil && state.Next != 0 {
				t.Fatal(state)
			}
		})
	}
}

// Inject a control change at the last clock sample, after both start records exist.
func TestDispatchBoundary(t *testing.T) {
	for _, mode := range []string{"stop", "hold", "continuous", "window", "day", "owner", "cancel", "schedule", "limits", "journal"} {
		t.Run(mode, func(t *testing.T) {
			root, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			cases, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer cases.Close()
			if err = cases.Mkdir(a, 0700); err != nil {
				t.Fatal(err)
			}
			put := func(name, data string) {
				t.Helper()
				if err := root.WriteFile(name, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			base := "queue-" + a
			tasks := `{"case":"` + a + `","project":"fixture","steps":[{"id":"one","task":"sample"}]}`
			put(base+".json", tasks)
			put(base+".state.json", fmt.Sprintf(`{"next":0,"pending":"","digest":"%x"}`, sha256.Sum256([]byte(tasks))))
			hour := 6
			if mode == "day" {
				hour = 23
			}
			at := time.Date(2026, 12, 23, hour, 59, 59, 0, time.Local)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			samples, calls := 0, 0
			now := func() time.Time {
				if present(cases, a+"/"+caseJournal) && present(root, "runs/2026-12-23.jsonl") {
					samples++
					if samples == 2 {
						first, e1 := root.ReadFile("runs/2026-12-23.jsonl")
						second, e2 := cases.ReadFile(a + "/" + caseJournal)
						if e1 != nil || e2 != nil || string(first) != string(second) || strings.Count(string(first), "\n") != 1 || !strings.Contains(string(first), `"event":"start"`) {
							t.Fatal("missing paired starts")
						}
						switch mode {
						case "stop":
							put("STOP", "")
						case "hold":
							if err := root.MkdirAll("holds", 0700); err != nil {
								t.Fatal(err)
							}
							put("holds/"+a+".json", "{}")
						case "continuous":
							put("continuous-"+a+".lock", "")
						case "window", "day":
							at = at.Add(time.Second)
						case "schedule":
							put("schedule.json", `{"entries":[{"case":"`+a+`","project":"fixture"}]}`)
						case "limits":
							put("limits.json", `{"run_minutes":30}`)
						case "journal":
							if err := cases.WriteFile(a+"/"+caseJournal, []byte("{}"), 0600); err != nil {
								t.Fatal(err)
							}
						case "owner":
							put("LOCK", "foreign")
						case "cancel":
							cancel()
						}
					}
				}
				return at
			}
			host := QueueHost{Root: root, Cases: cases, Case: a, Now: now, Ready: func(string) bool { return true }, Run: func(context.Context, Invocation) (string, error) { calls++; return "", ErrBlocked }}
			if _, err := host.Execute(ctx); err == nil || samples < 2 || calls != 0 {
				t.Fatalf("samples=%d launches=%d err=%v", samples, calls, err)
			}
			var state Position
			raw, e := root.ReadFile(base + ".state.json")
			if e != nil || json.Unmarshal(raw, &state) != nil || state.Next != 0 || state.Pending == "" {
				t.Fatal("lost reservation")
			}
			if mode != "owner" && (!held(root, a) || present(root, "LOCK")) {
				t.Fatal("hold or cleanup")
			}
			if mode == "owner" {
				if b, _ := root.ReadFile("LOCK"); string(b) != "foreign" {
					t.Fatal("lost foreign lock")
				}
			}
			if _, err := host.Execute(context.Background()); err == nil || calls != 0 {
				t.Fatal("replay")
			}
		})
	}
}
func TestReleaseHostLock(t *testing.T) {
	for _, mode := range []string{"owned", "busy", "identical-replacement", "tampered", "linked"} {
		t.Run(mode, func(t *testing.T) {
			root, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			h := QueueHost{Root: root, Case: a}
			owned, release, err := h.acquire(time.Now(), "fixture", "result")
			if err != nil || !owned() {
				t.Fatal("acquire")
			}
			original, err := root.ReadFile("LOCK")
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "busy":
				reader, err := root.Open("LOCK")
				if err != nil {
					t.Fatal(err)
				}
				defer reader.Close()
			case "identical-replacement":
				if err := root.Rename("LOCK", "prior"); err != nil {
					t.Fatal(err)
				}
				if err := root.WriteFile("LOCK", original, 0600); err != nil {
					t.Fatal(err)
				}
			case "tampered":
				original[0] = '!'
				if err := root.WriteFile("LOCK", original, 0600); err != nil {
					t.Fatal(err)
				}
			case "linked":
				if err := root.Link("LOCK", "alias"); err != nil {
					t.Fatal(err)
				}
			}
			if owned() != (mode == "owned" || mode == "busy") {
				t.Fatal("ownership decision")
			}
			if release() != (mode == "owned") {
				t.Fatal("release decision")
			}
			if mode == "owned" {
				if present(root, "LOCK") || release() {
					t.Fatal("release must be single-use")
				}
			} else if got, err := root.ReadFile("LOCK"); err != nil || string(got) != string(original) {
				t.Fatal("unexpected change")
			}
		})
	}
}
