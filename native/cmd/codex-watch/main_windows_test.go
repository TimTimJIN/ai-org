package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWatch(t *testing.T) {
	d := t.TempDir()
	m := monitor{d, filepath.Join(d, "test"), filepath.Join(d, "cfg"), "case-test", "here"}
	put := func(path, s string) {
		t.Helper()
		if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(path, []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
	}
	expect := func(s string) {
		t.Helper()
		if a := m.gate(); a != s {
			t.Fatal(a, s)
		}
	}
	expect("case_blocked")
	p := filepath.Join(d, "cases", m.id)
	control := filepath.Join(p, ".editing", "work-control.json")
	put(control, `{"state":"active","request_id":"a","confirmation":{"at":"2026-01-01T00:00:00Z"}}`)
	put(filepath.Join(p, "TASK.json"), "{}")
	expect("missing_automation")
	put(m.config, `status = "PAUSED"`)
	expect("paused")
	put(m.config, `status = "ACTIVE"`)
	expect("wrong_thread")
	put(m.config, "status = \"ACTIVE\"\ntarget_thread_id = \"here\"")
	expect("")
	if m.run("pulse") == nil {
		t.Fatal("missing watch")
	}
	if exists(m.state + ".pulse") {
		t.Fatal("rejected pulse created a heartbeat")
	}
	put(m.state+".pulse", "prior")
	put(m.state+".watch", "healthy")
	now := time.Now()
	for _, tc := range []struct{ watch, worker time.Time }{
		{now.Add(-3 * time.Minute), now},
		{now.Add(time.Minute), now},
		{now, now.Add(time.Minute)},
	} {
		if err := os.Chtimes(m.state+".watch", tc.watch, tc.watch); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(m.state+".pulse", tc.worker, tc.worker); err != nil {
			t.Fatal(err)
		}
		before := stamp(m.state + ".pulse")
		if m.run("pulse") == nil {
			t.Fatal("invalid clock accepted")
		}
		data, err := os.ReadFile(m.state + ".pulse")
		if err != nil || string(data) != "prior" || !stamp(m.state+".pulse").Equal(before) {
			t.Fatal("prior pulse overwritten")
		}
	}
	put(m.state+".pulse", "valid")
	if e := m.tickWith(func(s string) error { return errors.New(s) }); e != nil {
		t.Fatal(e)
	}
	if e := m.run("pulse"); e != nil {
		t.Fatal(e)
	}
	if m.sample(time.Now(), stamp(m.state+".watch")) != "healthy" {
		t.Fatal("pulse")
	}
	// Losing the watcher file must not fabricate a healthy observation,
	// even while the worker's pulse is still fresh.
	if err := os.Remove(m.state + ".watch"); err != nil {
		t.Fatal(err)
	}
	beforeLoss := stamp(m.state + ".pulse")
	missing := errors.New("synthetic alert failure")
	var notices []string
	for attempt := 0; attempt < 3; attempt++ {
		err := m.tickWith(func(s string) error {
			notices = append(notices, s)
			if attempt == 0 {
				return missing
			}
			return nil
		})
		if attempt == 0 {
			if !errors.Is(err, missing) || exists(m.state+".watch") || m.run("pulse") == nil {
				t.Fatal("lost observation masked after failed alert", err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
		if !stamp(m.state + ".pulse").Equal(beforeLoss) {
			t.Fatal("watcher changed worker pulse")
		}
	}
	if strings.Join(notices, ",") != "invalid_clock_or_missing,invalid_clock_or_missing" {
		t.Fatal("missing observation not retried", notices)
	}
	events, err := os.ReadFile(m.state + ".events")
	if err != nil || strings.Count(string(events), " invalid_clock_or_missing\n") != 2 ||
		!strings.HasSuffix(string(events), " healthy\n") {
		t.Fatal("incorrect observation history", err)
	}
	// An earlier healthy observation does not authorize a later pulse.
	for _, tc := range []struct{ name, marker, reason string }{
		{"stop", "autopilot/STOP", "stopped"},
		{"relay", "cases/case-test/relay/STOP", "stopped"},
		{"hold", "autopilot/holds/case-test.json", "held"},
	} {

		root := t.TempDir()
		x := monitor{root, filepath.Join(root, "test"), m.config, m.id, m.thread}
		if err := os.CopyFS(filepath.Join(root, "cases"), os.DirFS(filepath.Join(d, "cases"))); err != nil {
			t.Fatal(tc.name, err)
		}
		put(x.state+".watch", "healthy")
		put(x.state+".pulse", "before")
		before := stamp(x.state + ".pulse")
		if x.sample(time.Now(), stamp(x.state+".watch")) != "healthy" {
			t.Fatal(tc.name, "expected healthy observation")
		}
		marker := filepath.Join(root, tc.marker)
		put(marker, "stop")
		for i := 0; i < 2; i++ {
			if err := x.run("pulse"); err == nil || err.Error() != "blocked: "+tc.reason {
				t.Fatal(tc.name, "pulse after state change", err)
			}
			raw, err := os.ReadFile(x.state + ".pulse")
			if err != nil || string(raw) != "before" || !stamp(x.state+".pulse").Equal(before) || !exists(marker) {
				t.Fatal(tc.name, "prior pulse or stop changed")
			}
		}
	}
	old := time.Now().Add(-10 * time.Minute)
	if m.sample(time.Now(), old) != "watch_notify" {
		t.Fatal("resume")
	}
	if e := os.Chtimes(m.state+".watch", old, old); e != nil {
		t.Fatal(e)
	}
	failure := errors.New("simulated delivery failure")
	calls := 0
	send := func(s string) error {
		calls++
		if s != "watch_notify" {
			t.Fatal(s)
		}
		if calls == 1 {
			return failure
		}
		return nil
	}
	if e := m.tickWith(send); !errors.Is(e, failure) {
		t.Fatal(e)
	}
	if time.Since(stamp(m.state+".watch")) < 9*time.Minute {
		t.Fatal("lost pending outage")
	}
	if e := m.tickWith(func(string) error { return failure }); !errors.Is(e, failure) || time.Since(stamp(m.state+".watch")) < 9*time.Minute {
		t.Fatal("repeat failure", e)
	}
	if e := m.tickWith(send); e != nil || calls != 2 {
		t.Fatal(e, calls)
	}
	if e := m.deliver("watch_notify", time.Now(), send); e != nil || calls != 2 {
		t.Fatal("duplicate", e, calls)
	}
	fresh := monitor{state: m.state}
	deadline := stamp(m.state + ".alarm").Add(10 * time.Minute)
	if e := fresh.deliver("watch_notify", deadline.Add(-time.Nanosecond), send); e != nil || calls != 2 {
		t.Fatal("early repeat", e, calls)
	}
	if e := fresh.deliver("watch_notify", deadline, send); e != nil || calls != 3 {
		t.Fatal("reminder", e, calls)
	}
	if e := m.tickWith(send); e != nil || calls != 3 {
		t.Fatal("healthy", e, calls)
	}
	if b, e := os.ReadFile(m.state + ".alarm"); e != nil || len(b) != 0 {
		t.Fatal("alarm not cleared")
	}
	if e := os.Chtimes(m.state+".pulse", old, old); e != nil {
		t.Fatal(e)
	}
	if m.sample(time.Now(), time.Now()) != "worker_notify" {
		t.Fatal("worker")
	}
	put(control, "{")
	expect("case_blocked")
	put(filepath.Join(d, "autopilot", "holds", m.id+".json"), "")
	expect("held")
	put(filepath.Join(p, "relay", "STOP"), "")
	expect("stopped")
	if e := m.tickWith(send); e != nil || calls != 3 {
		t.Fatal("stopped", e, calls)
	}
	if m.run("pulse") == nil || !stamp(m.state+".pulse").Before(time.Now().Add(-time.Minute)) {
		t.Fatal("stop")
	}
}

func TestDialogEvidence(t *testing.T) {
	for _, tc := range []struct {
		code uintptr
		want string
	}{{1, "dialog_ok"}, {32000, "dialog_unconfirmed"}, {7, "dialog_unconfirmed"}, {0, "delivery_failed"}} {
		d := t.TempDir()
		m := monitor{d, filepath.Join(d, "state"), filepath.Join(d, "cfg"), "case-test", "test"}
		actual := 0
		fake := func(s string) (uintptr, error) {
			actual++
			if s != "case_blocked" && s != "missing_automation" {
				t.Fatal(s)
			}
			return tc.code, nil
		}
		if e := m.tickDialog(fake); e != nil || actual != 0 {
			t.Fatal(e, actual)
		}
		dir := filepath.Join(d, "cases", m.id)
		if e := os.MkdirAll(filepath.Join(dir, ".editing"), 0700); e != nil {
			t.Fatal(e)
		}
		for name, body := range map[string]string{"TASK.json": "{}", ".editing/work-control.json": `{"state":"active","request_id":"a","confirmation":{"at":"2026-01-01T00:00:00Z"}}`} {
			if e := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); e != nil {
				t.Fatal(e)
			}
		}
		for i := 0; i < 2; i++ {
			if e := m.tickDialog(fake); (e != nil) != (tc.code == 0) {
				t.Fatal(tc, e)
			}
		}
		raw, e := os.ReadFile(m.state + ".events")
		want := 1
		if tc.code == 0 {
			want = 2
		}
		if e != nil || actual != want || strings.Count(string(raw), " "+tc.want+"\n") != want || strings.Count(string(raw), " missing_automation\n") != 2 {
			t.Fatal(string(raw), actual, e)
		}
	}
}
