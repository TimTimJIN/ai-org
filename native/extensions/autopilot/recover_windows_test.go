package autopilot

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRecoverStale(t *testing.T) {
	at := time.Date(2026, 1, 3, 0, 20, 0, 0, time.Local) // The run began the day before.
	now := func() time.Time { return at }
	const run, daily = "run1", "runs/2026-01-02.jsonl"
	for _, x := range []struct {
		name, action  string
		ends          int
		held, cleared bool
	}{
		{"start", "recover", 1, true, true},
		{"queue-start", "recover", 1, true, true},
		{"no-start", "recover", 0, true, true},
		{"ended", "recover", 1, true, true},
		{"kept-hold", "recover", 1, true, true},
		{"lock-alive", "wait", 0, false, false},
		{"relay-alive", "wait", 0, false, false},
		{"reused-relay-pid", "recover", 1, true, true},
		{"half-written", "wait", 0, false, false},
		{"damaged", "review", 0, false, false},
		{"tidy-error", "review", 0, true, false},
		{"mirror-missing", "review", 0, true, false},
		{"mirror-half-ended", "review", 1, true, false},
		{"mirror-only", "review", 0, true, false},
		{"lock-replaced", "review", 0, true, false},
		{"unknown-case", "review", 0, false, false},
	} {
		t.Run(x.name, func(t *testing.T) {
			root, cases, id := controlFixture(t)
			for _, dir := range []string{"runs", "results", "holds"} {
				if root.Mkdir(dir, 0700) != nil {
					t.Fatal("fixture")
				}
			}
			lock := map[string]any{"case": id, "run_id": run, "day": "2026-01-02", "pid": 0, "started": 1}
			row := `{"event":"start","day":"2026-01-02","at":"2026-01-02T23:50:30","run_id":"run1","case":"` + id + `","mode":"watch","minutes_cap":60}` + "\n"
			mirror := id + "/" + caseJournal
			switch x.name {
			case "queue-start":
				row = strings.Replace(row, `"mode"`, `"step":"s1","mode"`, 1)
			case "no-start":
				row = ""
			case "ended", "mirror-half-ended":
				row += `{"event":"end","day":"2026-01-02","run_id":"run1","case":"` + id + `","minutes":5}` + "\n"
			case "kept-hold":
				write(t, root, "holds/"+id+".json", "earlier")
			case "lock-alive":
				lock["pid"], lock["started"] = os.Getpid(), "unknown"
			case "relay-alive", "reused-relay-pid":
				if cases.Mkdir(id+"/relay", 0700) != nil {
					t.Fatal("fixture")
				}
				stamp := time.Now().UTC().Format(time.RFC3339Nano)
				if x.name == "reused-relay-pid" {
					stamp = "2020-01-01T00:00:00"
				}
				b, _ := json.Marshal(map[string]any{"run": "r", "pid": os.Getpid(), "at": stamp})
				write(t, cases, id+"/relay/RUNNING", string(b))
			case "unknown-case":
				lock["case"] = "case-" + strings.Repeat("b", 32)
			}
			write(t, root, daily, row)
			switch x.name {
			case "mirror-missing":
			case "mirror-half-ended": // Interrupted between the two end records.
				write(t, cases, mirror, row[:strings.Index(row, "\n")+1])
			case "mirror-only":
				write(t, cases, mirror, row)
				write(t, root, daily, "")
			default:
				write(t, cases, mirror, row)
			}
			b, _ := json.Marshal(lock)
			if x.name == "damaged" || x.name == "half-written" {
				b = nil
			}
			write(t, root, "LOCK", string(b))
			stamp := at.Add(-time.Hour)
			if x.name == "half-written" {
				stamp = at.Add(-time.Second)
			}
			if os.Chtimes(root.Name()+"/LOCK", stamp, stamp) != nil {
				t.Fatal("fixture")
			}
			write(t, root, "results/run1.json", `{"run_id":"relay9"}`)
			action, e := RecoverStale(root, cases, now, func(c, relay string) ([]string, error) {
				if c != id || relay != "relay9" || !present(root, "holds/"+id+".json") {
					t.Error("not held first", c, relay)
				}
				switch x.name {
				case "tidy-error":
					return nil, ErrBlocked
				case "lock-replaced":
					if root.Remove("LOCK") != nil {
						t.Error("fixture")
					}
					write(t, root, "LOCK", string(b)) // Same bytes, other file.
				}
				return []string{"tidied"}, nil
			})
			if action != x.action || (e != nil) != (x.action == "review") || present(root, "holds/"+id+".json") != x.held || present(root, "LOCK") == x.cleared {
				t.Fatal(action, e)
			}
			text, _ := root.ReadFile(daily)
			ends := strings.Count(string(text), `"event":"end"`)
			if x.name == "lock-replaced" {
				ends = 0 // The record is true either way. Only LOCK must stay.
			}
			if ends != x.ends {
				t.Fatal(string(text))
			}
			copied, _ := cases.ReadFile(mirror)
			if !strings.HasPrefix(x.name, "mirror-") && string(copied) != string(text) {
				t.Fatal("journals differ")
			}
			if _, _, _, e = usage(text, "2026-01-02", limits{Run: 60}); e != nil {
				t.Fatal("history invalid", string(text))
			}
			if ends == 1 && x.cleared && x.name != "ended" && !strings.Contains(string(text), `"minutes":30`) {
				t.Fatal("minutes", string(text))
			}
			if x.name == "queue-start" && strings.Count(string(text), `"step":"s1"`) != 2 {
				t.Fatal("step", string(text))
			}
			if x.name == "kept-hold" {
				if b, _ := root.ReadFile("holds/" + id + ".json"); string(b) != "earlier" {
					t.Fatal("hold replaced")
				}
			}
			if x.cleared {
				if action, e = RecoverStale(root, cases, now, nil); e == nil {
					t.Fatal("nil callback")
				}
				if action, e = RecoverStale(root, cases, now, func(string, string) ([]string, error) { t.Error("again"); return nil, nil }); action != "none" || e != nil {
					t.Fatal(action, e)
				}
			}
		})
	}
}
