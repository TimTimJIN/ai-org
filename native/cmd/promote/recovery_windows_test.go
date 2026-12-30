package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func passes(string) error { return nil }

func contents(t *testing.T, r release, name string) string {
	t.Helper()
	b, e := os.ReadFile(filepath.Join(r.Base, name))
	if e != nil && !os.IsNotExist(e) {
		t.Fatal(e)
	}
	return string(b)
}

func selects(t *testing.T, r release, tag string) {
	t.Helper()
	must(t, replace(r.pointer(), []byte(filepath.Join(r.Base, tag)+"\r\n")))
}

// die ends the process around the write of one record, as a power cut would.
func die(result string, written bool) {
	write := writeRecord
	writeRecord = func(f *os.File, b []byte) error {
		if !bytes.Contains(b, []byte(`"Result":"`+result+`"`)) {
			return write(f, b)
		}
		if written {
			if write(f, b) != nil {
				os.Exit(1)
			}
		}
		os.Exit(17)
		return nil
	}
}

var stops = map[string]struct{ selected, repaired string }{ // What the stop leaves and what the person selects.
	"announcing": {"v1.0.0", "v1.0.0"},
	"announced":  {"v1.0.0", "v1.0.0"},
	"begin":      {"v1.0.0", "v1.0.0"},
	"pointer":    {"v1.0.1", "v1.0.0"},
	"restored":   {"v1.0.0", "v1.0.0"},
	"activated":  {"v1.0.1", "v1.0.1"},

	"manual-intervention": {"v1.0.0", "v1.0.0"},
}

// stoppedChild is the process that TestRecoverStopped starts and loses.
func stoppedChild(t *testing.T, b, stage string) {
	var r release
	if json.Unmarshal([]byte(b), &r) != nil || !strings.HasPrefix(r.Data, os.TempDir()) || !strings.HasPrefix(r.Base, os.TempDir()) || r.From != "v1.0.0" || r.To != "v1.0.1" {
		t.Fatal("fixture")
	}
	switch stage {
	case "announcing":
		die("pending", true) // The temporary file is whole but has no name yet.
	case "announced":
		die("begin", false)
	default:
		die(stage, true)
	}
	n := 0
	_ = exclusive(filepath.Join(r.Base, "release.lock"), func() error {
		return r.switchVersion(func(string) error {
			n++
			if n == 3 && stage == "pointer" {
				os.Exit(17)
			}
			if n == 3 && stage == "restored" || n >= 3 && stage == "manual-intervention" {
				return invalid
			}
			return nil
		}, "fixture")
	})
	t.Fatal("unexpected")
}

