package autopilot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func number(n int) string { return fmt.Sprintf("case-%032d", n) }

func putSlot(t *testing.T, root *os.Root, name, id, project string, more map[string]any) {
	t.Helper()
	m := map[string]any{"case": id, "project": project, "run_id": "run-" + id[len(id)-2:], "pid": os.Getpid(), "day": "2026-01-02", "at": "2026-01-02T03:04:05"}
	for k, v := range more {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	write(t, root, name, string(b))
}

func TestOccupied(t *testing.T) {
	one := []slot{{Case: number(1), Project: `C:\Work\One`}}
	for _, x := range []struct {
		others   []slot
		id       int
		project  string
		parallel int
		want     bool
	}{
		{nil, 1, `C:\work\one`, 1, false},
		{one, 2, `C:\work\two`, 1, true},
		{one, 2, `C:\work\two`, 2, false},
		{one, 1, `C:\work\two`, 2, true},
		{one, 2, `c:/WORK/one/`, 2, true},
		{one, 2, `C:\work\one\part`, 2, true},
		{one, 2, `C:\work`, 2, true},
		{one, 2, `C:\work\one-more`, 2, false},
		{one, 2, `C:\work\..one`, 2, false},
		{one, 2, `D:\work\one`, 2, false},
		{[]slot{{}}, 2, `C:\work\two`, 3, true},
		{[]slot{{Case: number(1)}}, 2, `C:\work\two`, 3, true},
	} {
		if got := occupied(x.others, number(x.id), x.project, x.parallel); got != x.want {
			t.Error(x, got)
		}
	}
}

func TestPreviewParallel(t *testing.T) {
	root, _, _ := controlFixture(t)
	at := time.Date(2026, 1, 2, 23, 30, 0, 0, time.Local)
	preview := func() Decision {
		t.Helper()
		d, e := Preview(root, at, func(string, string) bool { return true })
		if e != nil {
			t.Fatal(e)
		}
		return d
	}
	write(t, root, "schedule.json", `{"entries":[{"case":"`+number(1)+`","project":"C:\\a"},{"case":"`+number(2)+`","project":"C:\\A\\x"},{"case":"`+number(3)+`","project":"C:\\c"}]}`)
	putSlot(t, root, "LOCK-2", number(1), `C:\a`, nil)
	if d := preview(); d.Why != "lock" {
		t.Fatal("one at a time is the default", d)
	}
	write(t, root, "limits.json", `{"max_parallel":2}`)
	if d := preview(); d.Case != number(3) || !slices.Equal(d.Skipped, []string{number(1), number(2)}) {
		t.Fatal(d)
	}
	if !Blocked(root, number(3)) {
		t.Fatal("a queue run must have the scheduler to itself")
	}
	putSlot(t, root, "LOCK", number(4), `C:\d`, nil)
	if d := preview(); d.Why != "lock" {
		t.Fatal("full", d)
	}
	write(t, root, "limits.json", `{"max_parallel":3}`)
	if d := preview(); d.Case != number(3) {
		t.Fatal(d)
	}
	write(t, root, "LOCK", "{")
	if d := preview(); d.Why != "lock" {
		t.Fatal("unreadable", d)
	}
	for _, bad := range []string{"0", "4", "null"} {
		if _, e := parseLimits([]byte(`{"max_parallel":` + bad + `}`)); e == nil {
			t.Error(bad)
		}
	}
	if _, e := parseLimits([]byte(`{"max_parallel":2,"max_minutes_per_day":2880,"max_runs_per_day":96}`)); e != nil {
		t.Error(e)
	}
	if _, e := parseLimits([]byte(`{"max_parallel":2,"max_minutes_per_day":2881}`)); e == nil {
		t.Error("minutes")
	}
}

// Many starters at once never end up with two runs that rule each other out.
func TestReserveTogether(t *testing.T) {
	root, _, _ := controlFixture(t)
	write(t, root, "limits.json", `{"max_parallel":2}`)
	var mu sync.Mutex
	running, most, won := map[int]bool{}, 0, 0
	var wg sync.WaitGroup
	for i := range 60 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n := i % 3 // Cases 0 and 1 share a folder.
			project := `C:\shared`
			if n == 2 {
				project = `C:\other`
			}
			for range 40 {
				_, reserve := ScheduledReservation(root, number(n), project)
				release, e := reserve()
				if e != nil {
					continue
				}
				mu.Lock()
				if running[n] || n < 2 && running[1-n] {
					t.Error("together", n, running)
				}
				running[n] = true
				won++
				most = max(most, len(running))
				mu.Unlock()
				time.Sleep(time.Millisecond)
				mu.Lock()
				delete(running, n)
				mu.Unlock()
				if e = release(); e != nil {
					t.Error(e)
				}
			}
		}()
	}
	wg.Wait()
	if won == 0 || len(taken(root)) != 0 {
		t.Fatal(won, taken(root))
	}
	t.Log("reservations", won, "most at once", most)
}

