package autopilot

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestOrderedQueue(t *testing.T) {
	r, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	at := time.Date(2026, 12, 23, 2, 0, 0, 0, time.Local)
	put := func(name, data string) {
		t.Helper()
		if err := r.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	get := func(want string) Plan {
		t.Helper()
		p, e := Inspect(r, a, at)
		if e != nil || p.State != want {
			t.Fatalf("want %s got %v %v", want, p, e)
		}
		return p
	}
	get("no_queue")
	base := "queue-" + a
	tasks := `{"case":"` + a + `","project":"test","steps":[{"id":"one","task":"confidential"},{"id":"two","task":"next"}]}`
	put(base+".json", tasks)
	hash := get("uninitialized").Digest
	cursor := func(index int, run string) {
		v, _ := json.Marshal(map[string]any{"next": index, "pending": run, "digest": hash})
		put(base+".state.json", string(v))
	}
	cursor(0, "")
	if p := get("ready"); p.Step != "one" || p.Slots != 3 || p.Budget != 360 || p.Remaining != 2 {
		t.Fatal(p)
	}
	put(base+".state.json.committing", "pending")
	get("interrupted")
	if err := r.Remove(base + ".state.json.committing"); err != nil {
		t.Fatal(err)
	}
	cursor(0, "first")
	get("interrupted")
	cursor(1, "")
	if get("ready").Step != "two" {
		t.Fatal("step")
	}
	cursor(2, "")
	get("complete")
	cursor(0, "")
	put(base+".json", tasks+" ")
	get("changed")
	put(base+".json", tasks)
	put("STOP", "")
	get("stopped")
	r.Remove("STOP")
	put("LOCK", `{"case":"`+a+`","run_id":"first"}`)
	if LockedBy(r, a, "") || LockedBy(r, a, "other") || LockedBy(r, b, "first") || !LockedBy(r, a, "first") {
		t.Fatal("lock")
	}
	r.Remove("LOCK")
	put("schedule.json", `{"entries":[{"case":"`+a+`","project":"test"}]}`)
	get("schedule_conflict")
	r.Remove("schedule.json")
	r.Mkdir("holds", 0700)
	put("holds/"+a+".json", "{}")
	get("held")
	r.Remove("holds/" + a + ".json")
	r.Mkdir("runs", 0700)
	put("runs/2026-12-23.jsonl", `{"event":"start","case":"`+a+`","day":"2026-12-23","run_id":"1"}`)
	if p := get("ready"); p.Slots != 2 || p.Budget != 300 {
		t.Fatal(p)
	}
	for _, data := range []string{`{"max_runs_per_case_per_day":1}`, `{"max_runs_per_day":1}`, `{"max_minutes_per_day":60}`} {
		put("limits.json", data)
		get("limit")
	}
	at = at.Add(24 * time.Hour)
	get("ready")
	at = at.Add(6 * time.Hour)
	get("outside")
	at = at.Add(-6 * time.Hour)
	for _, invalid := range []string{`{}`, `{"case":"` + a + `","project":"test","steps":[{"id":"x","task":"y"},{"id":"x","task":"z"}]}`, `{"case":"` + b + `","project":"test","steps":[{"id":"x","task":"y"}]}`} {
		put(base+".json", invalid)
		if _, err := Inspect(r, a, at); err == nil {
			t.Fatal(invalid)
		}
	}
}

func TestQueueFieldIdentity(t *testing.T) {
	for _, raw := range []string{
		`{"case":"x","Project":"other","steps":[]}`,
		`{"case":"x","project":"a","Project":"b","steps":[]}`,
		`{"case":"x","project":"a","project":"b","steps":[]}`,
		`{"case":"x","project":"a","steps":[{"id":"one","task":"a","Task":"b"}]}`,
		`{"case":"x","project":"a","steps":[{"id":"one","task":"a","t\u0061sk":"b"}]}`,
		`{"case":"x","project":"a","steps":[{"id":"one","Task":"a"}]}`,
	} {
		var q queue
		if decode([]byte(raw), &q) == nil {
			t.Fatal(raw)
		}
	}
	var q queue
	if decode([]byte(`{"project":"作業 先","case":"x","steps":[{"task":"実施","id":"one"}]}`), &q) != nil || !q.validFor("x") {
		t.Fatal(q)
	}
}

func TestQueuePreview(t *testing.T) {
	for _, mode := range []string{"ready", "deny", "day", "outside", "held", "stop", "lock", "continuous", "changed", "cursor", "pending", "limit", "config", "schedule", "history", "broken"} {
		t.Run(mode, func(t *testing.T) {
			r, e := os.OpenRoot(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			defer r.Close()
			put := func(name, raw string) {
				t.Helper()
				if err := r.WriteFile(name, []byte(raw), 0600); err != nil {
					t.Fatal(err)
				}
			}
			at := time.Date(2026, 12, 23, 2, 0, 0, 0, time.Local)
			base := "queue-" + a
			tasks := `{"case":"` + a + `","project":"private","steps":[{"id":"one","task":"secret"}]}`
			put(base+".json", tasks)
			put("limits.json", `{"run_minutes":17,"turn_minutes":10}`)
			first, err := Inspect(r, a, at)
			if err != nil || first.State != "uninitialized" {
				t.Fatal(first, err)
			}
			cursor := func(n int, pending string) {
				raw, _ := json.Marshal(map[string]any{"next": n, "pending": pending, "digest": first.Digest})
				put(base+".state.json", string(raw))
			}
			cursor(0, "")
			called := 0
			d, err := PreviewQueue(r, a, func() time.Time { return at }, func(project string) bool {
				called++
				if project != "private" {
					t.Fatal("project")
				}
				switch mode {
				case "deny":
					return false
				case "day":
					at = at.AddDate(0, 0, 1)
				case "outside":
					at = at.Add(7 * time.Hour)
				case "held":
					if e := r.Mkdir("holds", 0700); e != nil {
						t.Fatal(e)
					}
					put("holds/"+a+".json", "{}")
				case "stop":
					put("STOP", "")
				case "lock":
					put("LOCK", "")
				case "continuous":
					put("continuous-"+a+".lock", "")
				case "changed":
					put(base+".json", tasks+" ")
				case "cursor":
					cursor(1, "")
				case "pending":
					cursor(0, "occupied")
				case "limit":
					put("limits.json", `{"run_minutes":15,"turn_minutes":10}`)
				case "config":
					put("limits.json", "{}")
				case "schedule":
					put("schedule.json", `{"entries": []}`)
				case "history":
					if e := r.Mkdir("runs", 0700); e != nil {
						t.Fatal(e)
					}
					put("runs/2026-12-23.jsonl", "\n")
				case "broken":
					put(base+".state.json", "{")
				}
				return true
			})
			if err != nil || called != 1 || d.Case != a {
				t.Fatal(err, called, d)
			}
			if mode == "ready" {
				if d.Action != "would_run" || d.Minutes != 17 || d.Mode != "unattended" {
					t.Fatal(d)
				}
				rows, err := os.ReadDir(r.Name())
				if err != nil || len(rows) != 3 {
					t.Fatal("unexpected writes")
				}
			} else if d.Action != "none" || d.Why != "blocked" || d.Minutes != 0 {
				t.Fatal(d)
			}
		})
	}
}
