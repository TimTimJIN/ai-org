package main

import (
	"ai-org/native/extensions/dev"
	"ai-org/native/extensions/relay"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// relayCommit commits what a sandboxed agent left in the working folder and
// returns its claim. The agent still holds the claim, so nobody else can have
// written since the turn was selected with a clean tree. It runs no code the
// agent may have written; the hooks of the user's own settings do run.
func relayCommit(ctx context.Context, id, folder, run, token string, stop func() error) (err error) {
	if err = sessionCommand([]string{"guard", "--case", id, "--token-file", token}, io.Discard); err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, sessionCommand([]string{"finish", "--case", id, "--token-file", token, "--status-unchanged"}, io.Discard))
	}()
	if _, err = os.Stat(filepath.Join(folder, ".ai-org.json")); err != nil {
		return nil // Not registered: such folders are never committed for anyone.
	}
	if err = plainTree(folder); err != nil {
		return err
	}
	program, err := exec.LookPath("git")
	if err != nil {
		return err
	}
	env := slices.DeleteFunc(os.Environ(), func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		return strings.EqualFold(name, "AI_ORG_TOKEN_FILE") || strings.EqualFold(name, "GIT_TERMINAL_PROMPT")
	})
	env = append(env, "AI_ORG_TOKEN_FILE="+token, "GIT_TERMINAL_PROMPT=0")
	git := func(args ...string) (string, error) {
		var out, problems bytes.Buffer
		argv := append([]string{program, "-c", "core.fsmonitor=false", "-C", folder}, args...)
		if err := dev.RunTool(ctx, folder, argv, env, "", &out, &problems, 2*time.Minute); err != nil {
			return "", errors.New("git " + args[0] + "：" + strings.TrimSpace(problems.String()+" "+err.Error()))
		}
		return strings.TrimSpace(out.String()), nil
	}
	settings, err := git("config", "--includes", "--show-scope", "--name-only", "--list")
	if err != nil {
		return err
	}
	for _, line := range strings.Split(settings, "\n") {
		scope, name, _ := strings.Cut(strings.TrimSpace(line), "\t")
		if (scope == "local" || scope == "worktree") && (strings.HasPrefix(name, "filter.") || strings.HasPrefix(name, "gpg.")) {
			return errors.New("リポジトリの設定（" + name + "）が別の命令を動かすため、中継はコミットしません。")
		}
	}
	changes := func() (string, error) { return git("status", "--porcelain", "--untracked-files=all") }
	if dirty, err := changes(); err != nil || dirty == "" {
		return err
	}
	// Without a setting Git looks in a folder that is not there.
	hooks, err := git("config", "--global", "--type=path", "--default", filepath.Join(relay.TokenFolder(), "no-hooks"), "--get", "core.hooksPath")
	if err != nil {
		return err
	}
	if _, err = git("add", "--all"); err != nil {
		return err
	}
	if err = stop(); err != nil {
		return err
	}
	if _, err = git("-c", "core.hooksPath="+hooks, "commit", "--quiet", "-m", "Apply Codex changes from relay "+run); err != nil {
		return err
	}
	dirty, err := changes()
	if err == nil && dirty != "" {
		err = errors.New("コミットの後も未コミットの変更があります。")
	}
	return err
}

// plainTree refuses a repository inside the folder, or one reached through a
// junction: Git would read settings there that the agent can write.
func plainTree(folder string) error {
	return filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeIrregular != 0 {
			return errors.New("作業フォルダーの中に別の場所へのリンクがあるため、中継はコミットしません。")
		}
		if !strings.EqualFold(d.Name(), ".git") || path == folder {
			return nil
		}
		if filepath.Dir(path) != folder {
			return errors.New("作業フォルダーの中に別のリポジトリがあるため、中継はコミットしません。")
		}
		if d.IsDir() {
			return filepath.SkipDir
		}
		return nil
	})
}
