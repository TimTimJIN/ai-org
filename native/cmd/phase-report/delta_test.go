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
