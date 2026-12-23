package main

import (
	"ai-org/native/extensions/autopilot"
	"os"
	"path/filepath"
	"testing"
)

func TestSameRevisionChange(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "board-000000001.json")
	put := func(s string) {
		t.Helper()
		if e := os.WriteFile(file, []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
	}
	const original = `{"Revision":1,"Owner":"one","Items":[{"ID":"a","Priority":1}]}`
	put(original)
	b, e := autopilot.LoadBoard(dir, 1)
	if e != nil || currentSnapshot(dir, b) != nil {
		t.Fatal("original", e)
	}
	for _, s := range []string{
		`{"Revision":1,"Owner":"two","Items":[{"ID":"a","Priority":1}]}`,
		`{"Revision":1,"Owner":"one","Items":[{"ID":"a","Priority":2}]}`,
		`{"Revision":1,"Owner":"one","Items":[{"ID":"a","Block":"hold"}]}`,
		`{"Revision":1,"Owner":"one","Pending":"a","Items":[{"ID":"a","Priority":1}]}`,
		`{"Revision":1,"Owner":"one","Items":[{"ID":"a","ID":"b"}]}`,
		"{",
	} {
		put(s)
		if currentSnapshot(dir, b) == nil {
			t.Error("changed checkpoint accepted")
		}
	}
	put(original + "\n")
	if currentSnapshot(dir, b) != nil {
		t.Fatal("whitespace only")
	}
	if e = os.Remove(file); e != nil || currentSnapshot(dir, b) == nil {
		t.Fatal("missing checkpoint")
	}
}
