package autopilot

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReconcile(t *testing.T) {
	d := t.TempDir()
	b := Board{Revision: 1, Owner: "one", Items: []Work{{ID: "monitor", Observation: "12h"}, {ID: "next", Priority: 1}}}
	s, e := b.Select("one", time.Now())
	if e != nil || s.ID != "next" {
		t.Fatal(s, e)
	}
	b.Pending = "next"
	if e = SaveBoard(d, "one", b); e != nil {
		t.Fatal(e)
	}
	b.Revision++
	b.Pending = ""
	if SaveBoard(d, "one", b) == nil {
		t.Fatal("silent replay")
	}
	b.Reconciled = &Resolution{Revision: 2, ID: "next", Evidence: "run-1"}
	if SaveBoard(d, "one", b) == nil {
		t.Fatal("wrong revision")
	}
	b.Reconciled.Revision = 1
	if SaveBoard(d, "one", b) == nil {
		t.Fatal("no reconciliation record")
	}
	receipt := func(owner string) {
		raw := []byte(`{"Revision":1,"ID":"next","Owner":"` + owner + `","Summary":"verified failure","Checked":"` + time.Now().Format(time.RFC3339Nano) + `"}`)
		if e := os.WriteFile(filepath.Join(d, "resolution-run-1.json"), raw, 0600); e != nil {
			t.Fatal(e)
		}
	}
	receipt("wrong")
	if SaveBoard(d, "one", b) == nil {
		t.Fatal("wrong owner")
	}
	receipt("one")
	b.Items[1].Failure = "failed"
	b.Items[1].RetryAfter = time.Now().Add(time.Hour)
	if e = SaveBoard(d, "one", b); e != nil {
		t.Fatal(e)
	}
	b.Revision++
	b.Reconciled = nil
	b.Items[1].Correction = "fixed"
	b.Items[1].RetryAfter = time.Time{}
	if SaveBoard(d, "one", b) == nil {
		t.Fatal("shortened delay")
	}
}

