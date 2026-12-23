package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCopies(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a", "b", "c"} {
		src := "package p\nfunc " + name + "(){x:=1;x++;println(x)}"
		if name == "b" {
			src = "package p\nfunc b(){x := 1\n// comment\nx++\nprintln(x)}"
		}
		if err := os.WriteFile(filepath.Join(dir, name+".go"), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := scan(dir)
	if err != nil || got["."].DuplicateBodies != 2 {
		t.Fatal(got, err)
	}
	base := got["."]
	base.DuplicateBodies = 1
	if !regress(got, map[string]score{".": base}) {
		t.Fatal("missed increase")
	}
}

func TestClosures(t *testing.T) {
	dir := t.TempDir()
	code := "package example\nvar f=func(){if true{};g:=func(){if false{} };g()}"
	if err := os.WriteFile(filepath.Join(dir, "rule.go"), []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	m, e := scan(dir)
	if e != nil || m["."].Functions != 2 || m["."].Max != 2 || m["."].Branches != 2 {
		t.Fatal(m, e)
	}
}

func TestSameChange(t *testing.T) {
	dir := t.TempDir()
	read := func(body string) map[string]score {
		if e := os.WriteFile(filepath.Join(dir, "rule.go"), []byte("package rule\nfunc permit(n int) bool {"+body+"}"), 0600); e != nil {
			t.Fatal(e)
		}
		r, e := scan(dir)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	base := read("return n>0")
	nested := read("if n>0 { if n<=5 { return true } }; return false")
	simple := read("return n>0 && n<=5")
	if !regress(nested, base) || regress(simple, nested) || simple["."].Max != 2 || nested["."].Max != 3 {
		t.Fatal(base, nested, simple)
	}
}

func TestDependencyReplacement(t *testing.T) {
	d := t.TempDir()
	read := func(deps string) map[string]score {
		t.Helper()
		if err := os.WriteFile(filepath.Join(d, "x.go"), []byte("package p\nimport ("+deps+")"), 0600); err != nil {
			t.Fatal(err)
		}
		m, err := scan(d)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	base := read("\"io\"; \"os\"")
	same := read("sys `os`; \"io\"")
	changed := read("\"os\"; \"net\"")
	reduced := read("\"os\"")
	if regress(same, base) || !regress(changed, base) || regress(reduced, base) {
		t.Fatal(base, same, changed, reduced)
	}
	old := base["."]
	old.Imports = nil
	if regress(changed, map[string]score{".": old}) {
		t.Fatal("legacy baseline")
	}
	old.Imports = []string{}
	if !regress(changed, map[string]score{".": old}) {
		t.Fatal("known empty dependency set")
	}
}

func regress(now, base map[string]score) bool { return len(increases(now, base)) > 0 }

func TestIncreaseDetails(t *testing.T) {
	base := map[string]score{"b": {Max: 5}, "a": {Files: 1, Functions: 1, Branches: 1, Max: 1, Edges: 1, Imports: []string{"io"}}}
	now := map[string]score{"z": {}, "a": {Files: 2, Functions: 3, Branches: 4, Max: 5, Edges: 6, DuplicateBodies: 1, Imports: []string{"io", "os"}}, "b": {Max: 4, Imports: []string{"io"}}}
	want := []increase{
		{"a", "Files", 1, 2, ""}, {"a", "Functions", 1, 3, ""}, {"a", "Branches", 1, 4, ""},
		{"a", "Max", 1, 5, ""}, {"a", "Edges", 1, 6, ""}, {"a", "DuplicateBodies", 0, 1, ""},
		{"a", "Import", 0, 1, "os"}, {"z", "Package", 0, 1, ""},
	}
	if got := increases(now, base); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	if got := increases(now, now); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestMissingBaseline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.json")
	for _, data := range []string{"", "null", "{}", "not json"} {
		if data != "" {
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		for _, review := range []bool{false, true} {
			if got := compare(nil, path, review); got != 2 {
				t.Fatal(data, got)
			}
		}
	}
}
