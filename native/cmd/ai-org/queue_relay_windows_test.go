package main

import (
	"ai-org/native/extensions/autopilot"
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

func TestQueueRelayStep(t *testing.T) {
	const a = "case-00000000000000000000000000000001"
	present := func(root *os.Root, name string) bool {
		_, err := root.Lstat(name)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return err == nil
	}
	for _, mode := range []string{"ok", "reverse", "stop", "relay-stop", "pending", "deny", "lost", "cancel", "bad", "hold", "late", "elapsed", "foreign", "recreated", "owner", "missing", "receipt", "budget", "process-ok", "process-interrupt", "process-review-interrupt", "process-exit", "process-review-exit", "process-truncated"} {
		t.Run(mode, func(t *testing.T) {
			open := func() *os.Root {
				r, e := os.OpenRoot(t.TempDir())
				if e != nil {
					t.Fatal(e)
				}
				t.Cleanup(func() { r.Close() })
				return r
			}
			root, cases := open(), open()
			put := func(r *os.Root, name, s string) {
				t.Helper()
				if e := r.WriteFile(name, []byte(s), 0600); e != nil {
					t.Fatal(e)
				}
			}
			path := a + "/relay/"
			if e := cases.MkdirAll(a+"/relay", 0700); e != nil {
				t.Fatal(e)
			}
			tasks := `{"case":"` + a + `","project":"fixture","steps":[{"id":"one","task":"sample"}]}`
			base := "queue-" + a
			put(root, base+".json", tasks)
			put(root, base+".state.json", fmt.Sprintf(`{"next":0,"pending":"","digest":"%x"}`, sha256.Sum256([]byte(tasks))))
			at := time.Date(2026, 12, 23, 2, 0, 0, 0, time.Local)
			h := autopilot.QueueHost{Root: root, Cases: cases, Case: a, Now: func() time.Time { return at }, Ready: func(p string) bool { return p == "fixture" }}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			sent := 0
			allowed := true
			var job autopilot.Invocation
			var replacement os.FileInfo
			send := func(endpoint string) relay.Send {
				return func(turn context.Context, target relay.Target, prompt string) (string, error) {
					deadline, ok := turn.Deadline()
					if !ok || time.Until(deadline) > 30*time.Minute || target.Endpoint != endpoint || !present(cases, path+"PENDING") {
						t.Fatal("delivery guard")
					}
					sent++
					if strings.HasPrefix(mode, "process-") {
						return queueProcess(t, turn, mode, target, prompt)
					}
					if sent == 1 {
						switch mode {
						case "stop":
							put(root, "STOP", "")
						case "relay-stop":
							put(cases, path+"STOP", "")
						case "hold":
							if e := root.MkdirAll("holds", 0700); e != nil {
								t.Fatal(e)
							}
							put(root, "holds/"+a+".json", "{}")
						case "deny":
							allowed = false
						case "lost":
							return "", autopilot.ErrBlocked
						case "cancel":
							cancel()
						case "bad":
							return "invalid", nil
						case "elapsed":
							at = at.Add(time.Hour)
						case "recreated":
							raw, e := cases.ReadFile(path + "PENDING")
							if e != nil || cases.Rename(path+"PENDING", path+"prior") != nil {
								t.Fatal("fixture")
							}
							put(cases, path+"PENDING", string(raw))
							replacement, e = cases.Lstat(path + "PENDING")
							if e != nil {
								t.Fatal(e)
							}
						case "foreign":
							put(cases, path+"PENDING", "unrelated")
						case "late":
							at = at.Add(6 * time.Hour)
						case "owner":
							put(root, "LOCK", "foreign")
						case "receipt":
							put(root, "results/"+job.Run+".json", "existing")
						}
					}
					mark := "READY_FOR_REVIEW"
					if target.Step == "review" {
						mark = "APPROVED"
					}
					return "sample\nRELAY: " + mark + " " + strings.Fields(prompt)[3], nil
				}
			}
			s := RelayStep{Implementer: "codex", MaxInputChars: 5000, Codex: send("codex"), Claude: send("claude-code"), Permit: func(j autopilot.Invocation) bool { job = j; return allowed }}
			switch mode {
			case "reverse":
				s.Implementer = "claude-code"
			case "pending":
				put(cases, path+"PENDING", "prior")
			case "missing":
				s.Claude = nil
			case "budget":
				s.MaxInputChars = 1
			}
			pos, err := executeRelay(ctx, h, s)
			ok := mode == "ok" || mode == "reverse" || mode == "process-ok"
			expected := 1
			if ok || strings.HasPrefix(mode, "process-review-") {
				expected = 2
			} else if mode == "pending" || mode == "missing" || mode == "budget" {
				expected = 0
			}
			if (err == nil) != ok || sent != expected {
				t.Fatalf("err=%v sent=%d", err, sent)
			}
			var state autopilot.Position
			raw, e := root.ReadFile(base + ".state.json")
			if e != nil || json.Unmarshal(raw, &state) != nil {
				t.Fatal("state")
			}
			if ok {
				if state != pos || pos.Next != 1 || pos.Pending != "" || present(cases, path+"PENDING") {
					t.Fatal("completion")
				}
			} else if state.Next != 0 || sent > 0 && !present(cases, path+"PENDING") {
				t.Fatal("failed delivery")
			}
			if mode == "foreign" {
				if raw, _ := cases.ReadFile(path + "PENDING"); string(raw) != "unrelated" {
					t.Fatal("foreign receipt replaced")
				}
			}
			if mode == "receipt" {
				if raw, _ := root.ReadFile("results/" + job.Run + ".json"); string(raw) != "existing" {
					t.Fatal("receipt replaced")
				}
			}
			if mode == "pending" {
				if raw, _ := cases.ReadFile(path + "PENDING"); string(raw) != "prior" {
					t.Fatal("pending replaced")
				}
			}
			if _, err = executeRelay(context.Background(), h, s); err == nil || sent != expected {
				t.Fatal("replay")
			}
			if mode == "recreated" {
				prior, e1 := cases.Lstat(path + "prior")
				after, e2 := cases.Lstat(path + "PENDING")
				b1, e3 := cases.ReadFile(path + "prior")
				b2, e4 := cases.ReadFile(path + "PENDING")
				if e1 != nil || e2 != nil || e3 != nil || e4 != nil || replacement == nil || os.SameFile(prior, after) || !os.SameFile(replacement, after) || string(b1) != string(b2) {
					t.Fatal("replacement not preserved")
				}
			}
			t.Logf("scenario=%s sends=%d next=%d pending=%t", mode, sent, state.Next, present(cases, path+"PENDING"))
		})
	}
}
