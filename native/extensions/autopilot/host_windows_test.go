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
