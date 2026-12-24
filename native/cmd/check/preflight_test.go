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
