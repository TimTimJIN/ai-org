package dev

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// redirected reports variables that make Git read something other than the given
// directory (git rev-parse --local-env-vars). Unattended selection refuses them, so
// neither the checks nor a later job can inherit them. Git hooks set some of these
// legitimately, so the shared git helper used by git-guard is not changed.
func redirected() bool {
	for _, name := range []string{
		"GIT_DIR", "GIT_WORK_TREE", "GIT_IMPLICIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_PREFIX",
		"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_SHALLOW_FILE",
		"GIT_GRAFT_FILE", "GIT_REPLACE_REF_BASE", "GIT_NO_REPLACE_OBJECTS",
		"GIT_CONFIG", "GIT_CONFIG_PARAMETERS",
	} {
		if _, ok := os.LookupEnv(name); ok {
			return true
		}
	}
	// The relay disables credential helpers this way. Other injected settings are refused.
	if v, ok := os.LookupEnv("GIT_CONFIG_COUNT"); ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return true
		}
		for i := range n {
			key := strings.ToLower(os.Getenv("GIT_CONFIG_KEY_" + strconv.Itoa(i)))
			if !strings.HasPrefix(key, "credential.") && !strings.HasPrefix(key, "http.") {
				return true
			}
		}
	}
	return false
}

// isRoot confirms that Git reads exactly dir. Environment variables, core.worktree
// (even when it names a parent) and subdirectories of a repository are refused.
func isRoot(dir string) bool {
	if redirected() {
		return false
	}
	top, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return false
	}
	root, err := resolve(top)
	if err != nil {
		return false
	}
	want, err := resolve(dir)
	return err == nil && strings.EqualFold(root, want)
}

// LaunchState identifies the clean branch and commit seen when a project was selected.
type LaunchState struct{ dir, branch, head string }

// Fingerprint ties selection and the second check to the same clean checkout.
func (s LaunchState) Fingerprint() string {
	sum := sha256.Sum256([]byte(s.dir + "\x00" + s.branch + "\x00" + s.head))
	return hex.EncodeToString(sum[:])
}

// ReadLaunchState refuses unborn, detached, dirty or partly unreadable repositories.
// One status call supplies branch, commit and changes. It does not refresh the index.
func ReadLaunchState(dir string) (LaunchState, error) {
	if !isRoot(dir) {
		return LaunchState{}, errors.New("対象と Git の作業ツリーのルートが一致しません。")
	}
	s := LaunchState{dir: dir}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "--no-optional-locks", "-c", "core.fsmonitor=false", "-C", dir,
		"status", "--porcelain=v2", "--branch", "--untracked-files=all", "--ignore-submodules=none")
	var warnings bytes.Buffer
	cmd.Stderr = &warnings
	b, err := cmd.Output()
	// Git exits 0 with only a warning when it cannot read a subdirectory.
	if err != nil || warnings.Len() != 0 {
		return LaunchState{}, errors.New("起動前の Git 状態を読み取れません。")
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if !strings.HasPrefix(line, "# ") {
			return LaunchState{}, errors.New("起動前に未コミットまたは未追跡の変更があります。")
		}
		if v, ok := strings.CutPrefix(line, "# branch.oid "); ok {
			s.head = v
		}
		if v, ok := strings.CutPrefix(line, "# branch.head "); ok {
			s.branch = v
		}
	}
	if s.head == "" || s.head == "(initial)" || s.branch == "" || s.branch == "(detached)" {
		return LaunchState{}, errors.New("起動前のブランチまたはコミットを確認できません。")
	}
	return s, nil
}

// Recheck must be called immediately before launch. The zero value is always refused.
func (s LaunchState) Recheck() error {
	if s.head == "" {
		return errors.New("候補選択時の Git 状態がありません。")
	}
	now, err := ReadLaunchState(s.dir)
	if err != nil {
		return err
	}
	if now != s {
		return errors.New("候補選択後にブランチまたはコミットが変わりました。")
	}
	return nil
}
