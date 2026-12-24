package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

type failReport struct{}

func (failReport) Write([]byte) (int, error) { return 0, errors.New("closed") }
func TestInventory(t *testing.T) {
	t.Chdir("../..")
	root := t.TempDir()
	t.Setenv("CORPUS", root)
	jar := filepath.Join(root, "test.jar")
	t.Setenv("TLA_JAR", jar)
	for _, path := range []string{jar, filepath.Join(root, "files.json"), filepath.Join(root, "corpus.jsonl")} {
		if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	lookup := func(string) (string, error) { return jar, nil }
	check := func(code int, want []string) {
		t.Helper()
		var buf bytes.Buffer
		var got inventory
		if preflight(&buf, lookup) != code || bytes.Contains(buf.Bytes(), []byte("test.jar")) || json.Unmarshal(buf.Bytes(), &got) != nil || !reflect.DeepEqual(got.Missing, want) || len(got.Unverified) != 4 {
			t.Fatal(buf.String())
		}
	}
	check(0, []string{})
	if preflight(failReport{}, lookup) != 2 {
		t.Fatal("write")
	}
	lookup = func(name string) (string, error) {
		switch name {
		case "git.exe":
			return jar, errors.New("blocked")
		case "go.exe":
			return "relative.exe", nil
		case "java.exe":
			return root, nil
		}
		return jar, nil
	}
	t.Setenv("TLA_JAR", "")
	if err := os.Truncate(filepath.Join(root, "files.json"), 0); err != nil {
		t.Fatal(err)
	}
	check(1, []string{"go.exe", "git.exe", "java.exe", "TLA_JAR", "CORPUS/files.json"})
}

// Exercise every nonempty combination, independent of the production list.
func TestRouteDirectory(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"", ".", filepath.Join(root, "missing"), filepath.Join(root, "left;right")} {
		if dir == filepath.Join(root, "left;right") {
			if e := os.Mkdir(dir, 0700); e != nil {
				t.Fatal(e)
			}
		}
		if cleanRouteDir(dir) {
			t.Fatal("ambiguous or missing path", dir)
		}
	}
	names := []string{"python.exe", "python3.exe", "pythonw.exe", "py.exe", "pyw.exe", "pypy.exe", "pypy3.exe"}
	if !cleanRouteDir(root) {
		t.Fatal("clean fixture rejected")
	}
	for mask := 1; mask < 1<<len(names); mask++ {
		for i, name := range names {
			if mask&(1<<i) != 0 {
				if e := os.WriteFile(filepath.Join(root, name), nil, 0600); e != nil {
					t.Fatal(e)
				}
			}
		}
		if cleanRouteDir(root) {
			t.Fatal("launcher combination accepted", mask)
		}
		for i, name := range names {
			if mask&(1<<i) != 0 {
				if e := os.Remove(filepath.Join(root, name)); e != nil {
					t.Fatal(e)
				}
			}
		}
	}
	if !cleanRouteDir(root) {
		t.Fatal("clean fixture rejected after removal")
	}
}