// No run starts while the installed version is replaced or left half replaced.
func TestReserveWhileSwitching(t *testing.T) {
	root, _, _ := controlFixture(t)
	base := t.TempDir()
	pointer := filepath.Join(filepath.Dir(root.Name()), "ai-org-home.txt")
	put := func(path, text string) {
		if e := os.WriteFile(path, []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
	}
	try := func(want bool) {
		t.Helper()
		_, reserve := ScheduledReservation(root, number(1), `C:\a`)
		release, e := reserve()
		if (e == nil) != want {
			t.Fatal(e)
		}
		if e == nil && release() != nil {
			t.Fatal("release")
		}
		_, free, e := (QueueHost{Root: root, Case: number(1)}).acquire(time.Now(), "run", "result")
		if (e == nil) != want {
			t.Fatal("queue", e)
		}
		if e == nil && !free() {
			t.Fatal("release")
		}
		if len(taken(root)) != 0 {
			t.Fatal("left a reservation")
		}
	}
	if _, e := os.Lstat(pointer); e == nil {
		t.Fatal("fixture has a version")
	}
	try(true)
	put(pointer, filepath.Join(base, "v1.0.0")+"\r\n")
	defer os.Remove(pointer)
	try(true)
	history := filepath.Join(base, "release-history.jsonl")
	record := func(result string) string {
		return fmt.Sprintf(`{"At":"2026-12-30T00:00:00Z","From":"v1.0.0","To":"v1.0.1","Revision":"%s","Result":"%s","Changes":""}`+"\n", strings.Repeat("a", 40), result)
	}
	for _, content := range []string{"{", record("begin"), record("begin") + record("manual-intervention") + record("activation-failed")} {
		put(history, content)
		try(false)
		write(t, root, "STOP", "{}")
		if _, e := Resume(root, root); e != ErrBlocked || !present(root, "STOP") {
			t.Fatal("resume", e)
		}
		if root.Remove("STOP") != nil {
			t.Fatal("cleanup STOP")
		}
	}
	put(history, record("begin")+record("restored")+record("activation-failed"))
	try(true)
	if os.Remove(history) != nil {
		t.Fatal("cleanup")
	}
	for _, name := range []string{"release.lock", "release-pending.json"} {
		put(filepath.Join(base, name), "")
		try(false)
		if e := os.Remove(filepath.Join(base, name)); e != nil {
			t.Fatal(e)
		}
		try(true)
	}
	for _, text := range []string{"", "v1.0.0", "..\\v1.0.0"} {
		put(pointer, text)
		try(false)
	}
	if e := os.Remove(pointer); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(pointer, 0700); e != nil {
		t.Fatal(e)
	}
	try(false)
}

func TestReservationGuard(t *testing.T) {
	root, _, _ := controlFixture(t)
	write(t, root, "limits.json", `{"max_parallel":2}`)
	guard, reserve := ScheduledReservation(root, number(1), `C:\a`)
	if guard() != nil {
		t.Fatal("free")
	}
	release, e := reserve()
	if e != nil || guard() != nil {
		t.Fatal(e)
	}
	// A later run gives way. It does not disturb this one.
	write(t, root, "LOCK-2", "")
	if guard() != nil {
		t.Fatal("disturbed")
	}
	if other, _ := ScheduledReservation(root, number(2), `C:\b`); other() == nil {
		t.Fatal("full")
	}
	if e = root.Remove("LOCK-2"); e != nil {
		t.Fatal(e)
	}
	if other, _ := ScheduledReservation(root, number(2), ""); other() == nil {
		t.Fatal("no folder")
	}
	if _, _, e = (QueueHost{Root: root, Case: number(2)}).acquire(time.Now(), "run", "result"); e == nil {
		t.Fatal("queue beside another run")
	}
	other, reserveOther := ScheduledReservation(root, number(2), `C:\b`)
	done, e := reserveOther()
	if e != nil || other() != nil || guard() != nil || !present(root, "LOCK-2") {
		t.Fatal(e)
	}
	if release() != nil || present(root, "LOCK") || other() != nil || done() != nil || len(taken(root)) != 0 {
		t.Fatal("release")
	}
}

// Two runs write their records through each other without losing any.
func TestJournalsTogether(t *testing.T) {
	root, cases, _ := controlFixture(t)
	now := func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local) }
	const rounds = 15
	write(t, root, limitsFile, `{"max_parallel":2,"max_runs_per_day":48,"max_runs_per_case_per_day":48}`)
	var wg sync.WaitGroup
	for n := 1; n <= 2; n++ {
		id := number(n)
		if e := cases.Mkdir(id, 0700); e != nil {
			t.Fatal(e)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range rounds {
				name := slots[n]
				b, _ := json.Marshal(map[string]any{"case": id, "run_id": fmt.Sprintf("r%d-%d", n, i), "pid": os.Getpid(), "day": "2026-01-02", "at": "2026-01-02T03:04:05"})
				if e := root.WriteFile(name, b, 0600); e != nil {
					t.Error(e)
					return
				}
				begin, end, _ := ScheduledJournal(root, cases, Decision{Case: id, Mode: "watch", Minutes: 30}, `C:\p`, nil, now)
				if e := begin(); e != nil {
					t.Error("begin", e)
				}
				if e := end(true, time.Minute); e != nil {
					t.Error("end", e)
				}
			}
		}()
	}
	wg.Wait()
	b, e := root.ReadFile("runs/2026-01-02.jsonl")
	if e != nil {
		t.Fatal(e)
	}
	l, _ := parseLimits([]byte("{}"))
	runs, minutes, per, e := usage(b, "2026-01-02", l)
	if e != nil || runs != 2*rounds || minutes != 2*rounds || per[number(1)] != rounds {
		t.Fatal(runs, minutes, per, e)
	}
}

