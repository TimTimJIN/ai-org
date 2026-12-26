package main

import (
	"ai-org/native/extensions/autopilot"
	"ai-org/native/extensions/dev"
	"ai-org/native/extensions/relay"
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
	for _, mode := range []string{"ok", "reverse", "stop", "relay-stop", "pending", "deny", "lost", "cancel", "bad", "hold", "late", "elapsed", "foreign", "recreated", "owner", "missing", "receipt", "budget", "process-ok", "process-interrupt", "process-review-interrupt", "process-exit", "process-review-exit", "process-truncated", "busy-relay", "pin-impl", "pin-review", "pending-reader", "pending-linked", "reader-remains", "wait-stop", "wait-relay", "wait-hold", "wait-case", "wait-review", "wait-continuous", "process-stop", "process-review-stop"} {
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
			put(cases, a+"/TASK.json", fmt.Sprintf(`{"id":"%s","title":"sample","created_at":"t","objective":"o","acceptance":"a","schema_version":1}`, a))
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
			var reader *os.File
			send := func(endpoint string) relay.Send {
				return func(turn context.Context, target relay.Target, prompt string) (string, error) {
					deadline, ok := turn.Deadline()
					if !ok || time.Until(deadline) > 30*time.Minute || target.Endpoint != endpoint || !present(cases, path+"PENDING") {
						t.Fatal("delivery guard")
					}
					sent++
					if strings.HasPrefix(mode, "wait-") && (mode != "wait-review" || sent == 2) {
						switch mode {
						case "wait-stop", "wait-review":
							put(root, "STOP", "")
						case "wait-relay":
							put(cases, path+"STOP", "")
						case "wait-continuous":
							put(root, "continuous-"+a+".lock", "")
						case "wait-hold":
							check(t, root.MkdirAll("holds", 0700))
							put(root, "holds/"+a+".json", "{}")
						case "wait-case":
							store, e := casestore.Open(cases.Name(), a)
							check(t, e)
							_, e = editing.New(store).RequestPause()
							check(t, e)
							check(t, store.Close())
						}
						select {
						case <-turn.Done():
							if turn.Err() != context.Canceled {
								t.Fatal("not canceled")
							}
						case <-time.After(3 * time.Second):
							t.Fatal("delivery did not observe stop")
						}
						// A late well-formed answer must not acknowledge this turn.
					}
					if strings.HasPrefix(mode, "process-") {
						return queueProcess(t, turn, mode, target, prompt, func() { put(root, "STOP", "") })
					}
					if (mode == "pin-impl" && sent == 1) || (mode == "pin-review" && sent == 2) {
						name := path + "RUNNING"
						if _, e := cases.ReadFile(name); e != nil {
							t.Fatal(e)
						}
						if cases.Remove(name) == nil {
							t.Fatal("deleted during delivery")
						}
						if cases.Rename(name, path+"other") == nil {
							t.Fatal("renamed during delivery")
						}
						if f, e := cases.OpenFile(name, os.O_WRONLY, 0); e == nil {
							f.Close()
							t.Fatal("writable during delivery")
						}
					}
					if mode == "reader-remains" && sent == 2 {
						f, e := cases.Open(path + "RUNNING")
						if e != nil {
							t.Fatal(e)
						}
						reader = f
						t.Cleanup(func() { f.Close() })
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
						case "pending-reader":
							f, err := cases.Open(path + "PENDING")
							if err != nil {
								t.Fatal(err)
							}
							t.Cleanup(func() { f.Close() })
						case "pending-linked":
							if err := cases.Link(path+"PENDING", path+"receipt-copy"); err != nil {
								t.Fatal(err)
							}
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
			s := RelayStep{Selected: autopilot.Position{Digest: fmt.Sprintf("%x", sha256.Sum256([]byte(tasks)))}, Implementer: "codex", MaxInputChars: 5000, Codex: send("codex"), Claude: send("claude-code"), Permit: func(j autopilot.Invocation) bool { job = j; return allowed }}
			switch mode {
			case "reverse":
				s.Implementer = "claude-code"
			case "busy-relay":
				put(cases, path+"RUNNING", "foreign")
			case "pending":
				put(cases, path+"PENDING", "prior")
			case "missing":
				s.Claude = nil
			case "budget":
				s.MaxInputChars = 1
			}
			pos, err := executeRelay(ctx, h, s)
			ok := mode == "ok" || mode == "reverse" || mode == "process-ok" || mode == "pin-impl" || mode == "pin-review"
			expected := 1
			if ok || mode == "wait-review" || mode == "reader-remains" || strings.HasPrefix(mode, "process-review-") {
				expected = 2
			} else if mode == "pending" || mode == "missing" || mode == "budget" || mode == "busy-relay" {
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
			} else if state.Next != 0 || sent > 0 && mode != "reader-remains" && !present(cases, path+"PENDING") {
				t.Fatal("failed delivery")
			}
			switch mode {
			case "busy-relay":
				if b, _ := cases.ReadFile(path + "RUNNING"); string(b) != "foreign" {
					t.Fatal("lost foreign owner")
				}
			case "reader-remains":
				if reader == nil || reader.Close() != nil || !present(root, "holds/"+a+".json") || present(cases, path+"PENDING") || !present(root, "results/"+job.Run+".json") {
					t.Fatal("missing hold or evidence")
				}
				if !present(cases, path+"RUNNING") {
					t.Fatal("removed busy reservation")
				}
			default:
				if present(cases, path+"RUNNING") {
					t.Fatal("relay lock leak")
				}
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

// Use the clean temporary checkout from the dry-run test, but separate queue
// and case roots for each run. No model or user data is involved.
func checkRelayBinding(t *testing.T, project, id string) {
	state, err := dev.ReadLaunchState(project)
	check(t, err)
	// Few at a time: the child processes have time limits.
	slots := make(chan struct{}, 4)
	for _, mode := range []string{"clean", "fingerprint", "wrong-case", "busy", "dirty", "pause", "revoked", "interloper", "retasked", "advanced", "second", "stale", "no-selection", "pending-selection", "tick-ok", "frame-ok", "frame-withdraw", "frame-lost", "frame-wrong-key", "frame-unsigned", "frame-truncated", "frame-trailing", "frame-exit", "frame-hang", "frame-bad-issuer", "tick-wrong-key", "tick-lost-proof", "tick-read-error", "tick-other-project", "tick-other-revision", "tick-case-only", "tick-no-source", "tick-unverified", "tick-expired", "tick-withdraw", "tick-preview", "tick-other", "tick-extra", "tick-unapproved", "tick-wrong-index", "tick-stop", "tick-cancel", "tick-denied", "tick-stale", "tick-git", "tick-missing", "tick-midnight", "tick-preview-rollover"} {
		t.Run(mode, func(t *testing.T) {
			// Only "dirty" changes the shared project. It runs alone, before the others resume.
			if mode != "dirty" {
				t.Parallel()
				slots <- struct{}{}
				defer func() { <-slots }()
			}
			id := id
			dir := t.TempDir()
			open := func(name string) *os.Root {
				path := filepath.Join(dir, name)
				check(t, os.MkdirAll(path, 0700))
				r, e := os.OpenRoot(path)
				check(t, e)
				t.Cleanup(func() { r.Close() })
				return r
			}
			root, cases := open("autopilot"), open("cases")
			if mode == "wrong-case" {
				id = "case-ffffffffffffffffffffffffffffffff"
			}
			check(t, cases.MkdirAll(id+"/relay", 0700))
			check(t, cases.WriteFile(id+"/TASK.json", []byte(fmt.Sprintf(`{"id":"%s","title":"sample","created_at":"t","objective":"o","acceptance":"a","schema_version":1}`, id)), 0600))
			tasks, e := json.Marshal(map[string]any{"case": id, "project": project, "steps": []map[string]string{{"id": "one", "task": "fixture"}}})
			check(t, e)
			if mode == "advanced" || mode == "second" {
				tasks, e = json.Marshal(map[string]any{"case": id, "project": project, "steps": []map[string]string{{"id": "one", "task": "fixture"}, {"id": "two", "task": "next"}}})
				check(t, e)
			}
			start := 0
			if mode == "second" {
				start = 1
			}
			base := "queue-" + id
			check(t, root.WriteFile(base+".json", tasks, 0600))
			check(t, root.WriteFile(base+".state.json", []byte(fmt.Sprintf(`{"next":%d,"pending":"","digest":"%x"}`, start, sha256.Sum256(tasks))), 0600))
			host := autopilot.QueueHost{Root: root, Cases: cases, Case: id, Now: func() time.Time { return time.Date(2026, 12, 23, 2, 0, 0, 0, time.Local) }}
			calls := 0
			send := func(ctx context.Context, target relay.Target, prompt string) (string, error) {
				calls++
				raw, e := cases.ReadFile(id + "/relay/RUNNING")
				check(t, e)
				var lock struct {
					Run string
					PID int
				}
				if json.Unmarshal(raw, &lock) != nil || lock.Run == "" || lock.PID != os.Getpid() {
					t.Fatal("not reserved")
				}
				if mode == "tick-ok" || mode == "tick-lost-proof" || mode == "frame-ok" {
					return queueProcess(t, ctx, "process-ok", target, prompt, nil)
				}
				mark := "READY_FOR_REVIEW"
				if target.Step == "review" {
					mark = "APPROVED"
				}
				return "fixture\nRELAY: " + mark + " " + strings.Fields(prompt)[3], nil
			}
			step := RelayStep{Selected: autopilot.Position{Next: start, Digest: fmt.Sprintf("%x", sha256.Sum256(tasks))}, Implementer: "codex", MaxInputChars: 4096, Codex: send, Claude: send, Permit: func(autopilot.Invocation) bool { return mode != "revoked" || calls == 0 }}
			switch mode {
			case "stale":
				step.Selected.Next++
			case "no-selection":
				step.Selected = autopilot.Position{}
			case "pending-selection":
				step.Selected.Pending = "prior"
			}
			fingerprint := state.Fingerprint()
			if mode == "fingerprint" {
				fingerprint = "changed"
			}
			if mode == "busy" {
				check(t, cases.WriteFile(id+"/relay/RUNNING", []byte("other"), 0600))
			}
			switch mode {
			case "clean", "busy", "wrong-case", "second":
				d, err := previewQueue(root, cases.Name(), id, host.Now)
				check(t, err)
				if (d.Action == "would_run") != (mode == "clean" || mode == "second") || d.Case != id || calls != 0 {
					t.Fatalf("prediction %v", d)
				}
				if _, err := root.Lstat("results"); !os.IsNotExist(err) {
					t.Fatal("preview created results")
				}
			}
			if strings.HasPrefix(mode, "tick-") || strings.HasPrefix(mode, "frame-") {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				switch mode {
				case "tick-stop":
					check(t, root.WriteFile("STOP", nil, 0600))
				case "tick-cancel":
					cancel()
				case "tick-denied":
					step.Permit = nil
				case "tick-stale":
					step.Selected.Next++
				case "tick-git":
					fingerprint = "changed"
				case "tick-missing":
					step.Claude = nil
				case "tick-midnight", "tick-preview-rollover":
					at := host.Now()
					reads := 0
					host.Now = func() time.Time {
						reads++
						if reads > 3 || (reads == 3 && mode == "tick-preview-rollover") {
							return at.AddDate(0, 0, 1)
						}
						return at
					}
				}
				approval := []byte(fmt.Sprintf(`{"digest":"%s","index":%d,"approved":true}`, step.Selected.Digest, step.Selected.Next))
				if mode == "tick-unapproved" {
					approval = nil
				}
				if mode == "tick-wrong-index" {
					approval = []byte(fmt.Sprintf(`{"digest":"%s","index":1,"approved":true}`, step.Selected.Digest))
				}
				args := []string{"tick", "--queue", id, "--log"}
				switch mode {
				case "tick-preview":
					args[3] = "--dry-run"
				case "tick-other":
					args[2] = "case-" + strings.Repeat("f", 32)
				case "tick-extra":
					args = append(args, "--log")
				}
				approvedProject, approvedRevision := project, fingerprint
				if mode == "tick-other-project" {
					approvedProject += ".other"
				}
				if mode == "tick-other-revision" {
					approvedRevision += ".other"
				}
				scope, scopeErr := autopilot.QueueIntent(id, approvedProject, approvedRevision, step.Selected.Digest, step.Selected.Next)
				check(t, scopeErr)
				if mode == "tick-case-only" {
					scope = id
				}
				key, sk, e := ed25519.GenerateKey(nil)
				check(t, e)
				other, _, e := ed25519.GenerateKey(nil)
				check(t, e)
				if mode == "tick-wrong-key" || mode == "frame-wrong-key" {
					key = other
				}
				fetch := func() ([]byte, []byte, []byte, error) {
					starts, expires := "2026-12-20T00:00:00Z", "2026-12-25T00:00:00Z"
					if mode == "tick-expired" {
						expires = "2026-12-21T00:00:00Z"
					}
					revoked := (mode == "tick-withdraw" || mode == "frame-withdraw") && calls > 0
					window := []byte(fmt.Sprintf(`{"scope":"%s","starts":"%s","expires":"%s","revoked":%t}`, scope, starts, expires, revoked))
					msg := bytes.NewBufferString("queue-grant-v1:")
					for _, part := range [][]byte{approval, window} {
						check(t, binary.Write(msg, binary.BigEndian, uint32(len(part))))
						msg.Write(part)
					}
					sig := ed25519.Sign(sk, msg.Bytes())
					if mode == "tick-unverified" || mode == "frame-unsigned" || mode == "tick-lost-proof" && calls > 0 {
						sig = nil
					}
					if mode == "tick-read-error" {
						return approval, window, sig, autopilot.ErrBlocked
					}
					return approval, window, sig, nil
				}
				issuers := map[int]bool{}
				if strings.HasPrefix(mode, "frame-") {
					fetch = issuerProcess(t, mode, fetch, &calls, issuers)
				}
				source := pinGrant(key, fetch)
				if strings.HasPrefix(mode, "frame-") {
					record := []byte(fmt.Sprintf(`{"version":1,"algorithm":"ed25519","key":"%s"}`, base64.StdEncoding.EncodeToString(key)))
					if mode == "frame-bad-issuer" {
						record = append(record, "{}"...)
					}
					source = pinIssuer(record, fetch)
				}
				if mode == "tick-no-source" {
					source = nil
				}
				decision, pos, err := runQueueTick(ctx, args, host, step, project, fingerprint, source)
				if strings.HasPrefix(mode, "frame-") && (len(issuers) == 0) != (mode == "frame-bad-issuer") || mode == "frame-ok" && len(issuers) < 3 {
					t.Fatal("grant was not read again", len(issuers))
				}
				if mode == "tick-withdraw" || mode == "tick-lost-proof" || mode == "frame-withdraw" || mode == "frame-lost" {
					var saved autopilot.Position
					data, e := root.ReadFile(base + ".state.json")
					check(t, e)
					check(t, json.Unmarshal(data, &saved))
					if err == nil || calls != 1 || saved.Pending == "" || saved.Next != start {
						t.Fatalf("withdraw sends=%d next=%d pending=%t", calls, saved.Next, saved.Pending != "")
					}
					return
				}
				if mode == "tick-ok" || mode == "frame-ok" {
					if err != nil || calls != 2 || pos.Next != 1 || decision.Action != "would_run" {
						t.Fatalf("tick %v %v %d", decision, err, calls)
					}
				} else {
					if mode == "tick-stop" || mode == "tick-preview-rollover" {
						if err != nil || decision.Action != "none" || decision.Why == "" {
							t.Fatalf("stop %v %v", decision, err)
						}
					} else if err == nil {
						t.Fatal("expected rejection")
					}
					if calls != 0 || pos != (autopilot.Position{}) {
						t.Fatal("unexpected delivery")
					}
					for _, name := range []string{"LOCK", "runs", "results", "holds"} {
						if _, e := root.Lstat(name); !os.IsNotExist(e) {
							t.Fatal("reservation", name)
						}
					}
				}
				return
			}
			h, s, e := bindQueueRelay(host, step, project, fingerprint)
			if mode == "fingerprint" || mode == "wrong-case" || mode == "busy" || mode == "stale" || mode == "no-selection" || mode == "pending-selection" {
				if e == nil {
					t.Fatal("accepted invalid selection")
				}
				if calls != 0 {
					t.Fatal("early delivery")
				}
				t.Logf("bind=%s refused before reservation sends=%d", mode, calls)
				return
			}
			check(t, e)
			switch mode {
			case "dirty":
				path := filepath.Join(project, "untracked.txt")
				check(t, os.WriteFile(path, []byte("test"), 0600))
				t.Cleanup(func() { check(t, os.Remove(path)) })
			case "pause":
				store, e := casestore.Open(cases.Name(), id)
				check(t, e)
				_, e = editing.New(store).RequestPause()
				check(t, e)
				check(t, store.Close())
			case "retasked", "advanced":
				next := 0
				if mode == "advanced" {
					next = 1
				} else {
					tasks = []byte(strings.Replace(string(tasks), `"task":"fixture"`, `"task":"different"`, 1))
					check(t, root.WriteFile(base+".json", tasks, 0600))
				}
				check(t, root.WriteFile(base+".state.json", []byte(fmt.Sprintf(`{"next":%d,"pending":"","digest":"%x"}`, next, sha256.Sum256(tasks))), 0600))
			case "interloper":
				check(t, cases.WriteFile(id+"/relay/RUNNING", []byte("other"), 0600))
			}
			plan, err := autopilot.Inspect(root, id, h.Now())
			if err != nil || plan.State != "ready" {
				t.Fatal("fixture", plan.State, err)
			}
			pos, e := executeRelay(context.Background(), h, s)
			var stored autopilot.Position
			raw, readErr := root.ReadFile(base + ".state.json")
			check(t, readErr)
			check(t, json.Unmarshal(raw, &stored))
			ok := mode == "clean" || mode == "second"
			if mode == "advanced" || mode == "retasked" {
				if stored.Pending != "" || stored.Digest != plan.Digest {
					t.Fatal("changed reservation")
				}
				for _, name := range []string{"LOCK", "runs", "results", "holds"} {
					if _, err := root.Stat(name); !os.IsNotExist(err) {
						t.Fatal("unexpected reservation", name)
					}
				}
			}
			if !ok && stored.Next != plan.Next || ok && stored.Next != start+1 {
				t.Logf("sends=%d next=%d", calls, stored.Next)
				t.Fatal("position")
			}
			t.Logf("bind=%s sends=%d next=%d", mode, calls, stored.Next)
			expected := map[string]int{"clean": 2, "second": 2, "revoked": 1}[mode]
			if ok != (e == nil) || calls != expected || ok && pos.Next != start+1 {
				t.Fatalf("calls=%d err=%v", calls, e)
			}
		})
	}
}
