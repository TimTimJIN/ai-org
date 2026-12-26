package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"go/token"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
)

type suiteSnapshot struct {
	packages map[string]bool
	files    map[string][32]byte
}

// Use the active build's test files, including external test packages.
func snapshotSuites(raw io.Reader) (suiteSnapshot, error) {
	s := suiteSnapshot{map[string]bool{}, map[string][32]byte{}}
	dec := json.NewDecoder(raw)
	for {
		var p struct {
			ImportPath, Dir           string
			TestGoFiles, XTestGoFiles []string
		}
		err := dec.Decode(&p)
		if err == io.EOF {
			break
		}
		_, dup := s.packages[p.ImportPath]
		if err != nil || dup || !filepath.IsAbs(p.Dir) || (p.ImportPath != "ai-org/native" && !strings.HasPrefix(p.ImportPath, "ai-org/native/")) {
			return s, fmt.Errorf("invalid package inventory")
		}
		names := append(p.TestGoFiles, p.XTestGoFiles...)
		s.packages[p.ImportPath] = len(names) > 0
		for _, name := range names {
			if filepath.Base(name) != name || !strings.HasSuffix(name, "_test.go") {
				return s, fmt.Errorf("invalid test file")
			}
			path := filepath.Join(p.Dir, name)
			st, e := os.Lstat(path)
			if _, dup := s.files[path]; dup || e != nil || !st.Mode().IsRegular() {
				return s, fmt.Errorf("invalid test source: %s", name)
			}
			b, e := os.ReadFile(path)
			if e != nil {
				return s, e
			}
			s.files[path] = sha256.Sum256(b)
		}
	}
	if len(s.files) == 0 {
		return s, fmt.Errorf("empty test inventory")
	}
	return s, nil
}

func (s suiteSnapshot) same(other suiteSnapshot) bool {
	return maps.Equal(s.packages, other.packages) && maps.Equal(s.files, other.files)
}

type testID struct{ pkg, name string }
type suiteEvent struct{ Action, Package, Test, Output string }

// Compare the independent -list stream with actual run and terminal events.
// Named subtests are checked separately by the mandatory result plan.
func (s suiteSnapshot) parents(raw io.Reader, listing bool) (map[testID]bool, error) {
	dec := json.NewDecoder(raw)
	states := map[string]string{}
	tests := map[testID]bool{}
	counts := map[string]int{}
	for {
		var e suiteEvent
		err := dec.Decode(&e)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		p := e.Package
		has, known := s.packages[p]
		if !known {
			return nil, fmt.Errorf("unknown package %q", p)
		}
		if e.Action == "start" && e.Test == "" && states[p] == "" {
			states[p] = "open"
			continue
		}
		if states[p] != "open" {
			return nil, fmt.Errorf("package event out of order: %s", p)
		}
		if e.Action == "list" {
			return nil, fmt.Errorf("unexpected list action")
		}
		if e.Action == "output" {
			name := strings.TrimSpace(e.Output)
			if !listing || e.Test != "" || !strings.HasPrefix(name, "Test") && !strings.HasPrefix(name, "Fuzz") {
				continue
			}
			if !token.IsIdentifier(name) {
				return nil, fmt.Errorf("invalid test listing: %s", p)
			}
			e.Action, e.Test = "list", name
		}
		if e.Test == "" {
			if !((has && counts[p] > 0 && e.Action == "pass") || (!has && counts[p] == 0 && e.Action == "skip")) {
				return nil, fmt.Errorf("unexpected package result: %s", p)
			}
			states[p] = "done"
			continue
		}
		if strings.Contains(e.Test, "/") && !listing {
			continue
		}
		completed, err := recordParent(tests, e, listing)
		if err != nil {
			return nil, err
		}
		if completed {
			counts[p]++
		}
	}
	for p := range s.packages {
		if states[p] != "done" {
			return nil, fmt.Errorf("missing package result: %s", p)
		}
	}
	for id, done := range tests {
		if !done {
			return nil, fmt.Errorf("unfinished test: %s/%s", id.pkg, id.name)
		}
	}
	return tests, nil
}

// recordParent reports completion only for a unique listing or a terminal result.
func recordParent(tests map[testID]bool, e suiteEvent, listing bool) (bool, error) {
	p := e.Package
	id := testID{p, e.Test}
	done, known := tests[id]
	switch {
	case listing && e.Action == "list" && !known:
		tests[id] = true
	case !listing && e.Action == "run" && !known:
		tests[id] = false
		return false, nil
	case !listing && known && !done && (e.Action == "pause" || e.Action == "cont"):
		return false, nil
	case !listing && known && !done && (e.Action == "pass" || e.Action == "skip"):
		tests[id] = true
	default:
		return false, fmt.Errorf("unexpected %s for %s/%s", e.Action, p, e.Test)
	}
	return true, nil
}
