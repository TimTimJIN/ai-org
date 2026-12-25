package main

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSuiteSnapshot(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "one_test.go")
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("one")
	p, _ := json.Marshal(map[string]any{"ImportPath": "ai-org/native", "Dir": dir, "XTestGoFiles": []string{"one_test.go"}})
	snap := func() suiteSnapshot {
		s, err := snapshotSuites(strings.NewReader(string(p)))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := snap()
	if !before.same(snap()) {
		t.Fatal("unstable")
	}
	write("two")
	if before.same(snap()) {
		t.Fatal("source change")
	}
	for _, bad := range []string{"", string(p) + string(p), strings.Replace(string(p), "one_test.go", "gone_test.go", 1), strings.Replace(string(p), "one_test.go", "../one_test.go", 1)} {
		if _, err := snapshotSuites(strings.NewReader(bad)); err == nil {
			t.Fatal("accepted invalid snapshot")
		}
	}
}

func TestParentEvents(t *testing.T) {
	s := suiteSnapshot{packages: map[string]bool{"a": true, "b": false}}
	event := func(p, a, n, o string) string {
		b, _ := json.Marshal(suiteEvent{Package: p, Action: a, Test: n, Output: o})
		return string(b)
	}
	start := event("a", "start", "", "")
	end := event("a", "pass", "", "")
	empty := event("b", "start", "", "") + event("b", "skip", "", "")
	list := event("a", "output", "", "TestOne\n")
	run := event("a", "run", "TestOne", "")
	pass := event("a", "pass", "TestOne", "")
	pause := event("a", "pause", "TestOne", "") + event("a", "cont", "TestOne", "")
	want, err := s.parents(strings.NewReader(start+empty+list+end), true)
	if err != nil || len(want) != 1 {
		t.Fatal(err)
	}
	got, err := s.parents(strings.NewReader(start+run+pause+empty+pass+end), false)
	if err != nil || !maps.Equal(got, want) {
		t.Fatal(err)
	}
	for _, bad := range []string{start + list + end, start + empty + list + list + end, start + empty + end, start + empty + list + end + end, start + empty + event("a", "list", "TestOne", "") + end} {
		if _, err := s.parents(strings.NewReader(bad), true); err == nil {
			t.Fatal("bad listing")
		}
	}
	valid := start + empty + run + pass + end
	for _, bad := range []string{start + empty + pass + end, start + empty + run + run + pass + end, start + empty + run + pass + pass + end, start + empty + run + end, start + run + pass + end, valid + pass, strings.ReplaceAll(valid, "TestOne", "TestTwo"), strings.Replace(valid, "skip", "pass", 1), strings.Replace(valid, "pass", "fail", 1), strings.Replace(valid, `"Package":"a"`, `"Package":"c"`, 1)} {
		if result, err := s.parents(strings.NewReader(bad), false); err == nil && maps.Equal(result, want) {
			t.Fatal("bad execution")
		}
	}
}

func TestParentTransitions(t *testing.T) {
	id := testID{"a", "TestOne"}
	for _, listing := range []bool{false, true} {
		for _, state := range []string{"absent", "running", "done"} {
			for _, action := range []string{"list", "run", "pause", "cont", "pass", "skip", "fail"} {
				tests := map[testID]bool{}
				if state != "absent" {
					tests[id] = state == "done"
				}
				before := maps.Clone(tests)
				complete, err := recordParent(tests, suiteEvent{Package: id.pkg, Test: id.name, Action: action}, listing)
				legal := false
				wantDone := false
				if listing {
					legal = state == "absent" && action == "list"
					wantDone = legal
				} else {
					switch state {
					case "absent":
						legal = action == "run"
					case "running":
						wantDone = action == "skip" || action == "pass"
						legal = wantDone || action == "pause" || action == "cont"
					}
				}
				if legal {
					before[id] = wantDone
				}
				if (err == nil) != legal || complete != wantDone || !maps.Equal(tests, before) {
					t.Fatalf("listing=%t %s %s", listing, state, action)
				}
			}
		}
	}
}
