package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestFixtureBoundary(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "synthetic.marker")
	db := filepath.Join(dir, "state.sqlite3")
	for file, data := range map[string]string{marker: "temporary-only", db: "not a database"} {
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if !synthetic(dir) || synthetic(".") || synthetic(os.TempDir()) {
		t.Fatal("fixture root")
	}
	for _, name := range []string{"state.sqlite3", "server.lock", "state.sqlite3-wal", "state.sqlite3-shm", "state.sqlite3-journal"} {
		target := filepath.Join(dir, name)
		alias := filepath.Join(dir, "alias")
		if name != "state.sqlite3" {
			if err := os.WriteFile(target, nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Link(target, alias); err != nil {
			t.Fatal(err)
		}
		if synthetic(dir) {
			t.Fatalf("accepted alias %s", name)
		}
		if err := os.Remove(alias); err != nil {
			t.Fatal(err)
		}
		if name != "state.sqlite3" {
			if err := os.Remove(target); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, args := range [][]string{nil, {"--config", dir, "status"}, {"--fixture", dir, "init"}, {"--fixture", dir, "status", "extra"}, {"--fixture", dir, "verify-audit"}} {
		var out, diag bytes.Buffer
		want := 2
		if len(args) == 3 && args[2] == "verify-audit" {
			want = 1
		}
		if got := run(context.Background(), args, &out, &diag); got != want || out.Len() != 0 || diag.Len() == 0 || bytes.Contains(diag.Bytes(), []byte(dir)) {
			t.Fatal(got)
		}
	}
}
