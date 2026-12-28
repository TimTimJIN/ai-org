package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"ai-org/native/extensions/dev"
)

// A child case writes only in its own working copy, and never pushes.
// Every scene has its own data, repository and environment, so a few run at a time.
func TestDevBranch(t *testing.T) {
	if _, e := exec.LookPath("git"); e != nil {
		t.Skip("Git required for project integration")
	}
	setup(t) // Nothing in this process may reach the real data.
	t.Setenv("AI_ORG_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	exe := filepath.Join(t.TempDir(), "ai-org.exe")
	if b, e := exec.Command("go", "build", "-o", exe, ".").CombinedOutput(); e != nil {
		t.Fatal(e, string(b))
	}
	slots := make(chan struct{}, 4)
	for _, scene := range []struct {
		name string
		open func(*testing.T, string) *branchRepo
		run  func(*testing.T, *branchRepo)
	}{
		{"Refused", newBranchRepo, branchRefused},
		{"Rights", newBranchCopy, branchRights},
		{"Commits", newBranchCopy, branchCommits},
		{"LeftBranch", newBranchCopy, branchLeftBranch},
		{"Records", newBranchCopy, branchRecords},
		{"Remove", newBranchCopy, branchRemove},
		{"FailedHook", newBranchRepo, branchFailedHook},
		{"Killed", newBranchRepo, branchKilled},
		{"Forgotten", newBranchRepo, branchForgotten},
	} {
		t.Run(scene.name, func(t *testing.T) {
			t.Parallel()
			slots <- struct{}{}
			defer func() { <-slots }()
			scene.run(t, scene.open(t, exe))
		})
	}
}

// branchRepo is a repository of a parent case that is being worked on.
type branchRepo struct {
	t                       *testing.T
	exe, tmp, data, token   string
	parent, child           string
	base, repo, copy, hooks string
	branch, records         string
}

func newBranchRepo(t *testing.T, exe string) *branchRepo {
	t.Helper()
	base := t.TempDir()
	f := &branchRepo{t: t, exe: exe, tmp: t.TempDir(), data: t.TempDir(), base: base, repo: filepath.Join(base, "repo"), copy: filepath.Join(base, "child"), hooks: t.TempDir()}
	f.parent, f.child = sampleCases(t, f.data)
	f.branch = "case/" + f.child[5:13] + "-work"
	f.records = filepath.Join(f.data, "cases", f.parent, "branches.json")
	check(t, os.Mkdir(f.repo, 0700))
	f.git(true, f.repo, "init", "-q", "-b", "main")
	f.git(true, f.repo, "config", "user.email", "test@example.invalid")
	f.git(true, f.repo, "config", "user.name", "test")
	f.command("start", f.parent, "--agent", "Claude Code parent", "--token-file", f.pad(f.parent))
	f.use(f.parent)
	f.call(true, "register", "--project", f.repo, "--case", f.parent, "--status-file", "STATUS.md", "--check-json", `["git","--version"]`)
	f.write(f.repo, "STATUS.md")
	f.write(f.repo, "a.txt")
	f.write(f.repo, "メモ.txt")
	f.git(true, f.repo, "add", ".")
	f.git(true, f.repo, "commit", "-qm", "start")
	for name, op := range map[string]string{"pre-commit": "commit", "pre-push": "push"} {
		src := "#!/bin/sh\nexec \"" + filepath.ToSlash(exe) + "\" dev git-guard " + op + "\n"
		check(t, os.WriteFile(filepath.Join(f.hooks, name), []byte(src), 0700))
	}
	f.git(true, f.repo, "config", "core.hooksPath", f.hooks)
	return f
}

// newBranchCopy adds the working copy of the child.
func newBranchCopy(t *testing.T, exe string) *branchRepo {
	t.Helper()
	f := newBranchRepo(t, exe)
	f.add(true, f.child, "work", f.copy)
	return f
}

func (f *branchRepo) env() []string {
	return append(os.Environ(), "AI_ORG_DATA="+f.data, "AI_ORG_TOKEN_DIR="+filepath.Join(f.data, "tokens"), "AI_ORG_TOKEN_FILE="+f.token,
		"TMP="+f.tmp, "TEMP="+f.tmp, "AI_ORG_CONFIG="+filepath.Join(f.tmp, "absent.json"),
		"GIT_CONFIG_GLOBAL="+filepath.Join(f.tmp, "absent.gitconfig"), "GIT_CONFIG_NOSYSTEM=1")
}

func (f *branchRepo) run(dir string, stdin []byte, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, f.env()
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	b, e := cmd.CombinedOutput()
	return strings.TrimSpace(string(b)), e
}

func (f *branchRepo) git(want bool, dir string, args ...string) string {
	f.t.Helper()
	out, e := f.run("", nil, "git", append([]string{"-C", dir}, args...)...)
	if (e == nil) != want {
		f.t.Fatalf("git %v: %v %s", args, e, out)
	}
	return out
}

func (f *branchRepo) write(dir, name string) {
	f.t.Helper()
	check(f.t, os.WriteFile(filepath.Join(dir, name), []byte(name+dir), 0600))
}

func (f *branchRepo) call(want bool, args ...string) {
	f.t.Helper()
	if out, e := f.run("", nil, f.exe, append([]string{"dev"}, args...)...); (e == nil) != want {
		f.t.Fatalf("dev %v: %v %s", args, e, out)
	}
}

func (f *branchRepo) command(cmd, id string, args ...string) {
	f.t.Helper()
	if out, e := f.run("", nil, f.exe, append([]string{cmd, "--case", id}, args...)...); e != nil {
		f.t.Fatalf("%s %v: %v %s", cmd, args, e, out)
	}
}

func (f *branchRepo) pad(id string) string {
	return filepath.Join(f.tmp, "claude", "p", "abc", "scratchpad", "ai-org-"+id+".token")
}

func (f *branchRepo) use(id string) { f.token = f.pad(id) }

func (f *branchRepo) add(want bool, id, topic, path string) {
	f.t.Helper()
	f.call(want, "branch", "add", "--project", f.repo, "--case", id, "--topic", topic, "--path", path)
}

func (f *branchRepo) asChild() {
	f.t.Helper()
	f.command("finish", f.parent, "--status-unchanged")
	f.command("start", f.child, "--agent", "Claude Code child", "--token-file", f.pad(f.child))
	f.use(f.child)
}

func (f *branchRepo) asParent() {
	f.t.Helper()
	f.command("finish", f.child, "--status-unchanged")
	f.command("start", f.parent, "--agent", "Claude Code parent", "--token-file", f.pad(f.parent))
	f.use(f.parent)
}

func (f *branchRepo) ask(dir, name string) bool {
	f.t.Helper()
	b, _ := json.Marshal(map[string]any{"session_id": "abc", "tool_input": map[string]string{"file_path": filepath.Join(dir, name)}})
	_, e := f.run("", b, f.exe, "dev", "claude-guard")
	return e == nil
}

func (f *branchRepo) guard(dir, op string) bool {
	_, e := f.run(dir, nil, f.exe, "dev", "git-guard", op)
	return e == nil
}

func branchRefused(t *testing.T, f *branchRepo) {
	f.add(false, f.child, "Bad Topic", f.copy)
	f.add(false, f.parent, "work", f.copy)
	f.add(false, "case-"+strings.Repeat("f", 32), "work", f.copy)
	f.add(false, f.child, "work", "relative")
	f.add(false, f.child, "work", filepath.Join(f.repo, "inside"))
	f.add(false, f.child, "work", f.base) // exists, and holds the repository
	f.token = ""
	f.add(false, f.child, "work", f.copy)
	f.use(f.parent)
	if _, e := os.Stat(f.records); !os.IsNotExist(e) {
		t.Fatal("a refused request was recorded", e)
	}
	// A failure of Git takes the record back.
	f.git(true, f.repo, "branch", f.branch)
	f.add(false, f.child, "work", f.copy)
	if b, e := os.ReadFile(f.records); e != nil || strings.TrimSpace(string(b)) != "[]" {
		t.Fatal("the record was not taken back", e, string(b))
	}
	f.git(true, f.repo, "branch", "-D", f.branch)
	// Nobody may be working on the child when its working copy appears.
	f.command("start", f.child, "--agent", "Claude Code child", "--token-file", f.pad(f.child))
	f.add(false, f.child, "work", f.copy)
	f.command("finish", f.child, "--token-file", f.pad(f.child), "--status-unchanged")
	f.add(true, f.child, "work", f.copy)
	f.add(false, f.child, "again", filepath.Join(f.base, "second"))

	if !dev.MatchesCase(f.copy, f.child, f.data) || dev.MatchesCase(f.copy, f.parent, f.data) || !dev.MatchesCase(f.repo, f.parent, f.data) || dev.MatchesCase(f.repo, f.child, f.data) {
		t.Fatal("a working copy has the wrong case")
	}
}

func branchRights(t *testing.T, f *branchRepo) {
	// The claim of the parent does not reach the child working copy.
	if !f.ask(f.repo, "a.txt") || f.ask(f.copy, "a.txt") || f.guard(f.copy, "commit") || !f.guard(f.repo, "commit") || !f.guard(f.copy, "push") {
		t.Fatal("wrong rights with the claim of the parent")
	}
	if f.ask(filepath.Join(f.data, "cases", f.parent), "branches.json") {
		t.Fatal("the records can be edited by hand")
	}
	f.command("finish", f.parent, "--status-unchanged")
	f.command("start", f.child, "--agent", "Claude Code child", "--token-file", f.pad(f.child))
	f.use(f.child)
	if f.ask(f.repo, "a.txt") || !f.ask(f.copy, "a.txt") || !f.ask(f.copy, "new.txt") || f.guard(f.repo, "commit") || !f.guard(f.copy, "commit") || f.guard(f.copy, "push") || f.guard(f.repo, "push") {
		t.Fatal("wrong rights with the claim of the child")
	}
	for _, name := range []string{"STATUS.md", "status.MD", "AGENTS.md", "CLAUDE.md", ".ai-org.json", ".git"} {
		if f.ask(f.copy, name) {
			t.Fatal("the child can edit", name)
		}
	}
	f.call(false, "branch", "remove", "--project", f.repo, "--case", f.child)
	f.call(false, "branch", "add", "--project", f.copy, "--case", f.parent, "--topic", "x", "--path", filepath.Join(f.base, "third"))
	if _, e := os.Stat(filepath.Join(f.base, "third")); !os.IsNotExist(e) {
		t.Fatal("a child made a working copy", e)
	}
}

func branchCommits(t *testing.T, f *branchRepo) {
	f.asChild()
	f.write(f.copy, "a.txt")
	f.call(false, "finish", "--project", f.copy, "--case-status-unchanged") // not committed
	f.git(true, f.copy, "commit", "-qam", "child work")
	// Files of the parent, also under a new name.
	f.write(f.copy, "STATUS.md")
	f.git(false, f.copy, "commit", "-qam", "status")
	f.git(true, f.copy, "reset", "-q", "--hard")
	f.git(true, f.copy, "mv", "STATUS.md", "other.md")
	f.git(false, f.copy, "commit", "-qm", "rename")
	f.git(true, f.copy, "reset", "-q", "--hard")
	// A merge that keeps the old files of the parent would undo its work later.
	f.git(true, f.copy, "branch", "side", "HEAD~1")
	f.git(true, f.copy, "merge", "-q", "--no-commit", "--no-ff", "-s", "ours", f.git(true, f.copy, "commit-tree", "side^{tree}", "-p", "side", "-m", "side"))
	f.git(false, f.copy, "commit", "-qm", "merge")
	f.git(true, f.copy, "merge", "--abort")
	// A step of Git that waits for its commit, with clean files.
	f.git(true, f.copy, "merge", "-q", "--no-commit", "--no-ff", "-s", "ours", f.git(true, f.copy, "commit-tree", "side^{tree}", "-p", "side", "-m", "side"))
	if f.git(true, f.copy, "status", "--porcelain") != "" {
		t.Fatal("the merge changed files")
	}
	f.call(false, "finish", "--project", f.copy, "--case-status-unchanged")
	f.git(true, f.copy, "merge", "--abort")
	f.call(true, "finish", "--project", f.copy, "--case-status-unchanged")
}

func branchLeftBranch(t *testing.T, f *branchRepo) {
	f.asChild()
	if !f.ask(f.copy, "a.txt") || !f.guard(f.copy, "commit") {
		t.Fatal("no rights before the change")
	}
	// A copy that Git has not completed.
	lock := filepath.Join(f.repo, ".git", "worktrees", "child", "locked")
	check(t, os.WriteFile(lock, []byte("initializing"), 0600))
	if f.ask(f.copy, "a.txt") || f.guard(f.copy, "commit") {
		t.Fatal("an incomplete copy was accepted")
	}
	check(t, os.Remove(lock))
	// Another branch or a detached HEAD in the child, or its branch elsewhere.
	f.git(true, f.copy, "switch", "-q", "-c", "elsewhere")
	if f.ask(f.copy, "a.txt") || f.guard(f.copy, "commit") || f.guard(f.copy, "push") {
		t.Fatal("the child left its branch")
	}
	f.git(true, f.repo, "switch", "-q", f.branch)
	if f.ask(f.repo, "a.txt") || f.guard(f.repo, "commit") {
		t.Fatal("the branch of the child was opened elsewhere")
	}
	f.git(true, f.repo, "switch", "-q", "main")
	f.git(true, f.copy, "switch", "-q", "--detach")
	if f.ask(f.copy, "a.txt") || f.guard(f.copy, "commit") {
		t.Fatal("a detached child was accepted")
	}
	f.git(true, f.copy, "switch", "-q", f.branch)
}

func branchRecords(t *testing.T, f *branchRepo) {
	f.asChild()
	if !f.ask(f.copy, "a.txt") || !f.guard(f.copy, "commit") {
		t.Fatal("no rights before the change")
	}
	// Records that cannot be read stop both.
	good, e := os.ReadFile(f.records)
	check(t, e)
	for _, bad := range []string{"", "null", "{}", string(good) + "[]", strings.Replace(string(good), `"Case"`, `"Other"`, 1), strings.Replace(string(good), f.parent, f.child, 1), strings.Replace(string(good), f.parent, "case-"+strings.Repeat("f", 32), 1)} {
		check(t, os.WriteFile(f.records, []byte(bad), 0600))
		if f.ask(f.copy, "a.txt") || f.guard(f.copy, "commit") || dev.MatchesCase(f.repo, f.parent, f.data) {
			t.Fatalf("accepted %q", bad)
		}
	}
	// A lost file does not turn the child back into its parent.
	check(t, os.Remove(f.records))
	if f.ask(f.copy, "a.txt") || f.guard(f.copy, "commit") || f.guard(f.copy, "push") || dev.MatchesCase(f.copy, f.parent, f.data) || dev.MatchesCase(f.repo, f.parent, f.data) {
		t.Fatal("accepted a lost record")
	}
	f.call(false, "finish", "--project", f.copy, "--case-status-unchanged")
	// An old backup without the child.
	check(t, os.WriteFile(f.records, []byte("[]"), 0600))
	if f.ask(f.copy, "a.txt") || f.guard(f.copy, "commit") || f.guard(f.copy, "push") || dev.MatchesCase(f.copy, f.parent, f.data) || !dev.MatchesCase(f.repo, f.parent, f.data) {
		t.Fatal("a child without its record became its parent")
	}
	check(t, os.WriteFile(f.records, good, 0600))
}

func branchRemove(t *testing.T, f *branchRepo) {
	// The copy holds a commit of its own.
	f.asChild()
	f.write(f.copy, "a.txt")
	f.git(true, f.copy, "commit", "-qam", "child work")
	f.asParent()
	f.call(false, "branch", "remove", "--project", f.repo, "--case", f.parent)
	f.write(f.copy, "untracked.txt")
	f.call(false, "branch", "remove", "--project", f.repo, "--case", f.child)
	if !dev.MatchesCase(f.copy, f.child, f.data) {
		t.Fatal("a refused removal lost the record")
	}
	check(t, os.Remove(filepath.Join(f.copy, "untracked.txt")))
	// Ignored files and commits outside the branch would be lost as well.
	exclude := filepath.Join(f.repo, ".git", "info", "exclude")
	check(t, os.MkdirAll(filepath.Dir(exclude), 0700))
	check(t, os.WriteFile(exclude, []byte("*.local\n"), 0600))
	f.write(f.copy, "keys.local")
	f.call(false, "branch", "remove", "--project", f.repo, "--case", f.child)
	check(t, os.Remove(filepath.Join(f.copy, "keys.local")))
	// Changes that git status does not show, also under a name that Git quotes.
	hiddenName := "メモ.txt"
	for _, mark := range []string{"assume-unchanged", "skip-worktree"} {
		f.git(true, f.copy, "update-index", "--"+mark, hiddenName)
		old, e := os.ReadFile(filepath.Join(f.copy, hiddenName))
		check(t, e)
		check(t, os.WriteFile(filepath.Join(f.copy, hiddenName), []byte("hidden"), 0600))
		if f.git(true, f.copy, "status", "--porcelain") != "" {
			t.Fatal("the change is not hidden", mark)
		}
		f.call(false, "branch", "remove", "--project", f.repo, "--case", f.child)
		if b, e := os.ReadFile(filepath.Join(f.copy, hiddenName)); e != nil || string(b) != "hidden" {
			t.Fatal("lost a hidden change", mark, e)
		}
		check(t, os.WriteFile(filepath.Join(f.copy, hiddenName), old, 0600))
		f.git(true, f.copy, "update-index", "--no-"+mark, hiddenName)
	}
	f.git(true, f.copy, "switch", "-q", "--detach")
	f.call(false, "branch", "remove", "--project", f.repo, "--case", f.child)
	f.git(true, f.copy, "switch", "-q", f.branch)
	// Moved away, but still known to Git.
	check(t, os.Rename(f.copy, f.copy+"-moved"))
	f.call(false, "branch", "remove", "--project", f.repo, "--case", f.child)
	check(t, os.Rename(f.copy+"-moved", f.copy))
	f.git(true, f.repo, "worktree", "move", f.copy, f.copy+"-moved")
	f.call(false, "branch", "remove", "--project", f.repo, "--case", f.child)
	f.git(true, f.repo, "worktree", "move", f.copy+"-moved", f.copy)
	f.call(true, "branch", "remove", "--project", f.repo, "--case", f.child)
	if f.git(true, f.repo, "log", "-1", "--format=%s", f.branch) != "child work" {
		t.Fatal("the commits of the child are gone")
	}
	if _, e := os.Stat(f.copy); !os.IsNotExist(e) {
		t.Fatal("the working copy remains", e)
	}
	f.git(true, f.repo, "merge", "-q", f.branch)
	f.add(true, f.child, "again", f.copy) // The place is free again.
}

func branchFailedHook(t *testing.T, f *branchRepo) {
	// A hook that fails after the copy exists: the record stays, and removal cleans up.
	hook := filepath.Join(f.hooks, "post-checkout")
	check(t, os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0700))
	f.add(false, f.child, "hook", f.copy)
	check(t, os.Remove(hook))
	if !dev.MatchesCase(f.copy, f.child, f.data) {
		t.Fatal("a copy without its record")
	}
	f.call(true, "branch", "remove", "--project", f.repo, "--case", f.child)
}

