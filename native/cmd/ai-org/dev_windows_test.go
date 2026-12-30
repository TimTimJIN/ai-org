package main

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Use an isolated repository, an isolated user policy and the actual Go hook.
func TestDevLifecycle(t *testing.T) {
	if _, e := exec.LookPath("git"); e != nil {
		t.Skip("Git required for project integration")
	}
	id, other := setup(t)
	dir := t.TempDir()
	exe := filepath.Join(t.TempDir(), "ai-org.exe")
	if b, e := exec.Command("go", "build", "-o", exe, ".").CombinedOutput(); e != nil {
		t.Fatal(e, string(b))
	}
	guardSource, e := os.Getwd()
	check(t, e)
	t.Chdir(dir)
	policy := filepath.Join(t.TempDir(), "policy.json")
	data, _ := json.Marshal(map[string]any{"dev_roots": []string{dir}, "data": os.Getenv("AI_ORG_DATA")})
	check(t, os.WriteFile(policy, data, 0600))
	t.Setenv("AI_ORG_CONFIG", policy)
	git := func(want bool, args ...string) {
		t.Helper()
		b, e := exec.Command("git", args...).CombinedOutput()
		if (e == nil) != want {
			t.Fatalf("git %v: %v %s", args, e, b)
		}
		if !want && !bytes.Contains(b, []byte("[ai-org]")) {
			t.Fatal("not our guard", string(b))
		}
	}
	git(true, "init", "-q")
	git(true, "config", "user.email", "test@example.invalid")
	git(true, "config", "user.name", "test")
	hooks := t.TempDir()
	for name, op := range map[string]string{"prepare-commit-msg": "commit", "pre-push": "push"} {
		src := "#!/bin/sh\nexec \"" + filepath.ToSlash(exe) + "\" dev git-guard " + op + "\n"
		check(t, os.WriteFile(filepath.Join(hooks, name), []byte(src), 0700))
	}
	git(true, "config", "--local", "core.hooksPath", hooks)
	const day = "2006-01-02"
	// Start from the preceding day so the rollover path runs in every suite.
	recorded := time.Now().AddDate(0, 0, -1).Format(day)
	check(t, os.WriteFile("STATUS.md", []byte("更新: "+recorded), 0600))
	git(true, "add", "STATUS.md")
	// Run the real pre-push hook without configuring a remote or sending data.
	prePush := func(want bool) {
		t.Helper()
		git(want, "hook", "run", "pre-push", "--", "fixture", "local")
	}
	git(false, "commit", "-m", "unregistered")
	prePush(false)
	dev := func(want bool, args ...string) {
		t.Helper()
		var b bytes.Buffer
		e := run(append([]string{"dev"}, args...), &b)
		if (e == nil) != want {
			t.Fatalf("dev %v: %v %s", args, e, b.String())
		}
	}
	dev(false, "register", "--case", id)
	token := filepath.Join(t.TempDir(), "session.token")
	command(t, "start", id, "--agent", "Codex", "--token-file", token)
	t.Setenv("AI_ORG_TOKEN_FILE", token)
	dev(true, "register", "--case", id, "--status-file", "STATUS.md", "--check-json", `["git","rev-parse","--verify","refs/tags/check-ready"]`)
	dev(false, "finish", "--case-status-unchanged")
	command(t, "guard", id)
	git(true, "add", ".ai-org.json")
	t.Setenv("AI_ORG_TOKEN_FILE", "")
	git(false, "commit", "-m", "missing token")
	prePush(false)
	foreign := filepath.Join(t.TempDir(), "other.token")
	command(t, "start", other, "--agent", "Codex", "--token-file", foreign)
	t.Setenv("AI_ORG_TOKEN_FILE", foreign)
	command(t, "guard", other)
	git(false, "commit", "-m", "other case")
	prePush(false)
	command(t, "finish", other, "--status-unchanged")
	t.Setenv("AI_ORG_TOKEN_FILE", token)
	prePush(true)
	t.Run("StableGuards", func(t *testing.T) { testStableGitGuards(t, exe, guardSource) })
	store, err := casestore.Open(filepath.Join(os.Getenv("AI_ORG_DATA"), "cases"), id)
	check(t, err)
	defer store.Close()
	m := editing.New(store)
	_, err = m.RequestPause()
	check(t, err)
	git(false, "commit", "-m", "paused")
	prePush(false)
	command(t, "pause-ack", id)
	prePush(false)
	status, err := m.Status("")
	check(t, err)
	_, err = m.Resume(*status.RequestID, "再開")
	check(t, err)
	git(false, "commit", "-m", "confirmation pending")
	prePush(false)
	command(t, "start", id, "--agent", "Codex")
	prePush(true)
	git(true, "commit", "-m", "test")
	dev(true, "git-guard", "push")
	dev(false, "finish", "--case-status-unchanged")
	command(t, "guard", id)
	git(true, "tag", "check-ready")
	check(t, os.WriteFile("untracked", []byte("test"), 0600))
	dev(false, "finish", "--case-status-unchanged")
	check(t, os.Remove("untracked"))
	dev(false, "finish")
	finish := func() error {
		return run([]string{"dev", "finish", "--case-status-unchanged"}, &bytes.Buffer{})
	}
	const stale = "STATUS.md の更新日を確認してください。"
	if err := finish(); err == nil || err.Error() != stale {
		t.Fatalf("expected stale date refusal, got %v", err)
	}
	command(t, "guard", id)
	for attempt := 0; ; attempt++ {
		started := time.Now()
		check(t, os.WriteFile("STATUS.md", fixtureStatus(started), 0600))
		git(true, "add", "STATUS.md")
		git(true, "commit", "-m", "refresh fixture date")
		dev(false, "finish")
		err := finish()
		now := time.Now()
		t.Logf("fixture start=%s end=%s retries=%d", started.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), attempt)
		if err == nil {
			break
		}
		if err.Error() != stale || !validRollover(started, now, attempt) {
			t.Fatal(err)
		}
		command(t, "guard", id)
	}
	dev(false, "git-guard", "commit")
	prePush(false)
	if _, e := os.Stat(token); !os.IsNotExist(e) {
		t.Fatal("missing cleanup")
	}
	t.Run("StableFinish", func(t *testing.T) {
		testStableFinish(t, exe, guardSource, id, token)
	})
}
func validRollover(start, end time.Time, attempt int) bool {
	elapsed := end.Sub(start)
	wall := end.Round(0).Sub(start.Round(0))
	return attempt == 0 && elapsed > 0 && elapsed < 5*time.Minute && (wall-elapsed).Abs() < time.Second && start.AddDate(0, 0, 1).Format(time.DateOnly) == end.Format(time.DateOnly)
}

