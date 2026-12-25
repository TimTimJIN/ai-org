package autopilot

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A night run starts on one day and ends on the next. Its records stay
// together. A day that changes before the start leaves nothing behind.
func TestScheduledMidnight(t *testing.T) {
	id, run := "case-"+strings.Repeat("a", 32), "20260102-235959-abcd"
	start := time.Date(2026, 1, 2, 23, 59, 59, 0, time.Local)
	for _, late := range []bool{false, true} {
		base := t.TempDir()
		for _, dir := range []string{"root", "cases/" + id} {
			if err := os.MkdirAll(filepath.Join(base, dir), 0700); err != nil {
				t.Fatal(err)
			}
		}
		root, err := os.OpenRoot(filepath.Join(base, "root"))
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		cases, err := os.OpenRoot(filepath.Join(base, "cases"))
		if err != nil {
			t.Fatal(err)
		}
		defer cases.Close()
		lock, _ := json.Marshal(map[string]any{"pid": os.Getpid(), "run_id": run, "case": id, "day": "2026-01-02", "at": "2026-01-02T23:59:59"})
		if err = root.WriteFile("LOCK", lock, 0600); err != nil {
			t.Fatal(err)
		}
		at := start
		if late {
			at = at.Add(2 * time.Second)
		}
		begin, end, _ := ScheduledJournal(root, cases, Decision{Case: id, Mode: "watch", Minutes: 30}, `C:\p`, nil, func() time.Time { return at })
		err = begin()
		if late {
			_, missing := root.Stat("runs")
			if err != ErrBlocked || missing == nil || end(true, 0) != ErrBlocked {
				t.Fatal("started on a changed day", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		at = at.Add(20 * time.Minute)
		if err = end(true, 20*time.Minute); err != nil {
			t.Fatal("no end after midnight", err)
		}
		b, err := root.ReadFile("runs/2026-01-02.jsonl")
		if err != nil || strings.Count(string(b), "\n") != 2 || strings.Count(string(b), `"day":"2026-01-02"`) != 2 || !strings.Contains(string(b), `"at":"2026-01-03T00:19:59"`) {
			t.Fatal(string(b), err)
		}
		own, err := cases.ReadFile(id + "/autopilot.jsonl")
		if err != nil || string(own) != string(b) {
			t.Fatal("the case has other records", err)
		}
	}
}
