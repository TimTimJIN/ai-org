package autopilot

import (
	"os"
	"testing"
	"time"
)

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
