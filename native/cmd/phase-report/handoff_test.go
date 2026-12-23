package main

import (
	"ai-org/native/extensions/autopilot"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestHandoff(t *testing.T) {
	now := time.Now()
	b := autopilot.Board{Revision: 1, Owner: "here", Items: []autopilot.Work{
		{ID: "child", Requires: []string{"base"}},
		{ID: "base", Commit: "abcdef1", Priority: 1, Criteria: true, Tests: true, Claude: true, Gemini: true},
		{ID: "paused", Block: "user"},
		{ID: "watch", Observation: "day"},
		{ID: "new", Priority: 2, EstimateMinutes: 10},
	}}
	proof := map[string]audit{"child": {Stage: "unverified_commit"}, "base": {Stage: "review", Missing: []string{"gemini"}}, "paused": {}, "watch": {}, "new": {Stage: "unverified_commit"}}
	p := func() handoff {
		h, e := plan(b, b.Owner, "head", now, proof)
		if e != nil {
			t.Fatal(e)
		}
		return h
	}
	h := p()
	if h.State != "ready" || len(h.Steps) != 2 || h.Steps[0].ID != "base" || h.Steps[0].Actions[0] != "verify_gemini" || h.Steps[0].EstimateMinutes != nil || *h.Steps[1].EstimateMinutes != 10 || h.Deferred["child"] != "dependency" || h.Deferred["watch"] != "measuring" || h.Deferred["paused"] != "blocked" {
		t.Fatal(h)
	}
	proof["base"] = audit{Stage: "release_pending", Missing: []string{"installed"}}
	h = p()
	if h.Deferred["child"] != "dependency" || h.Deferred["base"] != "verify_installed" {
		t.Fatal(h)
	}
	proof["base"] = audit{Stage: "release_pending"}
	h = p()
	if h.Steps[0].ID != "child" || !slices.Equal(h.Steps[0].Actions, []string{"implement", "criteria", "tests", "claude", "gemini"}) {
		t.Fatal(h)
	}
	b.Pending = "new"
	h = p()
	if len(h.Steps) > 0 || h.State != "reconcile" {
		t.Fatal(h)
	}
	if _, e := plan(b, "old", "head", now, proof); e == nil {
		t.Fatal("old owner")
	}
}
func TestCurrent(t *testing.T) {
	d := t.TempDir()
	put := func(name string) {
		if e := os.WriteFile(filepath.Join(d, name), nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
	put("board-000000001.json")
	if current(d, 1) != nil {
		t.Fatal("latest")
	}
	put("board-000000002.json")
	if current(d, 1) == nil {
		t.Fatal("stale")
	}
	put("board-damaged.json")
	if current(d, 2) == nil {
		t.Fatal("damaged")
	}
}

func TestContradictoryAudit(t *testing.T) {
	now := time.Now()
	base := autopilot.Work{ID: "base", Criteria: true, Tests: true, Claude: true, Gemini: true, Commit: "abcdef1", Released: true, Accepted: true}
	b := autopilot.Board{Owner: "owner", Revision: 1, Items: []autopilot.Work{base}}
	proof := map[string]audit{"base": {Stage: "accepted", Missing: []string{"acceptance"}}}
	check := func(want string) handoff {
		t.Helper()
		h, err := plan(b, b.Owner, "head", now, proof)
		if err != nil || h.State != want {
			t.Fatal(h, err)
		}
		return h
	}
	if check("waiting").Deferred["base"] != "verify_acceptance" {
		t.Fatal("missing proof")
	}
	b.Items = append(b.Items, autopilot.Work{ID: "independent"})
	proof["independent"] = audit{Stage: "unverified_commit"}
	if h := check("ready"); len(h.Steps) != 1 || h.Steps[0].ID != "independent" {
		t.Fatal(h)
	}
	b.Items = b.Items[:1]
	delete(proof, "independent")
	proof["base"] = audit{Stage: "accepted"}
	check("accepted")
	b.Items = append(b.Items, autopilot.Work{ID: "child", Requires: []string{"base"}})
	proof["child"] = audit{Stage: "unverified_commit"}
	b.Items[0].Block = "hold"
	if check("waiting").Deferred["child"] != "dependency" {
		t.Fatal("stale evidence")
	}
	b.Items[0] = base
	check("ready")
}

func TestUnfinishedRun(t *testing.T) {
	for _, tc := range []struct {
		monitor string
		open    int
		want    string
	}{
		{"healthy", 0, "review"}, {"healthy", 1, "open_run"}, {"testing", 1, "testing"}, {"testing", 0, "testing"},
		{"paused", 1, "blocked"}, {"stopped", 0, "blocked"}, {"stale_or_clock_error", 0, "blocked"}, {"unknown", 0, "blocked"},
	} {
		r := report{Monitor: tc.monitor, Runs: autopilot.Metrics{Open: tc.open}, Handoff: handoff{State: "ready", Deferred: map[string]string{}, Steps: []step{{ID: "next", Actions: []string{"review"}}}}}
		r.selectNext("")
		if r.Next.Action != tc.want {
			t.Fatal(tc, r.Next)
		}
		if tc.want != "review" && (r.Next.ID != "" || len(r.Handoff.Steps) != 0 || r.Handoff.Deferred["next"] != tc.want || r.Handoff.State != tc.want) {
			t.Fatal(tc, r.Handoff)
		}
	}
	r := report{Monitor: "healthy", Runs: autopilot.Metrics{Open: 1}, Handoff: handoff{State: "accepted"}}
	r.selectNext("")
	if r.Handoff.State == "accepted" {
		t.Fatal("unfinished execution")
	}
}
