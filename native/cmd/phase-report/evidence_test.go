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
		b, e := json.Marshal(evidence{w.ID, commit, kind, "pass", "synthetic", at})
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
	put("release", sha, now)
	check("acceptance_pending", 1)
	put("acceptance", sha, now)
	check("accepted", 0)
	w.Block = "held"
	check("blocked", 0)
	if a := checkEvidence(root, w, "", now); a.Stage != "unverified_commit" {
		t.Fatal(a)
	}
}
