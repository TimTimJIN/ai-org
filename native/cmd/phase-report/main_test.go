package main

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRelease(t *testing.T) {
	for d, want := range map[delta]string{{}: "aligned", {Ahead: 1}: "approval_required", {Behind: 1}: "reconcile", {Behind: 1, Ahead: 2}: "reconcile"} {
		if gate(d) != want {
			t.Fatal(d)
		}
	}
	for _, s := range []string{"--all", "v1.2.3..HEAD", ""} {
		if _, e := inspect(s); e == nil {
			t.Fatal(s)
		}
	}
}
func TestWatch(t *testing.T) {
	p := filepath.Join(t.TempDir(), "pulse")
	if watch(p, time.Now()) != "unknown" {
		t.Fatal("absent")
	}
	if e := os.WriteFile(p, []byte("healthy"), 0600); e != nil {
		t.Fatal(e)
	}
	if watch(p, time.Now()) != "healthy" || watch(p, time.Now().Add(2*time.Minute)) != "stale_or_clock_error" {
		t.Fatal("age")
	}
	if e := os.WriteFile(p, []byte("private data"), 0600); e != nil {
		t.Fatal(e)
	}
	if watch(p, time.Now()) != "unknown" {
		t.Fatal("unexpected format")
	}
}

func TestLedgerChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runs")
	sum := sha256.Sum256([]byte("one"))
	if unchanged(path, sum[:]) {
		t.Fatal("missing ledger")
	}
	for _, s := range []string{"one", "two", "one more", ""} {
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		if unchanged(path, sum[:]) != (s == "one") {
			t.Fatal(s)
		}
	}
}