func branchKilled(t *testing.T, f *branchRepo) {
	// The program dies while Git fills the copy.
	attributes := filepath.Join(f.repo, ".git", "info", "attributes")
	hold := filepath.Join(f.base, "hold")
	check(t, os.WriteFile(attributes, []byte("a.txt filter=slow\n"), 0600))
	check(t, os.WriteFile(hold, nil, 0600))
	slow := filepath.ToSlash(filepath.Join(f.base, "slow"))
	check(t, os.WriteFile(slow, []byte("#!/bin/sh\n: > \""+slow+".started\"\ni=0\nwhile [ -e \""+filepath.ToSlash(hold)+"\" ] && [ $i -lt 60 ]; do sleep 1; i=$((i+1)); done\ncat\n"), 0700))
	f.git(true, f.repo, "config", "filter.slow.smudge", "sh '"+slow+"'")
	dying := exec.Command(f.exe, "dev", "branch", "add", "--project", f.repo, "--case", f.child, "--topic", "crash", "--path", f.copy)
	dying.Env = f.env()
	check(t, dying.Start())
	for i := 0; ; i++ {
		if _, e := os.Stat(slow + ".started"); e == nil {
			break
		}
		if i == 300 {
			t.Fatal("Git did not start to fill the copy")
		}
		time.Sleep(100 * time.Millisecond)
	}
	// taskkill also fails when a child ended by itself in the meantime. What counts
	// is the program: it cannot end before the hold is removed, except by this.
	b, killed := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(dying.Process.Pid)).CombinedOutput()
	if killed != nil && dying.Process.Kill() == nil {
		t.Fatal("taskkill left the program running", killed, string(b))
	}
	if dying.Wait() == nil {
		t.Fatal("the program was not stopped", killed, string(b))
	}
	check(t, os.Remove(hold))
	check(t, os.Remove(attributes))
	f.git(true, f.repo, "config", "--unset", "filter.slow.smudge")
	if f.ask(f.copy, "a.txt") || f.guard(f.copy, "commit") || !f.ask(f.repo, "a.txt") {
		t.Fatal("wrong rights after the stop")
	}
	f.call(false, "branch", "remove", "--project", f.repo, "--case", f.child)
	for i := 0; ; i++ { // The README tells the parent to do this.
		b, e := exec.Command("git", "-C", f.repo, "worktree", "remove", "-f", "-f", f.copy).CombinedOutput()
		if e == nil {
			break
		}
		if i == 100 {
			t.Fatal(e, string(b))
		}
		time.Sleep(100 * time.Millisecond)
	}
	f.call(true, "branch", "remove", "--project", f.repo, "--case", f.child)
}

func branchForgotten(t *testing.T, f *branchRepo) {
	// A folder that Git no longer knows is left alone.
	f.add(true, f.child, "gone", f.copy)
	check(t, os.Rename(filepath.Join(f.copy, ".git"), filepath.Join(f.base, "old-git")))
	f.git(true, f.repo, "worktree", "prune", "--expire", "now")
	f.call(true, "branch", "remove", "--project", f.repo, "--case", f.child)
	if _, e := os.Stat(filepath.Join(f.copy, "a.txt")); e != nil {
		t.Fatal("removed files that Git did not know", e)
	}
	f.call(false, "branch", "list", "--project", f.repo)
}