// Two runs chosen for the last place of the day: one starts, the other leaves
// no record and no hold.
func TestLastPlaceOfTheDay(t *testing.T) {
	for _, limit := range []string{`"max_runs_per_day":1`, `"max_minutes_per_day":60`} {
		root, cases, _ := controlFixture(t)
		now := func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local) }
		write(t, root, limitsFile, `{"max_parallel":2,`+limit+`}`)
		if e := root.Mkdir("holds", 0700); e != nil {
			t.Fatal(e)
		}
		worked := 0
		for n := 1; n <= 2; n++ {
			if e := cases.Mkdir(number(n), 0700); e != nil {
				t.Fatal(e)
			}
			putSlot(t, root, slots[n], number(n), `C:\p`, nil)
			begin, end, hold := ScheduledJournal(root, cases, Decision{Case: number(n), Mode: "watch", Minutes: 60}, `C:\p`, nil, now)
			e := JournalScheduled(t.Context(), time.Hour, begin, func() error { return nil }, func(context.Context) error { worked++; return nil }, end, hold)
			if n == 1 && e != nil {
				t.Fatal(e)
			}
			if limit == `"max_minutes_per_day":60` && n == 1 {
				// The first one took no time at all, so book the whole hour again.
				write(t, root, "runs/2026-01-02.jsonl", `{"event":"start","day":"2026-01-02","case":"`+number(1)+`","run_id":"run-01"}`+"\n")
			}
			if n == 2 && !errors.Is(e, errNoRoom) {
				t.Fatal("second", e)
			}
		}
		if worked != 1 || present(root, "holds/"+number(2)+".json") || present(cases, number(2)+"/"+caseJournal) {
			t.Fatal(limit, worked)
		}
	}
}

