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
func TestDevBranch(t *testing.T) {
	if _, e := exec.LookPath("git"); e != nil {
		t.Skip("Git required for project integration")
	}
	parent, child := setup(t)
	data := os.Getenv("AI_ORG_DATA")
	tmp := t.TempDir()
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	t.Setenv("AI_ORG_CONFIG", filepath.Join(tmp, "absent.json"))
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(tmp, "absent.gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	exe := filepath.Join(t.TempDir(), "ai-org.exe")
	if b, e := exec.Command("go", "build", "-o", exe, ".").CombinedOutput(); e != nil {
		t.Fatal(e, string(b))
	}
	base := t.TempDir()
	repo, copyDir := filepath.Join(base, "repo"), filepath.Join(base, "child")
	git := func(want bool, dir string, args ...string) string {
		t.Helper()
		b, e := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if (e == nil) != want {
			t.Fatalf("git %v: %v %s", args, e, b)
		}
		return strings.TrimSpace(string(b))
	}
	write := func(dir, name string) {
		t.Helper()
		check(t, os.WriteFile(filepath.Join(dir, name), []byte(name+dir), 0600))
	}
	call := func(want bool, args ...string) {
		t.Helper()
		var b bytes.Buffer
		if e := run(append([]string{"dev"}, args...), &b); (e == nil) != want {
			t.Fatalf("dev %v: %v %s", args, e, b.String())
		}
	}
	check(t, os.Mkdir(repo, 0700))
	git(true, repo, "init", "-q", "-b", "main")
	git(true, repo, "config", "user.email", "test@example.invalid")
	git(true, repo, "config", "user.name", "test")
	pad := func(id string) string {
		return filepath.Join(tmp, "claude", "p", "abc", "scratchpad", "ai-org-"+id+".token")
	}
	use := func(id string) { t.Helper(); t.Setenv("AI_ORG_TOKEN_FILE", pad(id)) }
	command(t, "start", parent, "--agent", "Claude Code parent", "--token-file", pad(parent))
	use(parent)
	call(true, "register", "--project", repo, "--case", parent, "--status-file", "STATUS.md", "--check-json", `["git","--version"]`)
	write(repo, "STATUS.md")
	write(repo, "a.txt")
	write(repo, "メモ.txt")
	git(true, repo, "add", ".")
	git(true, repo, "commit", "-qm", "start")
	hooks := t.TempDir()
	for name, op := range map[string]string{"pre-commit": "commit", "pre-push": "push"} {
		src := "#!/bin/sh\nexec \"" + filepath.ToSlash(exe) + "\" dev git-guard " + op + "\n"
		check(t, os.WriteFile(filepath.Join(hooks, name), []byte(src), 0700))
	}
	git(true, repo, "config", "core.hooksPath", hooks)

	add := func(want bool, id, topic, path string) {
		t.Helper()
		call(want, "branch", "add", "--project", repo, "--case", id, "--topic", topic, "--path", path)
	}
	records := filepath.Join(data, "cases", parent, "branches.json")
	add(false, child, "Bad Topic", copyDir)
	add(false, parent, "work", copyDir)
	add(false, "case-"+strings.Repeat("f", 32), "work", copyDir)
	add(false, child, "work", "relative")
	add(false, child, "work", filepath.Join(repo, "inside"))
	add(false, child, "work", base) // exists, and holds the repository
	t.Setenv("AI_ORG_TOKEN_FILE", "")
	add(false, child, "work", copyDir)
	use(parent)
	if _, e := os.Stat(records); !os.IsNotExist(e) {
		t.Fatal("a refused request was recorded", e)
	}
	// A failure of Git takes the record back.
	branch := "case/" + child[5:13] + "-work"
	git(true, repo, "branch", branch)
	add(false, child, "work", copyDir)
	if b, e := os.ReadFile(records); e != nil || strings.TrimSpace(string(b)) != "[]" {
		t.Fatal("the record was not taken back", e, string(b))
	}
	git(true, repo, "branch", "-D", branch)
	// Nobody may be working on the child when its working copy appears.
	command(t, "start", child, "--agent", "Claude Code child", "--token-file", pad(child))
	add(false, child, "work", copyDir)
	command(t, "finish", child, "--token-file", pad(child), "--status-unchanged")
	add(true, child, "work", copyDir)
	add(false, child, "again", filepath.Join(base, "second"))

	if !dev.MatchesCase(copyDir, child, data) || dev.MatchesCase(copyDir, parent, data) || !dev.MatchesCase(repo, parent, data) || dev.MatchesCase(repo, child, data) {
		t.Fatal("a working copy has the wrong case")
	}

	ask := func(dir, name string) bool {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"session_id": "abc", "tool_input": map[string]string{"file_path": filepath.Join(dir, name)}})
		cmd := exec.Command(exe, "dev", "claude-guard")
		cmd.Stdin = bytes.NewReader(b)
		return cmd.Run() == nil
	}
	guard := func(dir string, op string) bool {
		cmd := exec.Command(exe, "dev", "git-guard", op)
		cmd.Dir = dir
		return cmd.Run() == nil
	}
	// The claim of the parent does not reach the child working copy.
	if !ask(repo, "a.txt") || ask(copyDir, "a.txt") || guard(copyDir, "commit") || !guard(repo, "commit") || !guard(copyDir, "push") {
		t.Fatal("wrong rights with the claim of the parent")
	}
	if ask(filepath.Join(data, "cases", parent), "branches.json") {
		t.Fatal("the records can be edited by hand")
	}
	command(t, "finish", parent, "--status-unchanged")
	command(t, "start", child, "--agent", "Claude Code child", "--token-file", pad(child))
	use(child)
	if ask(repo, "a.txt") || !ask(copyDir, "a.txt") || !ask(copyDir, "new.txt") || guard(repo, "commit") || !guard(copyDir, "commit") || guard(copyDir, "push") || guard(repo, "push") {
		t.Fatal("wrong rights with the claim of the child")
	}
	for _, name := range []string{"STATUS.md", "status.MD", "AGENTS.md", "CLAUDE.md", ".ai-org.json", ".git"} {
		if ask(copyDir, name) {
			t.Fatal("the child can edit", name)
		}
	}
	call(false, "branch", "remove", "--project", repo, "--case", child)
	call(false, "branch", "add", "--project", copyDir, "--case", parent, "--topic", "x", "--path", filepath.Join(base, "third"))
	if _, e := os.Stat(filepath.Join(base, "third")); !os.IsNotExist(e) {
		t.Fatal("a child made a working copy", e)
	}

	write(copyDir, "a.txt")
	call(false, "finish", "--project", copyDir, "--case-status-unchanged") // not committed
	git(true, copyDir, "commit", "-qam", "child work")
	// Files of the parent, also under a new name.
	write(copyDir, "STATUS.md")
	git(false, copyDir, "commit", "-qam", "status")
	git(true, copyDir, "reset", "-q", "--hard")
	git(true, copyDir, "mv", "STATUS.md", "other.md")
	git(false, copyDir, "commit", "-qm", "rename")
	git(true, copyDir, "reset", "-q", "--hard")
	// A merge that keeps the old files of the parent would undo its work later.
	git(true, copyDir, "branch", "side", "HEAD~1")
	git(true, copyDir, "merge", "-q", "--no-commit", "--no-ff", "-s", "ours", git(true, copyDir, "commit-tree", "side^{tree}", "-p", "side", "-m", "side"))
	git(false, copyDir, "commit", "-qm", "merge")
	git(true, copyDir, "merge", "--abort")
	// A copy that Git has not completed.
	lock := filepath.Join(repo, ".git", "worktrees", "child", "locked")
	check(t, os.WriteFile(lock, []byte("initializing"), 0600))
	if ask(copyDir, "a.txt") || guard(copyDir, "commit") {
		t.Fatal("an incomplete copy was accepted")
	}
	check(t, os.Remove(lock))
	// Another branch or a detached HEAD in the child, or its branch elsewhere.
	git(true, copyDir, "switch", "-q", "-c", "elsewhere")
	if ask(copyDir, "a.txt") || guard(copyDir, "commit") || guard(copyDir, "push") {
		t.Fatal("the child left its branch")
	}
	git(true, repo, "switch", "-q", branch)
	if ask(repo, "a.txt") || guard(repo, "commit") {
		t.Fatal("the branch of the child was opened elsewhere")
	}
	git(true, repo, "switch", "-q", "main")
	git(true, copyDir, "switch", "-q", "--detach")
	if ask(copyDir, "a.txt") || guard(copyDir, "commit") {
		t.Fatal("a detached child was accepted")
	}
	git(true, copyDir, "switch", "-q", branch)
	// Records that cannot be read stop both.
	good, e := os.ReadFile(records)
	check(t, e)
	for _, bad := range []string{"", "null", "{}", string(good) + "[]", strings.Replace(string(good), `"Case"`, `"Other"`, 1), strings.Replace(string(good), parent, child, 1), strings.Replace(string(good), parent, "case-"+strings.Repeat("f", 32), 1)} {
		check(t, os.WriteFile(records, []byte(bad), 0600))
		if ask(copyDir, "a.txt") || guard(copyDir, "commit") || dev.MatchesCase(repo, parent, data) {
			t.Fatalf("accepted %q", bad)
		}
	}
	// A lost file does not turn the child back into its parent.
	check(t, os.Remove(records))
	if ask(copyDir, "a.txt") || guard(copyDir, "commit") || guard(copyDir, "push") || dev.MatchesCase(copyDir, parent, data) || dev.MatchesCase(repo, parent, data) {
		t.Fatal("accepted a lost record")
	}
	call(false, "finish", "--project", copyDir, "--case-status-unchanged")
	// An old backup without the child.
	check(t, os.WriteFile(records, []byte("[]"), 0600))
	if ask(copyDir, "a.txt") || guard(copyDir, "commit") || guard(copyDir, "push") || dev.MatchesCase(copyDir, parent, data) || !dev.MatchesCase(repo, parent, data) {
		t.Fatal("a child without its record became its parent")
	}
	check(t, os.WriteFile(records, good, 0600))
	// A step of Git that waits for its commit, with clean files.
	git(true, copyDir, "merge", "-q", "--no-commit", "--no-ff", "-s", "ours", git(true, copyDir, "commit-tree", "side^{tree}", "-p", "side", "-m", "side"))
	if git(true, copyDir, "status", "--porcelain") != "" {
		t.Fatal("the merge changed files")
	}
	call(false, "finish", "--project", copyDir, "--case-status-unchanged")
	git(true, copyDir, "merge", "--abort")
	call(true, "finish", "--project", copyDir, "--case-status-unchanged")

	command(t, "start", parent, "--agent", "Claude Code parent", "--token-file", pad(parent))
	use(parent)
	call(false, "branch", "remove", "--project", repo, "--case", parent)
	write(copyDir, "untracked.txt")
	call(false, "branch", "remove", "--project", repo, "--case", child)
	if !dev.MatchesCase(copyDir, child, data) {
		t.Fatal("a refused removal lost the record")
	}
	check(t, os.Remove(filepath.Join(copyDir, "untracked.txt")))
	// Ignored files and commits outside the branch would be lost as well.
	exclude := filepath.Join(repo, ".git", "info", "exclude")
	check(t, os.MkdirAll(filepath.Dir(exclude), 0700))
	check(t, os.WriteFile(exclude, []byte("*.local\n"), 0600))
	write(copyDir, "keys.local")
	call(false, "branch", "remove", "--project", repo, "--case", child)
	check(t, os.Remove(filepath.Join(copyDir, "keys.local")))
	// Changes that git status does not show, also under a name that Git quotes.
	hiddenName := "メモ.txt"
	for _, mark := range []string{"assume-unchanged", "skip-worktree"} {
		git(true, copyDir, "update-index", "--"+mark, hiddenName)
		old, e := os.ReadFile(filepath.Join(copyDir, hiddenName))
		check(t, e)
		check(t, os.WriteFile(filepath.Join(copyDir, hiddenName), []byte("hidden"), 0600))
		if git(true, copyDir, "status", "--porcelain") != "" {
			t.Fatal("the change is not hidden", mark)
		}
		call(false, "branch", "remove", "--project", repo, "--case", child)
		if b, e := os.ReadFile(filepath.Join(copyDir, hiddenName)); e != nil || string(b) != "hidden" {
			t.Fatal("lost a hidden change", mark, e)
		}
		check(t, os.WriteFile(filepath.Join(copyDir, hiddenName), old, 0600))
		git(true, copyDir, "update-index", "--no-"+mark, hiddenName)
	}
	git(true, copyDir, "switch", "-q", "--detach")
	call(false, "branch", "remove", "--project", repo, "--case", child)
	git(true, copyDir, "switch", "-q", branch)
	// Moved away, but still known to Git.
	check(t, os.Rename(copyDir, copyDir+"-moved"))
	call(false, "branch", "remove", "--project", repo, "--case", child)
	check(t, os.Rename(copyDir+"-moved", copyDir))
	git(true, repo, "worktree", "move", copyDir, copyDir+"-moved")
	call(false, "branch", "remove", "--project", repo, "--case", child)
	git(true, repo, "worktree", "move", copyDir+"-moved", copyDir)
	call(true, "branch", "remove", "--project", repo, "--case", child)
	if git(true, repo, "log", "-1", "--format=%s", branch) != "child work" {
		t.Fatal("the commits of the child are gone")
	}
	if _, e := os.Stat(copyDir); !os.IsNotExist(e) {
		t.Fatal("the working copy remains", e)
	}
	git(true, repo, "merge", "-q", branch)
	// A hook that fails after the copy exists: the record stays, and removal cleans up.
	hook := filepath.Join(hooks, "post-checkout")
	check(t, os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0700))
	add(false, child, "hook", copyDir)
	check(t, os.Remove(hook))
	if !dev.MatchesCase(copyDir, child, data) {
		t.Fatal("a copy without its record")
	}
	call(true, "branch", "remove", "--project", repo, "--case", child)
	// The program dies while Git fills the copy.
	attributes := filepath.Join(repo, ".git", "info", "attributes")
	hold := filepath.Join(base, "hold")
	check(t, os.WriteFile(attributes, []byte("a.txt filter=slow\n"), 0600))
	check(t, os.WriteFile(hold, nil, 0600))
	slow := filepath.ToSlash(filepath.Join(base, "slow"))
	check(t, os.WriteFile(slow, []byte("#!/bin/sh\n: > \""+slow+".started\"\ni=0\nwhile [ -e \""+filepath.ToSlash(hold)+"\" ] && [ $i -lt 60 ]; do sleep 1; i=$((i+1)); done\ncat\n"), 0700))
	git(true, repo, "config", "filter.slow.smudge", "sh '"+slow+"'")
	dying := exec.Command(exe, "dev", "branch", "add", "--project", repo, "--case", child, "--topic", "crash", "--path", copyDir)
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
	if b, e := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(dying.Process.Pid)).CombinedOutput(); e != nil {
		t.Fatal(e, string(b))
	}
	if dying.Wait() == nil {
		t.Fatal("the program was not stopped")
	}
	check(t, os.Remove(hold))
	check(t, os.Remove(attributes))
	git(true, repo, "config", "--unset", "filter.slow.smudge")
	if ask(copyDir, "a.txt") || guard(copyDir, "commit") || !ask(repo, "a.txt") {
		t.Fatal("wrong rights after the stop")
	}
	call(false, "branch", "remove", "--project", repo, "--case", child)
	for i := 0; ; i++ { // The README tells the parent to do this.
		b, e := exec.Command("git", "-C", repo, "worktree", "remove", "-f", "-f", copyDir).CombinedOutput()
		if e == nil {
			break
		}
		if i == 100 {
			t.Fatal(e, string(b))
		}
		time.Sleep(100 * time.Millisecond)
	}
	call(true, "branch", "remove", "--project", repo, "--case", child)
	// A folder that Git no longer knows is left alone.
	add(true, child, "gone", copyDir)
	check(t, os.Rename(filepath.Join(copyDir, ".git"), filepath.Join(base, "old-git")))
	git(true, repo, "worktree", "prune", "--expire", "now")
	call(true, "branch", "remove", "--project", repo, "--case", child)
	if _, e := os.Stat(filepath.Join(copyDir, "a.txt")); e != nil {
		t.Fatal("removed files that Git did not know", e)
	}
	call(false, "branch", "list", "--project", repo)
}
