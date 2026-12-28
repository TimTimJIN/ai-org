package dev

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestBoundedDiagnosticChild(t *testing.T) {
	if os.Getenv(diagnosticMarker) != "1" {
		return
	}
	if err := os.WriteFile("ran", []byte("yes"), 0600); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("TEST_DENY_EXTRA") == "1" {
		// A limit of one must reject even a harmless second process.
		cmd := exec.Command(os.Args[0], "-test.run=^TestNoSuchChild$")
		if err := cmd.Start(); err == nil {
			_ = cmd.Wait()
			t.Fatal("extra process allowed")
		}
	}
}

func TestDiagnosticReservation(t *testing.T) {
	dir := t.TempDir()
	argv := []string{os.Args[0], "-test.run=^TestBoundedDiagnosticChild$"}
	env := []string{"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "TEMP=" + dir, "TMP=" + dir}
	call := func() error {
		return RunDiagnostic(context.Background(), dir, "version", argv, env, io.Discard, 8*time.Second)
	}
	done := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func() { done <- call() }()
	}
	success := 0
	for i := 0; i < 8; i++ {
		if <-done == nil {
			success++
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); success != 1 || err != nil || call() == nil {
		t.Fatalf("launches=%d marker=%v", success, err)
	}
	t.Setenv(diagnosticMarker, "1")
	if RunDiagnostic(context.Background(), dir, "read", argv, env, io.Discard, time.Second) == nil {
		t.Fatal("recursion")
	}
	if _, err := os.Stat(filepath.Join(dir, ".reserved-read")); !os.IsNotExist(err) {
		t.Fatal("recursive child took slot")
	}
	env = append(env, "TEST_DENY_EXTRA=1", diagnosticMarker+"=1")
	if err := runJob(context.Background(), dir, argv, io.Discard, 8*time.Second, environmentBlock(env), &quiet{processLimit: 1}); err != nil {
		t.Fatal(err)
	}
}
