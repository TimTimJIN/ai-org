package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLegacyPin(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "core.hooksPath=" + filepath.Join(root, "none")}, args...)...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	write := func(name, text string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	commit := func() { t.Helper(); git("add", "-A"); git("commit", "-qm", "test") }
	git("init", "-q")
	write("README.md", "one")
	commit()
	if _, err := legacyDigest(root); err == nil {
		t.Fatal("a checkout without the old code passed")
	}
	for _, name := range []string{"hub/a.py", "extensions/b.py", "tools/test_c.py", "legacy/forward.py"} {
		write(name, "one")
	}
	commit()
	pin, err := legacyDigest(root)
	if err != nil || legacyUnchanged(root, pin+"\r\n") != nil {
		t.Fatal(pin, err)
	}
	write("README.md", "two")
	commit()
	if err := legacyUnchanged(root, pin); err != nil {
		t.Fatal("other files count:", err)
	}
	for _, name := range []string{"hub/a.py", "extensions/b.py", "tools/test_c.py", "legacy/forward.py", "hub/new.py"} {
		write(name, "two")
		if err := legacyUnchanged(root, pin); !errors.Is(err, errLegacy) {
			t.Fatal("uncommitted", name, err)
		}
		commit()
		if err := legacyUnchanged(root, pin); !errors.Is(err, errLegacy) {
			t.Fatal("committed", name, err)
		}
		if pin, err = legacyDigest(root); err != nil {
			t.Fatal(err)
		}
	}
	if legacyUnchanged(root, "") == nil || legacyUnchanged(t.TempDir(), pin) == nil {
		t.Fatal("missing pin or repository passed")
	}
}