func TestRecoverStopped(t *testing.T) {
	if b := os.Getenv("PROMOTE_STOPPED"); b != "" {
		stoppedChild(t, b, os.Getenv("PROMOTE_STAGE"))
		return
	}
	for stage, want := range stops {
		for _, history := range []string{"new", "prepared", "used"} {
			t.Run(stage+" "+history, func(t *testing.T) {
				t.Parallel()
				r := synthetic(t)
				if history == "prepared" { // No earlier switch, so no release-previous.txt.
					must(t, r.record("prepared", ""))
				}
				if history == "used" {
					older := r
					older.From, older.To = "v0.9.0", r.From
					must(t, older.record("begin", ""))
					must(t, older.record("activated", ""))
					must(t, os.WriteFile(filepath.Join(r.Base, "release-previous.txt"), []byte("v0.9.0"), 0600))
				}
				b, e := json.Marshal(r)
				must(t, e)
				c := exec.Command(os.Args[0], "-test.run=^TestRecoverStopped$")
				c.Env = append(os.Environ(), "PROMOTE_STOPPED="+string(b), "PROMOTE_STAGE="+stage)
				var x *exec.ExitError
				if !errors.As(c.Run(), &x) || x.ExitCode() != 17 {
					t.Fatal("child")
				}
				if v, e := r.current(); e != nil || v != want.selected {
					t.Fatal(v, e)
				}
				if blocked(r.Base) != (stage != "announcing") {
					t.Fatal("wrong state")
				}
				if r.confirmRecovery(passes) == nil {
					t.Fatal("lock ignored")
				}
				must(t, os.Remove(filepath.Join(r.Base, "release.lock"))) // By the person.
				if stage == "announcing" {
					must(t, r.idle(func() error { return r.switchVersion(passes, "again") }))
					return
				}
				// The other version must not pass.
				other := r.From
				if want.repaired == r.From {
					other = r.To
				}
				selects(t, r, other)
				if e := r.confirmRecovery(passes); !errors.Is(e, invalid) || !strings.Contains(e.Error(), "must select "+want.repaired) {
					t.Fatal(e)
				}
				selects(t, r, want.repaired)
				before := contents(t, r, "release-history.jsonl")
				must(t, r.confirmRecovery(passes))
				after := contents(t, r, "release-history.jsonl")
				// The first record of a new history gets its name after the write, so
				// this stop comes before begin.
				unnamed := stage == "announced" || stage == "begin" && history == "new"
				open := !unnamed && (stage == "begin" || stage == "pointer" || stage == "manual-intervention")
				if !strings.HasPrefix(after, before) || (after != before) != open || open && !strings.Contains(after[len(before):], `"Result":"recovered"`) {
					t.Fatal(after)
				}
				if v, e := r.current(); e != nil || v != want.repaired || blocked(r.Base) || absent(filepath.Join(r.Data, "autopilot", "STOP")) {
					t.Fatal(v, e)
				}
				if !unnamed && previous(r.Base) != r.From {
					t.Fatal(previous(r.Base))
				}
				if e := r.confirmRecovery(passes); e == nil || !strings.Contains(e.Error(), "nothing is unfinished") {
					t.Fatal(e)
				}
				if want.repaired == r.From {
					must(t, r.idle(func() error { return r.switchVersion(passes, "again") }))
				}
			})
		}
	}
}

func TestRecoverRefuses(t *testing.T) {
	other := strings.Repeat("2", 40)
	for name, c := range map[string]struct {
		records []string
		pending bool
		to      bool // The new version is selected.
		change  func(*testing.T, *release)
		reason  string
	}{
		"activated, other note":     {[]string{"begin", "activated"}, true, true, func(t *testing.T, r *release) { writePending(t, *r, "other") }, "does not match"},
		"activated, other previous": {[]string{"begin", "activated"}, true, true, func(t *testing.T, r *release) { must(t, os.Remove(filepath.Join(r.Base, "release-previous.txt"))) }, "does not match"},
		"activated, old selected":   {[]string{"begin", "activated"}, true, false, nil, "must select v1.0.1"},
		"activated, no pending":     {[]string{"begin", "activated"}, false, true, nil, "nothing is unfinished"},
		"activated, other manifest": {[]string{"begin", "activated"}, true, true, func(t *testing.T, r *release) { r.Revision = other }, "another manifest"},
		"begin, other note":         {[]string{"begin"}, true, false, func(t *testing.T, r *release) { writePending(t, *r, "other") }, "does not match"},
		"begin, other manifest":     {[]string{"begin"}, false, false, func(t *testing.T, r *release) { r.Revision = other }, "another manifest"},
		"begin, new selected":       {[]string{"begin"}, true, true, nil, "must select v1.0.0"},
		"no begin, new selected":    {nil, true, true, nil, "must select v1.0.0"},
		"no begin, other manifest":  {nil, true, false, func(t *testing.T, r *release) { r.Revision = other }, "another manifest"},
		"no begin, torn pending": {nil, true, false, func(t *testing.T, r *release) {
			must(t, os.WriteFile(filepath.Join(r.Base, "release-pending.json"), []byte(`{"At":`), 0600))
		}, "pending.json is broken"},
		"torn history": {[]string{"begin"}, true, false, func(t *testing.T, r *release) {
			must(t, os.WriteFile(filepath.Join(r.Base, "release-history.jsonl"), []byte(`{"At":`), 0600))
		}, "history.jsonl is broken"},
		"nothing": {nil, false, false, nil, "nothing is unfinished"},
	} {
		t.Run(name, func(t *testing.T) {
			r := synthetic(t)
			for _, result := range c.records {
				must(t, r.record(result, "fixture"))
			}
			must(t, os.WriteFile(filepath.Join(r.Base, "release-previous.txt"), []byte(r.From), 0600))
			if c.pending {
				writePending(t, r, "fixture")
			}
			if c.to {
				selects(t, r, r.To)
			}
			if c.change != nil {
				c.change(t, &r)
			}
			before := contents(t, r, "release-history.jsonl") + contents(t, r, "release-pending.json")
			if e := r.confirmRecovery(passes); !errors.Is(e, invalid) || !strings.Contains(e.Error(), c.reason) {
				t.Fatal(e)
			}
			if before != contents(t, r, "release-history.jsonl")+contents(t, r, "release-pending.json") {
				t.Fatal("changed")
			}
		})
	}
}

