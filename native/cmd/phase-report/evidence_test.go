package main

import (
	"ai-org/native/extensions/autopilot"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestEvidence(t *testing.T) {
	dir := t.TempDir()
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	now := time.Now()
	sha := strings.Repeat("a", 40)
	w := autopilot.Work{ID: "task", Commit: sha[:7], Criteria: true, Tests: true, Claude: true, Gemini: true, Released: true, Accepted: true}
	check := func(stage string, n int) {
		t.Helper()
		a := checkEvidence(root, w, sha, now)
		if a.Stage != stage || len(a.Missing) != n {
			t.Fatal(a)
		}
	}
	check("criteria", 6)
	put := func(kind, commit string, at time.Time) {
		b, e := json.Marshal(evidence{Item: w.ID, Commit: commit, Kind: kind, Result: "pass", Summary: "synthetic", Recorded: at})
		if e != nil {
			t.Fatal(e)
		}
		if e = root.WriteFile(w.ID+"-"+sha+"-"+kind+".json", b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	for _, k := range []string{"criteria", "tests", "claude"} {
		put(k, sha, now)
	}
	check("review", 3)
	put("gemini", strings.Repeat("b", 40), now)
	check("review", 3)
	put("gemini", sha, now.Add(time.Hour))
	check("review", 3)
	put("gemini", sha, now)
	check("release_pending", 2)
	put("release", sha, now.Add(-time.Second))
	check("release_pending", 2)
	put("release", sha, now)
	check("acceptance_pending", 1)
	put("acceptance", sha, now.Add(-time.Second))
	check("acceptance_pending", 1)
	put("acceptance", sha, now)
	check("accepted", 0)
	w.Block = "held"
	check("blocked", 0)
	if a := checkEvidence(root, w, "", now); a.Stage != "unverified_commit" {
		t.Fatal(a)
	}
}

func TestRepeatedEvidenceField(t *testing.T) {
	for _, raw := range []string{`{"Result":"fail","result":"pass"}`, `{"Result":"fail","Re\u0073ult":"pass"}`, `{"Summary":"a","ſummary":"b"}`, `{"a":1`, `[]`} {
		if uniqueFields([]byte(raw)) {
			t.Fatal(raw)
		}
	}
}

func TestRecheck(t *testing.T) {
	now := time.Now()
	found, fixed, rechecked := now.Add(-3*time.Minute), now.Add(-2*time.Minute), now.Add(-time.Minute)
	r := evidence{Kind: "gemini", MajorAt: &found, Recorded: now}
	if r.resolved() {
		t.Fatal("unresolved")
	}
	r.CorrectedAt = &fixed
	r.RecheckedAt = &found
	if r.resolved() {
		t.Fatal("recheck before correction")
	}
	r.RecheckedAt = &rechecked
	if !r.resolved() {
		t.Fatal("valid sequence")
	}
	r.Recorded = fixed
	if r.resolved() {
		t.Fatal("late recheck")
	}
}

func TestDelivery(t *testing.T) {
	r := release{Inventory: installedInventory{Binary: "matched"}, Tracking: delta{Base: "published"}, Installed: delta{Base: "installed"}}
	for _, tc := range []struct {
		stage, absent, want string
		n                   int
	}{
		{"accepted", "", "accepted", 0}, {"accepted", "installed", "release_pending", 1},
		{"acceptance_pending", "published", "release_pending", 1}, {"accepted", "both", "release_pending", 2},
		{"blocked", "both", "blocked", 0}, {"review", "both", "review", 0},
	} {
		a := verifyDelivery(audit{Stage: tc.stage}, "change", r, func(commit, ref string) bool {
			return commit == "change" && tc.absent != "both" && ref != tc.absent
		})
		if a.Stage != tc.want || len(a.Missing) != tc.n {
			t.Fatal(tc, a)
		}
	}
}

func TestLatestCorrection(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	sha := strings.Repeat("a", 40)
	w := autopilot.Work{ID: "task", Commit: sha[:7], Criteria: true, Tests: true, Claude: true, Gemini: true, Released: true, Accepted: true}
	now := time.Now().UTC()
	at := func(n int) *time.Time { v := now.Add(-time.Duration(n) * time.Minute); return &v }
	put := func(kind string, minutes int, history ...int) {
		t.Helper()
		r := evidence{Item: w.ID, Commit: sha, Result: "pass", Kind: kind, Summary: "synthetic", Recorded: *at(minutes)}
		if len(history) > 0 {
			r.MajorAt, r.CorrectedAt, r.RecheckedAt = at(history[0]), at(history[1]), at(history[2])
		}
		data, e := json.Marshal(r)
		if e != nil {
			t.Fatal(e)
		}
		if e = root.WriteFile(w.ID+"-"+sha+"-"+kind+".json", data, 0600); e != nil {
			t.Fatal(e)
		}
	}
	for _, k := range []string{"criteria", "release", "acceptance"} {
		put(k, 0)
	}
	for _, pair := range [][2]string{{"claude", "gemini"}, {"gemini", "claude"}} {
		first, last := pair[0], pair[1]
		put(last, 1, 8, 5, 2)
		put("tests", 6)
		put(first, 1, 12, 10, 7)
		check := func(want string) {
			t.Helper()
			got := checkEvidence(root, w, sha, now)
			if strings.Join(got.Missing, ",") != want || (got.Stage == "accepted") != (want == "") {
				t.Errorf("%v got %v want %q", pair, got, want)
			}
		}
		check("tests," + first)
		put("tests", 4)
		check(first)
		put(first, 5)
		check(first)
		put(first, 4)
		check("")
		put(first, 1, 12, 10, 3)
		check("")
	}
}

func TestDisplayOffEvidence(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	now := time.Now()
	sha := strings.Repeat("b", 40)
	w := autopilot.Work{ID: "task", Commit: sha, OffReviewCommit: sha, Criteria: true, Tests: true, Claude: true, Released: true, Accepted: true}
	stamp := now
	put := func(kind, result string, at time.Time) {
		b, _ := json.Marshal(evidence{DisplayOffAt: &stamp, Item: w.ID, Commit: sha, Kind: kind, Result: result, Summary: "synthetic", Recorded: at})
		if err := root.WriteFile(w.ID+"-"+sha+"-"+kind+".json", b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range []string{"criteria", "tests", "claude", "release", "acceptance"} {
		put(kind, "pass", now)
	}
	check := func(want string) {
		t.Helper()
		if a := checkEvidence(root, w, sha, now); a.Stage != want {
			t.Fatal(a)
		}
	}
	check("review")
	put("display-off", "pass", now.Add(-time.Second))
	check("review")
	put("display-off", "pass", now)
	check("accepted")
	stamp = now.Add(-2 * time.Minute)
	put("acceptance", "pass", now)
	check("acceptance_pending")
	stamp = now
	put("acceptance", "pass", now)
	w.Claude = false
	check("review")
	w.Claude = true
	put("gemini", "major", now)
	check("review")
}
