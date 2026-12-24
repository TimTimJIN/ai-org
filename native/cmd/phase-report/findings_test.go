package main

import (
	"ai-org/native/extensions/autopilot"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestFindingsStaySeparate(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	sha := strings.Repeat("b", 40)
	now := time.Now().UTC()
	w := autopilot.Work{ID: "case", Commit: sha[:7], Claude: true, Gemini: true, Criteria: true, Tests: true}
	past := now.Add(-time.Hour)
	count := 2
	put := func(r evidence) {
		raw, e := json.Marshal(r)
		if e != nil {
			t.Fatal(e)
		}
		if e = root.WriteFile(w.ID+"-"+sha+"-"+r.Kind+".json", raw, 0600); e != nil {
			t.Fatal(e)
		}
	}
	for _, k := range []string{"tests", "criteria", "claude", "gemini"} {
		put(evidence{Item: w.ID, Commit: sha, Kind: k, Result: "pass", Summary: "sample", Recorded: now})
	}
	r := evidence{Item: w.ID, Commit: sha, Kind: "claude", Result: "major", Summary: "sample", Recorded: now, MajorAt: &past, NextCandidates: &count}
	put(r)
	a, snapshot := readEvidence(root, w, sha, now)
	if !slices.Equal(a.Development.MajorOpen, []string{"claude"}) || a.Development.NextCandidates["claude"] != 2 || !slices.Equal(split(w, a), []string{"resolve_major_claude", "reaudit"}) {
		t.Fatal(a)
	}
	count = -1
	put(r)
	incomplete := checkEvidence(root, w, sha, now).Development
	if len(incomplete.MajorOpen) != 1 || incomplete.NextCandidates != nil {
		t.Fatal("invalid optional count hid major")
	}
	count = 2
	put(r)
	w.Claude = false
	if len(checkEvidence(root, w, sha, now).Development.MajorOpen) != 1 {
		t.Fatal("unclaimed finding hidden")
	}
	w.Claude = true
	r.Result = "pass"
	put(r)
	if len(checkEvidence(root, w, sha, now).Development.MajorOpen) != 1 {
		t.Fatal("recheck missing")
	}
	corrected := now.Add(-time.Minute)
	r.CorrectedAt = &corrected
	r.RecheckedAt = &now
	put(r)
	a = checkEvidence(root, w, sha, now)
	if len(a.Development.MajorOpen) != 0 || len(split(w, a)) != 0 || a.Development.NextCandidates["claude"] != 2 {
		t.Fatal(a)
	}
	if stableEvidence(dir, []evidenceSnapshot{{w, sha, snapshot}}, now) {
		t.Fatal("resolution drift")
	}
	count = -1
	put(r)
	if !slices.Contains(checkEvidence(root, w, sha, now).Missing, "claude") {
		t.Fatal("negative count")
	}
}