func writePending(t *testing.T, r release, changes string) {
	t.Helper()
	b, e := json.Marshal(entry{At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), From: r.From, To: r.To, Revision: r.Revision, Result: "pending", Changes: changes})
	must(t, e)
	must(t, os.WriteFile(filepath.Join(r.Base, "release-pending.json"), b, 0600))
}

// The clock may go back, and older releases added the display note to begin only.
func TestRecoverOlderRecord(t *testing.T) {
	r := synthetic(t)
	must(t, r.record("begin", "fixture [display=off; Claude only; open major=0]"))
	must(t, os.WriteFile(filepath.Join(r.Base, "release-previous.txt"), []byte("\ufeffv1.0.0\r\n"), 0600))
	must(t, r.record("manual-intervention", "fixture [display=off; Claude only; open major=0]"))
	writePending(t, r, "fixture")
	must(t, r.confirmRecovery(passes))
	if blocked(r.Base) {
		t.Fatal("blocked")
	}
}

// Another program holds release-pending.json when the switch is complete.
func TestLeftoverPending(t *testing.T) {
	r := synthetic(t)
	pending := filepath.Join(r.Base, "release-pending.json")
	var held syscall.Handle
	n := 0
	e := r.idle(func() error {
		return r.switchVersion(func(string) error {
			if n++; n == 3 {
				name, e := syscall.UTF16PtrFromString(pending)
				must(t, e)
				held, e = syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0, 0)
				must(t, e)
			}
			return nil
		}, "fixture")
	})
	if !errors.Is(e, errLeftover) {
		t.Fatal(e)
	}
	if r.confirmRecovery(passes) == nil {
		t.Fatal("still held")
	}
	must(t, syscall.CloseHandle(held))
	must(t, r.confirmRecovery(passes))
	if v, e := r.current(); e != nil || v != r.To || blocked(r.Base) {
		t.Fatal(v, e)
	}
}

// confirm-recovery itself may stop between its record and its clean-up.
func TestRecoverAgain(t *testing.T) {
	r := synthetic(t)
	must(t, r.record("begin", "fixture"))
	writePending(t, r, "fixture")
	name, e := syscall.UTF16PtrFromString(filepath.Join(r.Base, "release-pending.json"))
	must(t, e)
	held, e := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0, 0)
	must(t, e)
	if r.confirmRecovery(passes) == nil || !blocked(r.Base) {
		t.Fatal("still held")
	}
	must(t, syscall.CloseHandle(held))
	must(t, r.confirmRecovery(passes))
	if blocked(r.Base) || strings.Count(contents(t, r, "release-history.jsonl"), "recovered") != 1 {
		t.Fatal(contents(t, r, "release-history.jsonl"))
	}
}

