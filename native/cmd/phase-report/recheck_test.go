package main

import (
	"ai-org/native/extensions/autopilot"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestReviewDrift(t *testing.T) {
	dir := t.TempDir()
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	now := time.Now().UTC()
	sha := strings.Repeat("c", 40)
	w := autopilot.Work{ID: "sample", Commit: sha[:7], Claude: true, Gemini: true}
	snapshot := func() []evidenceSnapshot {
		_, r := readEvidence(root, w, sha, now)
		return []evidenceSnapshot{{w, sha, r}}
	}
	check := func(s []evidenceSnapshot, want bool) {
		t.Helper()
		if stableEvidence(dir, s, now) != want {
			t.Fatal("unexpected evidence stability")
		}
	}
	for _, kind := range []string{"claude", "gemini"} {
		name := w.ID + "-" + sha + "-" + kind + ".json"
		put := func(summary, result string) {
			b, err := json.Marshal(evidence{Item: w.ID, Commit: sha, Kind: kind, Result: result, Summary: summary, Recorded: now})
			if err != nil {
				t.Fatal(err)
			}
			if err = root.WriteFile(name, b, 0600); err != nil {
				t.Fatal(err)
			}
		}
		empty := snapshot()
		check(empty, true)
		put("first", "pass")
		check(empty, false)
		prior := snapshot()
		check(prior, true)
		put("other", "pass")
		check(prior, false)
		put("first", "fail")
		check(prior, false)
		if err := root.Remove(name); err != nil {
			t.Fatal(err)
		}
		check(prior, false)
	}
}
