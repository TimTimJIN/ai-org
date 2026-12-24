package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestPlanTests(t *testing.T) {
	root := t.TempDir()
	put := func(name, source string) {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("source.go", "package p;func f(){if len(a)==0 || 0x10<len(b) || err!=nil || len(c)==limit || a==b {return}}")
	put("a_test.go", "package p;func TestA(t *testing.T){t.Log(1)};func Testhelper(t *testing.T){t.Log(1)};func TestFake(){t.Log(1)};func TestMain(m *testing.M){t.Log(1)}")
	put("b_windows_test.go", "package p;func TestB(t *testing.T){ /* platform */ t.Log( 1 ) };func TestC(t *testing.T){t.Log(2)}")
	put("c_test.go", "package p_test;func TestD(t *testing.T){t.Log(1)}")
	put("sub/a_test.go", "package p;func TestE(t *testing.T){t.Log(1)}")
	put("vendor/broken.go", "broken")
	put("testdata/broken.go", "broken")
	got, e := planTests(root)
	want := testPlan{true, 5, [][2]string{{"a_test.go#TestA", "b_windows_test.go#TestB"}}, []candidate{{"source.go", 1, "length", []int64{0, 1}}, {"source.go", 1, "length", []int64{15, 16, 17}}, {"source.go", 1, "error-path", nil}}}
	if e != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(got, e)
	}
	put("z.go", "broken")
	if p, e := planTests(root); e == nil || p.TestBodies != 0 || len(p.Candidates) != 0 {
		t.Fatal("partial plan")
	}
}
