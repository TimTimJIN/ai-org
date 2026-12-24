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
	t.Setenv("PHASE_TEST_DRIVER", "")
	t.Setenv("PHASE_TEST_CHROME", "")
	check(0, []string{})
	t.Setenv("PHASE_TEST_DRIVER", jar)
	check(1, []string{"PHASE_TEST_CHROME"})
	t.Setenv("PHASE_TEST_CHROME", jar)
	check(0, []string{})
	t.Setenv("PHASE_TEST_DRIVER", "")
	check(1, []string{"PHASE_TEST_DRIVER"})
	t.Setenv("PHASE_TEST_DRIVER", "relative.exe")
	t.Setenv("PHASE_TEST_CHROME", root)
	check(1, []string{"PHASE_TEST_DRIVER", "PHASE_TEST_CHROME"})
	t.Setenv("PHASE_TEST_DRIVER", "")
	t.Setenv("PHASE_TEST_CHROME", "")
	// The preflight runs before any model, mutation or isolated route.
	// Exercise missing, empty and restored inputs in a disposable checkout.
	scratch := filepath.Join(root, "native")
	required := []string{
		"go.mod", "cmd/check/claims.smt2", "cmd/complexity/baseline.json",
		"../tools/experiments/Claims.cfg", "../tools/experiments/Claims.tla",
		"../tools/experiments/Continuous.cfg", "../tools/experiments/Continuous.tla",
		"internal/policy/contracts.json", "internal/policy/policy.go",
		"cmd/check/testdata/job_validator.go", "../extensions/autopilot/test-queue-service.ps1",
	}
	if err := os.Mkdir(scratch, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(scratch)
	check(1, required)
	for _, name := range required {
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range required {
		if err := os.Truncate(name, 0); err != nil {
			t.Fatal(err)
		}
		check(1, []string{name})
		if err := os.WriteFile(name, []byte("restored"), 0600); err != nil {
			t.Fatal(err)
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
