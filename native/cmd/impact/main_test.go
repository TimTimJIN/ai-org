package main

import (
	"reflect"
	"testing"
)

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
