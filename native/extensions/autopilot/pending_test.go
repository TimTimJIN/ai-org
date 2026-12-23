package autopilot

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestPending(t *testing.T) {
	for _, kind := range []string{"ok", "stop", "owner", "changed", "date", "project", "collision", "journal", "position", "budget"} {
		t.Run(kind, func(t *testing.T) {
			r, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			put := func(name, s string) {
				if err := r.WriteFile(name, []byte(s), 0600); err != nil {
					t.Fatal(err)
				}
			}
			at := time.Date(2026, 12, 23, 2, 0, 0, 0, time.Local)
			base := "queue-" + a
			put(base+".json", `{"case":"`+a+`","project":"test","steps":[{"id":"one","task":"example"}]}`)
			initial, _ := Inspect(r, a, at)
			raw, _ := json.Marshal(Position{Digest: initial.Digest})
			put(base+".state.json", string(raw))
			put("LOCK", `{"case":"`+a+`","run_id":"run","day":"2026-12-23","pid":4}`)
			plan, e := Inspect(r, a, at)
			if e != nil || plan.State != "ready" {
				t.Fatal(plan, e)
			}
			plan.Project = ""
			if kind == "budget" {
				plan.Budget++
			}
			calls := 0
			save := func() (Position, error) {
				return SavePending(r, a, "run", 4, plan, func() time.Time { return at }, func(dir string) bool {
					calls++
					if calls == 2 {
						switch kind {
						case "stop":
							put("STOP", "")
						case "owner":
							put("LOCK", "{}")
						case "changed":
							put(base+".json", "{}")
						case "date":
							at = at.Add(24 * time.Hour)
						case "project":
							return false
						case "collision":
							if err := r.Mkdir("results", 0700); err != nil {
								t.Fatal(err)
							}
							put("results/run.json", "{}")
						case "journal":
							if err := r.Mkdir("runs", 0700); err != nil {
								t.Fatal(err)
							}
							put("runs/2026-12-23.jsonl", `{"event":"start","run_id":"run","case":"`+a+`","day":"2026-12-23"}`)
						case "position":
							raw = append([]byte(`{"Pending":"other",`), raw[1:]...)
							put(base+".state.json", string(raw))
						}
					}
					return dir == "test"
				})
			}
			verify := func() (Position, error) {
				return VerifyPending(r, a, "run", 4, plan, func() time.Time { return at }, func(dir string) bool { return dir == "test" })
			}
			if _, err := verify(); err == nil {
				t.Fatal("missing reservation accepted")
			}
			pos, e := save()
			if kind == "ok" {
				if e != nil || pos.Pending != "run" || pos.Next != 0 || calls != 2 {
					t.Fatal(pos, e, calls)
				}
				if _, e = save(); e == nil {
					t.Fatal("replay")
				}
				if got, err := verify(); err != nil || got != pos {
					t.Fatal("verification", got, err)
				}
				if err := r.Mkdir("runs", 0700); err != nil {
					t.Fatal(err)
				}
				put("runs/2026-12-23.jsonl", `{"event":"start","run_id":"run","case":"`+a+`","day":"2026-12-23"}`)
				if _, err := verify(); err == nil {
					t.Fatal("already started")
				}
			} else if data, err := r.ReadFile(base + ".state.json"); err != nil || e == nil || !bytes.Equal(raw, data) {
				t.Fatal(pos, e, err)
			}
			if present(r, base+".state.json.committing") {
				t.Fatal("staging")
			}
		})
	}
}
