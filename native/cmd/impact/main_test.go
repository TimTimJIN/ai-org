package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestExercise(t *testing.T) {
	var calls []string
	run := func(args []string) bool { calls = append(calls, strings.Join(args, " ")); return len(calls) != 1 }
	if exercise([]string{"a", "b"}, true, "b", run) || !reflect.DeepEqual(calls, []string{"test -count=1 -timeout=5m b", "test -count=1 -timeout=5m a b", "test -count=1 -timeout=5m a b"}) {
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

func TestModeRouting(t *testing.T) {
	for _, flag := range []string{"-compare", "-compare-reverse", "-paired", "-paired-reverse", "-iterate", "-repeat", "-reuse", "-changed", "-unknown", "leaf/x.go"} {
		paired := flag == "-paired" || flag == "-paired-reverse"
		reverse := flag == "-compare-reverse" || flag == "-paired-reverse"
		want := testMode{paired || reverse || flag == "-compare", paired, reverse, flag == "-iterate", flag == "-repeat" || flag == "-reuse", flag == "-reuse"}
		args := []string{flag, "-changed"}
		got, rest := parseMode(args)
		if want != (testMode{}) {
			args = args[1:]
		}
		if got != want || !reflect.DeepEqual(args, rest) {
			t.Fatal(flag, got, rest)
		}
	}
	flags := []string{"-compare", "-compare-reverse", "-paired", "-paired-reverse", "-iterate", "-repeat", "-reuse"}
	for _, first := range flags {
		want, _ := parseMode([]string{first})
		for _, next := range flags {
			got, rest := parseMode([]string{first, next, "leaf/file.go"})
			if got != want || !reflect.DeepEqual(rest, []string{next, "leaf/file.go"}) || !reflect.DeepEqual(selectTests([]pkg{{ImportPath: module + "/leaf", GoFiles: []string{"file.go"}}}, rest), []string{"./..."}) {
				t.Fatal(first, next, got, rest)
			}
		}
	}
	if got, rest := parseMode(nil); got != (testMode{}) || rest != nil {
		t.Fatal("empty")
	}
}
