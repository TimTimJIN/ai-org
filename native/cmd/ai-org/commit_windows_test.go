package main

import (
	"ai-org/native/extensions/relay"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRelayCommit(t *testing.T) {
	if apart(t) {
		return
	}
	id, _, cases, folder := scheduledFixture(t)
	project := projectOf(t, folder)
	temp := t.TempDir()
	t.Setenv("TMP", temp) // Asked before TEMP.
	t.Setenv("TEMP", temp)
	config := filepath.Join(t.TempDir(), "gitconfig")
	hooks := filepath.Join(t.TempDir(), "hooks")
	putFile(t, config, "[user]\n\tname = t\n\temail = t@example.invalid\n")
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	check(t, os.MkdirAll(relay.TokenFolder(), 0700))
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", project}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatal(args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	var halt error
	token := filepath.Join(relay.TokenFolder(), "t.token")
	session := func(args ...string) error {
		return sessionCommand(append(args, "--case", id, "--token-file", token), io.Discard)
	}
	commit := func() error { // Between the claim and its return.
		t.Helper()
		check(t, session("start", "--agent", "Codex relay 20261226-000000-aaaa"))
		err := relayCommit(t.Context(), id, project, "20261226-000000-aaaa", token, func() error { return halt })
		check(t, session("finish", "--status-unchanged"))
		return err
	}
	free := func() {
		t.Helper()
		tokens, _ := filepath.Glob(filepath.Join(relay.TokenFolder(), "*"))
		if _, err := os.Stat(filepath.Join(cases, id, ".editing", "owner.json")); err == nil || len(tokens) != 0 {
			t.Fatal("claim left", tokens)
		}
	}
	first := git("rev-parse", "HEAD")
	if err := commit(); err != nil || git("rev-parse", "HEAD") != first {
		t.Fatal("nothing to commit", err)
	}
	free()

	// A hook the agent wrote does not run. One of the user's settings does.
	putFile(t, filepath.Join(project, "own", "pre-commit"), "#!/bin/sh\necho x > ran-own\n")
	git("config", "--local", "core.hooksPath", "own")
	putFile(t, filepath.Join(project, "新 規.txt"), "a")
	if err := commit(); err != nil || git("status", "--porcelain") != "" || git("log", "-1", "--format=%s") != "Apply Codex changes from relay 20261226-000000-aaaa" {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(project, "ran-own")); err == nil {
		t.Fatal("ran a hook of the agent")
	}
	free()
	putFile(t, filepath.Join(hooks, "pre-commit"), "#!/bin/sh\n[ -f \"$AI_ORG_TOKEN_FILE\" ] || exit 1\nexit 7\n")
	git("config", "--global", "core.hooksPath", filepath.ToSlash(hooks))
	before := git("rev-parse", "HEAD")
	putFile(t, filepath.Join(project, "b.txt"), "b")
	if err := commit(); err == nil || git("rev-parse", "HEAD") != before || git("status", "--porcelain") == "" {
		t.Fatal("refusal ignored", err)
	}
	free()
	git("config", "--global", "--unset", "core.hooksPath")

	// What would run other programs or came too late is left for a person.
	refused := func(name string) {
		t.Helper()
		if err := commit(); err == nil || git("rev-parse", "HEAD") != before {
			t.Fatal(name, err)
		}
		free()
	}
	halt = errors.New("stopped")
	refused("stop")
	halt = nil
	git("config", "--local", "filter.x.clean", "sh own/clean")
	refused("filter")
	git("config", "--local", "--unset", "filter.x.clean")
	more := filepath.Join(project, ".git", "more")
	putFile(t, more, "[filter \"x\"]\n\tclean = sh own/clean\n")
	git("config", "--local", "include.path", "more")
	refused("included filter")
	git("config", "--local", "--unset", "include.path")
	git("config", "--local", "extensions.worktreeConfig", "true")
	git("config", "--worktree", "gpg.program", "own/sign")
	refused("signing program of the worktree")
	git("config", "--worktree", "--unset", "gpg.program")
	link := filepath.Join(project, "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, t.TempDir()).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	refused("junction")
	check(t, os.Remove(link))
	inner := filepath.Join(project, "sub", ".git")
	putFile(t, filepath.Join(inner, "config"), "[core]\n")
	refused("nested repository")
	check(t, os.RemoveAll(filepath.Dir(inner)))
	if relayCommit(t.Context(), id, project, "20261226-000000-aaaa", token, func() error { return nil }) == nil || git("rev-parse", "HEAD") != before {
		t.Fatal("committed without a claim")
	}
	if err := commit(); err != nil || git("status", "--porcelain") != "" {
		t.Fatal(err)
	}
	free()
	check(t, os.Remove(filepath.Join(project, ".ai-org.json")))
	if err := commit(); err != nil || git("status", "--porcelain") == "" {
		t.Fatal("committed in a folder that is not registered", err)
	}
	free()
}