func TestJournalGateWaits(t *testing.T) {
	root, _, _ := controlFixture(t)
	old := gateWait
	gateWait = 50 * time.Millisecond
	defer func() { gateWait = old }()
	e := journalTurn(root, func() error {
		if journalTurn(root, func() error { return nil }) != ErrBlocked {
			t.Error("two writers")
		}
		return nil
	})
	if e != nil || journalTurn(root, func() error { return nil }) != nil || journalTurn(nil, nil) != ErrBlocked {
		t.Fatal(e)
	}
}

func TestStopAndRecoverEverySlot(t *testing.T) {
	root, cases, _ := controlFixture(t)
	gone := exec.Command("cmd", "/c", "exit")
	if gone.Run() != nil {
		t.Fatal("fixture")
	}
	for n := 1; n <= 3; n++ {
		if e := cases.MkdirAll(number(n)+"/relay", 0700); e != nil {
			t.Fatal(e)
		}
		putSlot(t, root, slots[n-1], number(n), "", map[string]any{"started": "unknown"})
	}
	write(t, cases, number(2)+"/relay/STOP", "other") // Not ours.
	placed, e := Stop(root, cases, time.Now)
	if e != nil || !slices.Equal(placed, []string{number(1), number(3)}) || !present(cases, number(3)+"/relay/STOP") {
		t.Fatal(placed, e)
	}
	if placed, e = Resume(root, cases); e != nil || len(placed) != 2 || present(cases, number(1)+"/relay/STOP") || !present(cases, number(2)+"/relay/STOP") {
		t.Fatal(placed, e)
	}
	// One of the folders cannot be reached. The others are asked to stop all the same.
	putSlot(t, root, "LOCK", number(9), "", map[string]any{"started": "unknown"})
	if placed, e = Stop(root, cases, time.Now); e == nil || !slices.Equal(placed, []string{number(3)}) || !present(root, "STOP") {
		t.Fatal(placed, e)
	}
	if _, e = Resume(root, cases); e != nil {
		t.Fatal(e)
	}

	putSlot(t, root, "LOCK", number(1), "", map[string]any{"started": "unknown"})
	putSlot(t, root, "LOCK-2", number(2), "", map[string]any{"pid": gone.Process.Pid, "started": 1})
	if e = root.Remove("LOCK-3"); e != nil {
		t.Fatal(e)
	}
	tidy := func(id, _ string) ([]string, error) {
		if id != number(2) {
			t.Error("touched a live run", id)
		}
		return nil, nil
	}
	if action, e := RecoverStale(root, cases, time.Now, tidy); action != "recover" || e != nil || present(root, "LOCK-2") || !present(root, "LOCK") || !present(root, "holds/"+number(2)+".json") {
		t.Fatal(action, e)
	}
	if action, e := RecoverStale(root, cases, time.Now, tidy); action != "wait" || e != nil {
		t.Fatal(action, e)
	}
}

func TestReserved(t *testing.T) {
	root, _, _ := controlFixture(t)
	putSlot(t, root, "LOCK", number(1), `C:\a`, nil)
	putSlot(t, root, "LOCK-3", number(2), `C:\b`, nil)
	if id, e := Reserved(root.Name(), "run-02", os.Getpid()); id != number(2) || e != nil {
		t.Fatal(id, e)
	}
	for _, x := range []struct {
		run string
		pid int
	}{{"", os.Getpid()}, {"run-03", os.Getpid()}, {"run-02", os.Getpid() + 1}} {
		if id, e := Reserved(root.Name(), x.run, x.pid); e == nil {
			t.Error(x, id)
		}
	}
	if _, e := Reserved(root.Name()+strings.Repeat("x", 5), "run-02", os.Getpid()); e == nil {
		t.Error("folder")
	}
	if run, owned, e := LockedRun(root, number(2)); run != "run-02" || e != nil || owned() != nil {
		t.Fatal(run, e)
	} else if write(t, root, "LOCK-3", "{}"); owned() == nil {
		t.Fatal("replaced")
	}
}