func TestRecordFailure(t *testing.T) {
	write := writeRecord
	defer func() { writeRecord = write }()
	failing := func(result, mode string) {
		writeRecord = func(f *os.File, b []byte) error {
			if !bytes.Contains(b, []byte(`"Result":"`+result+`"`)) {
				return write(f, b)
			}
			if mode == "part" || mode == "stuck" {
				b = b[:len(b)/2]
			}
			if e := write(f, b); e != nil {
				return e
			}
			if mode == "stuck" { // The part cannot be taken back.
				f.Close()
			}
			return errors.New("disk")
		}
	}
	for _, mode := range []string{"part", "sync"} {
		r := synthetic(t)
		failing("begin", mode)
		if r.record("begin", "") == nil || !absent(filepath.Join(r.Base, "release-history.jsonl")) {
			t.Fatal("first record")
		}
		writeRecord = write
		must(t, r.record("prepared", ""))
		before := contents(t, r, "release-history.jsonl")
		failing("begin", mode)
		if r.switchVersion(passes, "") == nil || contents(t, r, "release-history.jsonl") != before {
			t.Fatal("begin", mode)
		}
		writeRecord = write
		must(t, r.confirmRecovery(passes))
		failing("activated", mode)
		if e := r.switchVersion(passes, ""); e == nil || !strings.Contains(e.Error(), "previous release restored") {
			t.Fatal("activated", mode, e)
		}
		if v, e := r.current(); e != nil || v != r.From || blocked(r.Base) {
			t.Fatal(v, e)
		}
	}
	r := synthetic(t)
	must(t, r.record("prepared", ""))
	failing("activated", "stuck")
	if r.switchVersion(passes, "") == nil {
		t.Fatal("stuck")
	}
	writeRecord = write
	before := contents(t, r, "release-history.jsonl")
	if strings.HasSuffix(before, "\n") || r.record("activation-failed", "") == nil || contents(t, r, "release-history.jsonl") != before || !blocked(r.Base) {
		t.Fatal("wrote after a torn line")
	}
}

// Two writers never mix their lines.
func TestRecordWaits(t *testing.T) {
	r := synthetic(t)
	done := make(chan error)
	for range 8 {
		go func() { done <- r.record("prepared", "") }()
	}
	for range 8 {
		must(t, <-done)
	}
	if strings.Count(contents(t, r, "release-history.jsonl"), "\n") != 8 || blocked(r.Base) {
		t.Fatal("lost a line")
	}
}

// confirm-recovery reaches the checks from the command, whichever version is selected.
func TestRecoverCommand(t *testing.T) {
	r := synthetic(t)
	repo := t.TempDir()
	t.Chdir(repo)
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "x"}, {"tag", r.From}, {"tag", r.To}} {
		must(t, exec.Command("git", args...).Run())
	}
	r.Revision = git("", "rev-parse", "HEAD")
	// Leave the begin-only history for the refusal checks against r.From below.
	for _, tc := range []struct {
		tag     string
		results []string
	}{
		{r.To, []string{"begin", "activated"}},
		{r.From, []string{"begin"}},
	} {
		tag, results := tc.tag, tc.results
		must(t, os.RemoveAll(filepath.Join(r.Base, "release-history.jsonl")))
		for _, result := range results {
			must(t, r.record(result, "fixture"))
		}
		must(t, os.WriteFile(filepath.Join(r.Base, "release-previous.txt"), []byte(r.From), 0600))
		writePending(t, r, "fixture")
		selects(t, r, tag)
		if e := execute("confirm-recovery", r); e == nil || !strings.Contains(e.Error(), "the installed v1.0.0 did not pass") {
			t.Fatal(tag, e)
		}
	}
	// A refusal names its reason, also before the checks.
	home := filepath.Join(r.Base, r.From)
	must(t, os.Mkdir(filepath.Join(home, "native"), 0700))
	must(t, os.WriteFile(filepath.Join(home, "native", "ai-org.exe"), nil, 0600))
	for reason, prepare := range map[string]func(){
		"without one":             func() { must(t, os.WriteFile(r.pointer(), []byte("\ufeff"+home+"\r\n"), 0600)) },
		"must hold the full path": func() { must(t, os.WriteFile(r.pointer(), []byte(r.From), 0600)) },
		"no tag v1.0.0 here": func() {
			selects(t, r, r.From)
			must(t, exec.Command("git", "tag", "-d", r.From).Run())
		},
		"manifest needs": func() { r.Revision = "short" },
	} {
		old := r
		prepare()
		if e := execute("confirm-recovery", r); !errors.Is(e, invalid) || !strings.Contains(e.Error(), reason) {
			t.Fatal(reason, e)
		}
		r = old
		selects(t, r, r.From)
	}
}
