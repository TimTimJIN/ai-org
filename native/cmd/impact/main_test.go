package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestExercise(t *testing.T) {
	var calls []string
	run := func(args []string) bool { calls = append(calls, strings.Join(args, " ")); return len(calls) != 1 }
	if exercise([]string{"a", "b"}, true, "b", run) || !reflect.DeepEqual(calls, []string{"test -count=1 -timeout=5m b", "test -timeout=5m a b", "test -count=1 -timeout=5m a b"}) {
		t.Fatal(calls)
	}
	calls = nil
	if exercise([]string{"./..."}, true, "bad", run) || !reflect.DeepEqual(calls, []string{"test -count=1 -timeout=5m ./..."}) {
		t.Fatal(calls)
	}
}

func TestImpact(t *testing.T) {
	a, b, c := module+"/a", module+"/b", module+"/c"
	pkgs := []pkg{{ImportPath: a, GoFiles: []string{"a.go"}}, {ImportPath: b, TestImports: []string{a}}, {ImportPath: c, XTestImports: []string{b}}, {ImportPath: module + "/d"}}
	if got := selectTests(pkgs, []string{"a\\a.go", "a/a.go"}); !reflect.DeepEqual(got, []string{module, a, b, c}) {
		t.Fatal(got)
	}
	for _, files := range [][]string{nil, {"deleted.go"}, {"a/a.go", "go.mod"}, {"../a/a.go"}, {"a/fixture.json"}, {"a/ignored_linux.go"}} {
		if got := selectTests(pkgs, files); !reflect.DeepEqual(got, []string{"./..."}) {
			t.Fatal(got)
		}
	}
}
