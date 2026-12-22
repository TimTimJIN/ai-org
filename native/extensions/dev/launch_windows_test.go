package dev

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLaunchState(t *testing.T) {
	file := func(t *testing.T, path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	command := func(t *testing.T, name string, args ...string) {
		t.Helper()
		if b, err := exec.Command(name, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v %s", name, args, err, b)
		}
	}
	git := func(t *testing.T, dir string, args ...string) {
		t.Helper()
		command(t, "git", append([]string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + filepath.Join(dir, "no-hooks")}, args...)...)
	}
	for _, c := range []struct {
		name   string
		ok     bool
		change func(*testing.T, string)
	}{
		{"unchanged", true, func(*testing.T, string) {}},
		{"ignored", true, func(t *testing.T, d string) { file(t, filepath.Join(d, "x.tmp"), "x") }},
		{"branch", false, func(t *testing.T, d string) { git(t, d, "switch", "-q", "-c", "other") }},
		{"head", false, func(t *testing.T, d string) { git(t, d, "commit", "-q", "--allow-empty", "-m", "next") }},
		{"detached", false, func(t *testing.T, d string) { git(t, d, "switch", "-q", "--detach") }},
		{"modified", false, func(t *testing.T, d string) { file(t, filepath.Join(d, "a.txt"), "changed") }},
		{"staged", false, func(t *testing.T, d string) {
			file(t, filepath.Join(d, "a.txt"), "changed")
			git(t, d, "add", "a.txt")
		}},
		{"deleted", false, func(t *testing.T, d string) {
			if err := os.Remove(filepath.Join(d, "a.txt")); err != nil {
				t.Fatal(err)
			}
		}},
		{"untracked although hidden by config", false, func(t *testing.T, d string) {
			git(t, d, "config", "status.showUntrackedFiles", "no")
			file(t, filepath.Join(d, "new.txt"), "x")
		}},
		{"broken index", false, func(t *testing.T, d string) { file(t, filepath.Join(d, ".git", "index"), "broken") }},
		{"missing repository", false, func(t *testing.T, d string) {
			if err := os.Rename(filepath.Join(d, ".git"), filepath.Join(d, "moved")); err != nil {
				t.Fatal(err)
			}
		}},
		{"unreadable directory", false, func(t *testing.T, d string) {
			sub := filepath.Join(d, "blocked")
			if err := os.Mkdir(sub, 0700); err != nil {
				t.Fatal(err)
			}
			command(t, "icacls", sub, "/deny", "*S-1-1-0:(RD)")
			t.Cleanup(func() { command(t, "icacls", sub, "/remove:d", "*S-1-1-0") })
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			git(t, dir, "init", "-q", "-b", "main")
			if _, err := ReadLaunchState(dir); err == nil {
				t.Fatal("unborn branch accepted")
			}
			file(t, filepath.Join(dir, "a.txt"), "a")
			file(t, filepath.Join(dir, ".gitignore"), "*.tmp\n")
			git(t, dir, "add", ".")
			git(t, dir, "commit", "-q", "-m", "first")
			state, err := ReadLaunchState(dir)
			if err != nil {
				t.Fatal(err)
			}
			c.change(t, dir)
			if err := state.Recheck(); (err == nil) != c.ok {
				t.Fatal(err)
			}
		})
	}
	if (LaunchState{}).Recheck() == nil {
		t.Fatal("zero value accepted")
	}
}
