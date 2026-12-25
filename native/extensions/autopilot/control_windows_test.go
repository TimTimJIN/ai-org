package autopilot

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

func controlFixture(t *testing.T) (root, cases *os.Root, id string) {
	id = "case-" + strings.Repeat("a", 32)
	open := func(dir string) *os.Root {
		r, e := os.OpenRoot(dir)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { r.Close() })
		return r
	}
	root, cases = open(t.TempDir()), open(t.TempDir())
	if cases.Mkdir(id, 0700) != nil {
		t.Fatal("fixture")
	}
	return
}
func write(t *testing.T, r *os.Root, name, text string) {
	t.Helper()
	if e := r.WriteFile(name, []byte(text), 0600); e != nil {
		t.Fatal(e)
	}
}
func selfLock(t *testing.T, root *os.Root, id string) {
	t.Helper()
	if _, _, e := (QueueHost{Root: root, Case: id}).acquire(time.Now(), "run", "result"); e != nil {
		t.Fatal(e)
	}
}

func TestStopResume(t *testing.T) {
	now := time.Now
	for _, x := range []struct {
		name        string
		relay, mine bool // relay stop expected afterwards, and whether it is listed
	}{{"idle", false, false}, {"running", true, true}, {"dead", false, false}, {"reused-pid", false, false}, {"dead-relay-running", true, true}, {"foreign-stop", true, false}, {"broken-lock", false, false}, {"unknown-start", true, true}} {
		t.Run(x.name, func(t *testing.T) {
			root, cases, id := controlFixture(t)
			gone := exec.Command("cmd", "/c", "exit")
			if gone.Run() != nil {
				t.Fatal("fixture")
			}
			lock := func(pid int, started any) {
				b, _ := json.Marshal(map[string]any{"case": id, "pid": pid, "started": started})
				write(t, root, "LOCK", string(b))
			}
			stop := id + "/relay/STOP"
			switch x.name {
			case "running", "foreign-stop":
				selfLock(t, root, id)
			case "dead", "dead-relay-running":
				lock(gone.Process.Pid, 1)
			case "reused-pid":
				lock(os.Getpid(), 1)
			case "unknown-start":
				lock(os.Getpid(), "unknown")
			case "broken-lock":
				write(t, root, "LOCK", "{")
			}
			if x.name == "foreign-stop" || x.name == "dead-relay-running" {
				if cases.Mkdir(id+"/relay", 0700) != nil {
					t.Fatal("fixture")
				}
				write(t, cases, map[string]string{"foreign-stop": stop, "dead-relay-running": id + "/relay/RUNNING"}[x.name], "other")
			}
			var want []string
			if x.mine {
				want = []string{id}
			}
			for range 2 { // A second stop must not forget the first one's relay.
				got, e := Stop(root, cases, now)
				if e != nil || !slices.Equal(got, want) || !present(root, "STOP") || present(cases, stop) != x.relay {
					t.Fatal(got, e)
				}
			}
			got, e := Resume(root, cases)
			if e != nil || !slices.Equal(got, want) || present(root, "STOP") || present(cases, stop) != (x.relay && !x.mine) {
				t.Fatal(got, e)
			}
			if _, e = Resume(root, cases); e != ErrNothing {
				t.Fatal(e)
			}
		})
	}
}

func TestStopSurvivesFailure(t *testing.T) {
	root, cases, id := controlFixture(t)
	selfLock(t, root, id)
	write(t, cases, id+"/relay", "not a folder")
	if _, e := Stop(root, cases, time.Now); e == nil || !present(root, "STOP") {
		t.Fatal("global stop lost", e)
	}
	// A hand-written or damaged stop is still honoured and can be resumed.
	write(t, root, "STOP", `{"relay_stops":["../x","`+id+`x"]}`)
	if got, e := Resume(root, cases); e != nil || len(got) != 0 || !present(cases, id+"/relay") {
		t.Fatal(got, e)
	}
	// If a relay stop cannot be cleared the global stop stays.
	if cases.Remove(id+"/relay") != nil || cases.MkdirAll(id+"/relay/STOP/child", 0700) != nil {
		t.Fatal("fixture")
	}
	write(t, root, "STOP", `{"relay_stops":["`+id+`"]}`)
	if _, e := Resume(root, cases); e == nil || !present(root, "STOP") {
		t.Fatal("resumed", e)
	}
}

func TestReleaseHold(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local)
	now := func() time.Time { return at }
	daily := "runs/2026-01-02.jsonl"
	for _, mode := range []string{"ok", "damaged", "none", "bad-daily", "bad-mirror", "bad-id"} {
		t.Run(mode, func(t *testing.T) {
			root, cases, id := controlFixture(t)
			hold := "holds/" + id + ".json"
			if root.Mkdir("holds", 0700) != nil || root.Mkdir("runs", 0700) != nil {
				t.Fatal("fixture")
			}
			if mode != "none" {
				write(t, root, hold, map[bool]string{true: "{", false: `{"case":"` + id + `","kind":"crash"}`}[mode == "damaged"])
			}
			if mode == "bad-daily" {
				write(t, root, daily, "{}")
			}
			if mode == "bad-mirror" {
				write(t, cases, id+"/"+caseJournal, "{}")
			}
			target := id
			if mode == "bad-id" {
				target = "../" + id
			}
			e := ReleaseHold(root, cases, target, strings.Repeat("あ", 2001), now)
			ok := mode == "ok" || mode == "damaged"
			if (e == nil) != ok || present(root, hold) != (!ok && mode != "none") || errors.Is(e, ErrNothing) != (mode == "none") {
				t.Fatal(e)
			}
			if !ok {
				return
			}
			a, _ := root.ReadFile(daily)
			b, _ := cases.ReadFile(id + "/" + caseJournal)
			var row struct {
				Event, Day, At, Case, Note string
				Previous                   map[string]string
			}
			if string(a) != string(b) || json.Unmarshal(a, &row) != nil || row.Event != "release_hold" || row.Case != id || row.At != "2026-01-02T03:04:05" || len([]rune(row.Note)) != 2000 || row.Previous["case"] != id {
				t.Fatal(string(a))
			}
			if _, _, _, e := usage(a, "2026-01-02", limits{}); e != nil {
				t.Fatal("usage", e)
			}
			if ReleaseHold(root, cases, id, "", now) != ErrNothing {
				t.Fatal("twice")
			}
		})
	}
}
