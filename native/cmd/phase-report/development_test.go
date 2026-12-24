package main

import (
	"ai-org/native/extensions/autopilot"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestDevelopmentChecks(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	now := time.Now()
	sha := strings.Repeat("a", 40)
	w := autopilot.Work{ID: "sample", Commit: sha[:7], Tests: true, Claude: true, Gemini: true}
	for _, kind := range []string{"criteria", "tests", "claude"} {
		raw, _ := json.Marshal(evidence{Item: w.ID, Kind: kind, Result: "pass", Summary: "synthetic", Commit: sha, Recorded: now})
		if e := root.WriteFile(w.ID+"-"+sha+"-"+kind+".json", raw, 0600); e != nil {
			t.Fatal(e)
		}
	}
	a := checkEvidence(root, w, sha, now)
	d := a.Development
	if d == nil || d.Commit != sha || strings.Join(d.Verified, ",") != "tests,claude" || strings.Join(d.Outstanding, ",") != "criteria,gemini" || strings.Join(split(w, a), ",") != "criteria,verify_gemini" {
		t.Fatal(d, a)
	}
	if checkEvidence(root, w, "", now).Development != nil {
		t.Fatal("unverified commit")
	}
	other := sha[:7] + strings.Repeat("b", 33)
	b := checkEvidence(root, w, other, now)
	if len(b.Development.Verified) != 0 || len(b.Development.Outstanding) != 4 {
		t.Fatal("cross commit")
	}
}