func TestFixtureRollover(t *testing.T) {
	start := time.Date(2026, 12, 31, 23, 59, 59, 0, time.FixedZone("JST", 9*3600))
	if got := string(fixtureStatus(start)); got != "更新: 2026-12-31\n更新: 2027-01-01\n" {
		t.Fatal(got)
	}
	for _, tc := range []struct {
		delta   time.Duration
		attempt int
		want    bool
	}{
		{2 * time.Second, 0, true}, {time.Millisecond, 0, false}, {-time.Second, 0, false}, {24 * time.Hour, 0, false}, {2 * time.Second, 1, false},
	} {
		if validRollover(start, start.Add(tc.delta), tc.attempt) != tc.want {
			t.Fatal(tc)
		}
	}
}
func TestClaudeGuard(t *testing.T) {
	id, _ := setup(t)
	data := os.Getenv("AI_ORG_DATA")
	tmp := t.TempDir()
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	t.Setenv("AI_ORG_CONFIG", filepath.Join(tmp, "absent.json"))
	path := filepath.Join(os.TempDir(), "claude", "proj", "abc", "scratchpad", "ai-org-"+id+".token")
	command(t, "start", id, "--agent", "Claude Code test", "--token-file", path)
	for _, v := range []struct {
		rel, sub string
		allowed  bool
	}{{"STATUS.md", "", true}, {"outputs/a.txt", "", true}, {"ROLES.json", "", false}, {".editing/owner.json", "", false}, {"STATUS.md", "sub", false}} {
		b, _ := json.Marshal(map[string]any{"session_id": "abc", "agent_id": v.sub, "tool_input": map[string]string{"file_path": filepath.Join(data, "cases", id, v.rel)}})
		cmd := exec.Command(os.Args[0], "-test.run=^TestClaudeGuardChild$")
		cmd.Env = append(os.Environ(), "GO_AI_ORG_TEST_CHILD=1")
		cmd.Stdin = strings.NewReader(string(b))
		if out, e := cmd.CombinedOutput(); (e == nil) != v.allowed {
			t.Fatal(v, e, string(out))
		}
	}
	command(t, "finish", id, "--token-file", path, "--status-unchanged")

	// A scratchpad that is not named after the session.
	const session = "6e7bf06b-a759-4ca9-bc49-621c54c3ca8d"
	other := filepath.Join(os.TempDir(), "claude", "s", "203", "scratchpad", "ai-org-"+id+".token")
	ask := func(session string) error {
		b, _ := json.Marshal(map[string]any{"session_id": session, "tool_input": map[string]string{"file_path": filepath.Join(data, "cases", id, "STATUS.md")}})
		cmd := exec.Command(os.Args[0], "-test.run=^TestClaudeGuardChild$")
		cmd.Env = append(os.Environ(), "GO_AI_ORG_TEST_CHILD=1")
		cmd.Stdin = bytes.NewReader(b)
		out, e := cmd.CombinedOutput()
		if e != nil {
			return errors.New(string(out))
		}
		return nil
	}
	command(t, "start", id, "--agent", "Claude Code repo 6e7bf06b", "--token-file", other)
	check(t, ask(session))
	for _, s := range []string{"7e7bf06b-a759-4ca9-bc49-621c54c3ca8d", "6e7bf06", "repo", "abc"} {
		if e := ask(s); e == nil || !strings.Contains(e.Error(), "Claude Code repo 6e7bf06b") || !strings.Contains(e.Error(), "ai-org start") {
			t.Fatal(s, e)
		}
	}
	saved, e := os.ReadFile(other)
	check(t, e)
	check(t, os.WriteFile(other, []byte(strings.Repeat("0", len(saved))), 0600))
	if ask(session) == nil {
		t.Fatal("a wrong token was accepted for its name")
	}
	check(t, os.WriteFile(other, saved, 0600))
	check(t, ask(session))
	command(t, "finish", id, "--token-file", other, "--status-unchanged")
	if e := ask(session); e == nil || !strings.Contains(e.Error(), "保持者：なし") {
		t.Fatal(e)
	}
}
func TestClaudeGuardChild(t *testing.T) {
	if os.Getenv("GO_AI_ORG_TEST_CHILD") != "1" {
		return
	}
	if e := run([]string{"dev", "claude-guard"}, &bytes.Buffer{}); e != nil {
		t.Fatal(e)
	}
}