func TestTestCheckpoint(t *testing.T) {
	dir := t.TempDir()
	w := Work{ID: "one", TestingUntil: time.Now().Add(-time.Minute), Failure: "interrupted", RetryAfter: time.Now().Add(time.Hour)}
	b := Board{Owner: "owner", Revision: 1, Items: []Work{w}}
	if err := SaveBoard(dir, b.Owner, b); err != nil {
		t.Fatal(err)
	}
	b.Revision++
	b.Items[0].TestingUntil = time.Time{}
	if SaveBoard(dir, b.Owner, b) == nil {
		t.Fatal("lost test")
	}
	b.Items[0] = w
	b.Items[0].Failure = ""
	if SaveBoard(dir, b.Owner, b) == nil {
		t.Fatal("masked retry lost")
	}
	b.Items[0] = w
	b.Pending = "one"
	if err := SaveBoard(dir, b.Owner, b); err != nil {
		t.Fatal(err)
	}
	b.Revision++
	b.Items[0].TestingUntil = time.Now().Add(time.Hour)
	if SaveBoard(dir, b.Owner, b) == nil {
		t.Fatal("test replaced")
	}
	b.Pending = ""
	b.Reconciled = &Resolution{Revision: 2, ID: "one", Evidence: "receipt"}
	b.Items[0].TestingUntil = time.Time{}
	if SaveBoard(dir, b.Owner, b) == nil {
		t.Fatal("missing receipt")
	}
	raw := []byte(`{"Revision":2,"ID":"one","Owner":"owner","Summary":"test ended","Checked":"2020-01-01T00:00:00Z"}`)
	if err := os.WriteFile(filepath.Join(dir, "resolution-receipt.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if SaveBoard(dir, b.Owner, b) == nil {
		t.Fatal("stale receipt")
	}
	raw = []byte(`{"Revision":2,"ID":"one","Owner":"owner","Summary":"test ended","Checked":"` + time.Now().Format(time.RFC3339Nano) + `"}`)
	if err := os.WriteFile(filepath.Join(dir, "resolution-receipt.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := SaveBoard(dir, b.Owner, b); err != nil {
		t.Fatal(err)
	}
	if b.Items[0].Stage(time.Now()) != "retry_wait" {
		t.Fatal("retry lost")
	}
}

func TestReleaseEvidence(t *testing.T) {
	d := t.TempDir()
	b := Board{Revision: 1, Owner: "a", Items: []Work{{ID: "step", Commit: "abc1234", Criteria: true, Tests: true, Claude: true, Gemini: true, Released: true, Accepted: true}}}
	if e := SaveBoard(d, "a", b); e != nil {
		t.Fatal(e)
	}
	b.Revision++
	b.Items[0].Commit = "abc1235"
	if SaveBoard(d, "a", b) == nil {
		t.Fatal("carried acceptance across commits")
	}
	b.Items[0].Released = false
	b.Items[0].Accepted = false
	if e := SaveBoard(d, "a", b); e != nil {
		t.Fatal(e)
	}
}

func TestBoard(t *testing.T) {
	d := t.TempDir()
	now := time.Now()
	b := Board{Revision: 1, Owner: "new", Items: []Work{{ID: "b", Requires: []string{"a"}}, {ID: "a", Priority: 1}, {ID: "hold", Block: "human"}}}
	check := func(action, id string) {
		t.Helper()
		s, e := b.Select("new", now)
		if e != nil || s.Action != action || s.ID != id {
			t.Fatal(s, e)
		}
	}
	check("implement", "a")
	if _, e := b.Select("old", now); e == nil {
		t.Fatal("owner")
	}
	if e := SaveBoard(d, "new", b); e != nil {
		t.Fatal(e)
	}
	if SaveBoard(d, "new", b) == nil {
		t.Fatal("replay")
	}
	b, _ = LoadBoard(d, 1)
	b.Pending = "a"
	check("reconcile", "a")
	w := &b.Items[1]
	w.TestingUntil = now.Add(time.Minute)
	check("testing", "a")
	w.TestingUntil = now
	check("inspect_test", "a")
	w.TestingUntil = time.Time{}
	b.Pending = ""
	w.Failure = "x"
	check("waiting", "")
	w.Correction = "fixed"
	w.RetryAfter = now.Add(time.Second)
	check("waiting", "")
	w.RetryAfter = now
	w.Commit = "abc1234"
	check("criteria", "a")
	w.Criteria = true
	check("test", "a")
	w.Tests = true
	check("review", "a")
	w.Claude = true
	check("review", "a")
	w.Gemini = true
	check("implement", "b")
	if w.Stage(now) != "release_pending" {
		t.Fatal("release")
	}
	w.Released = true
	if w.Stage(now) != "acceptance_pending" {
		t.Fatal("accept")
	}
	w.Accepted = true
	if w.Stage(now) != "accepted" {
		t.Fatal("done")
	}
	b.Revision++
	b.Items[2].Block = ""
	if SaveBoard(d, "new", b) == nil {
		t.Fatal("hold")
	}
	b.Items[2].Block = "human"
	if e := SaveBoard(d, "new", b); e != nil {
		t.Fatal(e)
	}
	w.Requires = []string{"b"}
	if _, e := b.Select("new", now); e == nil {
		t.Fatal("cycle")
	}
	if e := os.WriteFile(boardPath(d, 2), []byte("{"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := LoadBoard(d, 2); e == nil {
		t.Fatal("corrupt")
	}
}

func TestReleaseEvidenceMatrix(t *testing.T) {
	for mask := 0; mask < 256; mask++ {
		w := Work{ID: "work", Criteria: mask&1 != 0, Tests: mask&2 != 0, Claude: mask&4 != 0, Gemini: mask&8 != 0, Released: mask&32 != 0, Accepted: mask&64 != 0}
		if mask&16 != 0 {
			w.Commit = "deadbee"
		}
		if mask&128 != 0 {
			w.Observation = "24h"
		}
		want := !w.Accepted || (w.Released && w.Observation == "")
		if w.Released && mask&31 != 31 {
			want = false
		}
		if w.valid() != want {
			t.Fatalf("mask %08b: want %v", mask, want)
		}
	}
}

func TestIndirectPrerequisite(t *testing.T) {
	now := time.Now()
	base := Work{ID: "base", Commit: "abcdef1", Criteria: true, Tests: true, Claude: true, Gemini: true}
	mid := base
	mid.ID = "mid"
	mid.Requires = []string{"base"}
	b := Board{Owner: "one", Revision: 1, Items: []Work{{ID: "top", Requires: []string{"mid"}}, mid, base, {ID: "other", Priority: 3}}}
	check := func(want string) {
		t.Helper()
		if s, err := b.Select("one", now); err != nil || s.ID != want {
			t.Fatal(s, err)
		}
	}
	check("top")
	b.Items[2].Block = "hold"
	check("other")
	b.Items[2] = base
	b.Items[2].TestingUntil = now.Add(time.Hour)
	check("other")
	b.Items[2] = base
	b.Items[2].Gemini = false
	check("base")
	b.Items[2] = base
	check("top")
}
