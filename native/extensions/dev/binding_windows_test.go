package dev

import (
	"errors"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// lockConfig keeps the shared config unreadable, as while another git replaces it.
func lockConfig(t *testing.T, dir string) func() {
	t.Helper()
	p, e := syscall.UTF16PtrFromString(filepath.Join(dir, ".git", "config"))
	if e != nil {
		t.Fatal(e)
	}
	h, e := syscall.CreateFile(p, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if e != nil {
		t.Fatal(e)
	}
	return func() { syscall.CloseHandle(h) }
}
func configRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, a := range [][]string{{"init", "-q"}, {"config", "--local", "ai-org.case", "x"}} {
		if b, e := exec.Command("git", append([]string{"-C", dir}, a...)...).CombinedOutput(); e != nil {
			t.Fatal(e, string(b))
		}
	}
	return dir
}
func TestOptionWaitsForConfigBeingReplaced(t *testing.T) {
	dir := configRepo(t)
	free := lockConfig(t, dir)
	if _, e := gitOnce(dir, "config", "--local", "--get-all", "ai-org.case"); !unreadConfig(e) {
		free()
		t.Fatalf("the locked config was not recognized: %v", e)
	}
	time.AfterFunc(100*time.Millisecond, free)
	if s, e := option(dir, "ai-org.case"); e != nil || s != "x" {
		t.Fatalf("got %q, %v", s, e)
	}
}
func TestOptionNeverTakesUnreadableConfigForUnset(t *testing.T) {
	dir := configRepo(t)
	defer lockConfig(t, dir)()
	if s, e := option(dir, "ai-org.case"); e == nil {
		t.Fatalf("unreadable config was taken for %q", s)
	}
}
func TestOptionUnsetKeyIsNotAnError(t *testing.T) {
	if s, e := option(configRepo(t), "ai-org.none"); e != nil || s != "" {
		t.Fatalf("got %q, %v", s, e)
	}
}
func TestOnlyReadsAreRepeated(t *testing.T) {
	for _, a := range [][]string{{"config", "--local", "k", "v"}, {"config", "--local", "--replace-all", "k", "v"}, {"worktree", "add", "x"}, {"worktree", "remove", "x"}, {"commit"}, {"symbolic-ref", "HEAD", "refs/heads/x"}, {"symbolic-ref", "-d", "HEAD"}} {
		if readsOnly(a) {
			t.Fatal(a)
		}
	}
}

// Git ends with code 1 both for a key that is not set and, now and then, for a
// config it could not open. Only the second one writes a message.
func TestUnreadConfigNeedsMessage(t *testing.T) {
	for _, v := range []struct {
		line string
		want bool
	}{
		{"exit 1", false},
		{"echo warning: unable to access '.git/config': Permission denied>&2& exit 1", true},
		{"echo fatal: unknown error occurred while reading the configuration files>&2& exit 128", true},
		{"echo fatal: not a git repository>&2& exit 128", false},
	} {
		_, e := exec.Command("cmd", "/d", "/c", v.line).Output()
		if e == nil || unreadConfig(e) != v.want {
			t.Fatalf("%s: %v", v.line, e)
		}
	}
}

// A git that is killed for taking too long must not look like an unset key.
func TestGitTimeoutIsNotUnset(t *testing.T) {
	dir, old := configRepo(t), gitLimit
	gitLimit = time.Second
	defer func() { gitLimit = old }()
	_, e := gitOnce(dir, "-c", "alias.wait=!sleep 3", "wait")
	var ex *exec.ExitError
	if e == nil || errors.As(e, &ex) {
		t.Fatalf("got %v", e)
	}
}
