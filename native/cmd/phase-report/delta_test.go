package main

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestCompact(t *testing.T) {
	now := time.Now()
	makeReport := func(rev int) report {
		r := report{Scope: reportScope("parent", "owner", "from"), Revision: rev, AsOf: now.Add(time.Duration(rev) * time.Second), Evidence: map[string]audit{}, Handoff: handoff{Revision: rev, State: "ready"}}
		for i := 0; i < 20; i++ {
			id := fmt.Sprint(i)
			r.Evidence[id] = audit{Stage: "test"}
			r.Handoff.Steps = append(r.Handoff.Steps, step{ID: id, Actions: []string{"test", "review"}})
		}
		return r
	}
	a, b := makeReport(1), makeReport(2)
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		input string
		delta bool
	}{
		{string(raw) + "\r\n", true},
		{`{"Future":true,` + string(raw[1:]), false},
		{`{"Revision":4,` + string(raw[1:]), false},
	} {
		var prior report
		if err := json.Unmarshal([]byte(tc.input), &prior); err != nil {
			t.Fatal(err)
		}
		got, err := compactFrom([]byte(tc.input), prior, b)
		if _, ok := got.(changes); err != nil || ok != tc.delta {
			t.Fatal(err, got)
		}
	}

	for _, scope := range []string{reportScope("other", "owner", "from"), reportScope("parent", "other", "from"), reportScope("parent", "owner", "")} {
		other := a
		other.Scope = scope
		if _, e := compact(other, b); e == nil {
			t.Fatal("mismatched scope")
		}
	}
	legacy := a
	legacy.Scope = ""
	full, e := compact(legacy, b)
	if r, ok := full.(report); e != nil || !ok || r.Revision != b.Revision {
		t.Fatal("legacy baseline")
	}

	if _, e := compact(b, a); e == nil {
		t.Fatal("old target")
	}
	b.Monitor = "stale_or_clock_error"
	b.Handoff.State = "blocked"
	b.Handoff.Steps = nil
	b.Evidence["2"] = audit{Stage: "blocked"}
	delete(b.Evidence, "3")
	x, e := compact(a, b)
	d, ok := x.(changes)
	if e != nil || !ok || d.Scope != b.Scope || d.State != "blocked" || d.Monitor != b.Monitor || len(d.Order) != 0 || len(d.Evidence) != 1 || len(d.Removed) != 1 || d.Removed[0] != "3" {
		t.Fatal(x, e)
	}
	b = makeReport(2)
	b.Handoff.Steps[2].Actions = []string{"review"}
	x, e = compact(a, b)
	d, ok = x.(changes)
	if e != nil || !ok || len(d.Steps) != 1 || len(d.Order) != 20 || d.Steps[0].ID != "2" {
		t.Fatal(x, e)
	}
}

func TestRestoreContext(t *testing.T) {
	old := report{Scope: "same", Revision: 1, Evidence: map[string]audit{"gone": {Stage: "test"}}, Handoff: handoff{Steps: []step{{ID: "a"}, {ID: "b"}}}}
	now := time.Now()
	b := step{ID: "b", Actions: []string{"review"}}
	current := report{Scope: "same", Revision: 2, AsOf: now, Evidence: map[string]audit{"b": {Stage: "review"}}, Handoff: handoff{Revision: 2, Steps: []step{b, {ID: "a"}}}}
	d := changes{Scope: "same", AsOf: now, BaseRevision: 1, Revision: 2, Order: []string{"b", "a"}, Steps: []step{b}, Evidence: current.Evidence, Removed: []string{"gone"}}
	check := func(d changes, want bool) {
		t.Helper()
		raw, e := json.Marshal(d)
		if e != nil || reconstructs(old, current, raw) != want {
			t.Fatal(d, e)
		}
	}
	check(d, true)
	for _, mutate := range []func(*changes){
		func(d *changes) { d.Steps = nil },
		func(d *changes) { d.Order = []string{"a", "b"} },
		func(d *changes) { d.Order = []string{"b", "b"} },
		func(d *changes) { d.Order = []string{"b", "unknown"} },
		func(d *changes) { d.Removed = nil },
		func(d *changes) { d.Evidence = nil },
		func(d *changes) { d.Monitor = "blocked" },
		func(d *changes) { d.AsOf = now.Add(time.Second) },
		func(d *changes) { d.Next.Action = "accept" },
		func(d *changes) { d.Open = 1 },
		func(d *changes) { d.Deferred = map[string]string{"b": "hold"} },
	} {
		changed := d
		mutate(&changed)
		check(changed, false)
	}
	if len(old.Evidence) != 1 || old.Evidence["gone"].Stage != "test" {
		t.Fatal("base mutated")
	}
}
