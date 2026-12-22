package dev

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// LaunchState identifies the clean branch and commit seen when a project was selected.
type LaunchState struct{ dir, branch, head string }

// ReadLaunchState refuses unborn, detached, dirty or partly unreadable repositories.
// One status call supplies branch, commit and changes. It does not refresh the index.
func ReadLaunchState(dir string) (LaunchState, error) {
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
