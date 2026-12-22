package dev

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	t.Run("redirected to a clean repository", func(t *testing.T) {
		const id = "case-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		parent, other := t.TempDir(), t.TempDir()
		dir := filepath.Join(parent, "target")
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for _, d := range []string{dir, other} {
			git(t, d, "init", "-q", "-b", "main")
			file(t, filepath.Join(d, configName), `{"case":"`+id+`"}`)
			git(t, d, "add", ".")
			git(t, d, "commit", "-q", "-m", "first")
		}
		state, err := ReadLaunchState(dir)
		if err != nil || !MatchesCase(dir, id, "") {
			t.Fatal("clean target refused", err)
		}
		cleanState, err := ReadLaunchState(other)
		if err != nil {
			t.Fatal(err)
		}
		refused := func(t *testing.T) {
			t.Helper()
			if _, err := ReadLaunchState(dir); err == nil {
				t.Fatal("selection accepted")
			}
			// The second state has the commit that a redirected read would return.
			for _, s := range []LaunchState{state, {dir, cleanState.branch, cleanState.head}} {
				if s.Recheck() == nil {
					t.Fatal("recheck accepted")
				}
			}
		}
		file(t, filepath.Join(dir, "new.txt"), "x")
		refused(t)
		t.Run("environment", func(t *testing.T) {
			t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
			t.Setenv("GIT_WORK_TREE", other)
			t.Setenv("GIT_INDEX_FILE", filepath.Join(other, ".git", "index"))
			refused(t)
			if MatchesCase(dir, id, "") {
				t.Fatal("case accepted")
			}
		})
		t.Run("core.worktree", func(t *testing.T) {
			// The parent looks clean: it has the committed file and hides the target.
			file(t, filepath.Join(parent, configName), `{"case":"`+id+`"}`)
			file(t, filepath.Join(dir, ".git", "info", "exclude"), "/target/\n")
			for _, tree := range []string{other, parent} {
				git(t, dir, "config", "core.worktree", tree)
				refused(t)
				if MatchesCase(dir, id, "") {
					t.Fatal("case accepted", tree)
				}
			}
			git(t, dir, "config", "--unset", "core.worktree")
		})
		if err := os.Remove(filepath.Join(dir, "new.txt")); err != nil {
			t.Fatal(err)
		}
		if err := state.Recheck(); err != nil {
			t.Fatal(err)
		}
		for key, ok := range map[string]bool{"credential.helper": true, "core.excludesFile": false} {
			t.Run(key, func(t *testing.T) {
				t.Setenv("GIT_CONFIG_COUNT", "1")
				t.Setenv("GIT_CONFIG_KEY_0", key)
				t.Setenv("GIT_CONFIG_VALUE_0", "")
				if (state.Recheck() == nil) != ok || MatchesCase(dir, id, "") != ok {
					t.Fatal("wrong decision")
				}
			})
		}
		// Each variable alone is refused even when the target itself is clean.
		names, err := exec.Command("git", "rev-parse", "--local-env-vars").Output()
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range strings.Fields(string(names)) {
			t.Run(name, func(t *testing.T) {
				t.Setenv(name, "")
				if state.Recheck() == nil || MatchesCase(dir, id, "") {
					t.Fatal("accepted")
				}
			})
		}
	})
	if (LaunchState{}).Recheck() == nil {
		t.Fatal("zero value accepted")
	}
}
