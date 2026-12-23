package main

import (
	"os"
	"path/filepath"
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
