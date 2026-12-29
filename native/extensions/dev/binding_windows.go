// Package dev contains project and Git policy. It is not imported by the case core.
package dev

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const configName = ".ai-org.json"

// MatchesCase is read-only. An unregistered project cannot be selected for unattended work.
func MatchesCase(dir, id, data string) bool {
	if !filepath.IsAbs(dir) || !isRoot(dir) {
		return false
	}
	p, e := binding(dir, policy{Data: data})
	return e == nil && p.Case == id && (p.Data == "" || strings.EqualFold(filepath.Clean(p.Data), filepath.Clean(data)))
}

var casePattern = regexp.MustCompile(`^case-[a-f0-9]{32}$`)

type project struct {
	Case   string   `json:"case"`
	Data   string   `json:"data"`
	Status []string `json:"status_files"`
	Check  []string `json:"check"`
	Parent string   `json:"-"` // set only in a child working copy
}
type policy struct {
	Roots   []string `json:"dev_roots"`
	Exclude []string `json:"exclude"`
	Data    string   `json:"data"`
}

func loadPolicy() (policy, error) {
	var p policy
	path := os.Getenv("AI_ORG_CONFIG")
	if path == "" {
		home, e := os.UserHomeDir()
		if e != nil {
			return p, e
		}
		path = filepath.Join(home, ".ai-org", "config.json")
	}
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return p, nil
	}
	if e != nil {
		return p, e
	}
	b = bytes.TrimSpace(bytes.TrimPrefix(b, []byte{239, 187, 191}))
	if len(b) == 0 || b[0] != '{' {
		return p, errors.New("共通設定の形式が不正です。")
	}
	e = json.Unmarshal(b, &p)
	return p, e
}
func git(dir string, args ...string) (string, error) {
	s, e := gitRaw(dir, args...)
	return strings.TrimSpace(s), e
}
func gitRaw(dir string, args ...string) (string, error) {
	for try := 1; ; try++ {
		s, e := gitOnce(dir, args...)
		if !readsOnly(args) || !unreadConfig(e) {
			return s, e
		}
		if try == 8 {
			// Not an ExitError: exit code 1 would be taken for "not set".
			return "", errors.New("git の設定を読み取れません。ほかの git の処理が終わってから、もう一度実行してください。")
		}
		time.Sleep(time.Duration(try) * 10 * time.Millisecond)
	}
}

// gitLimit is how long one git command may take.
var gitLimit = 30 * time.Second

func gitOnce(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	b, e := cmd.Output()
	if e != nil && ctx.Err() != nil {
		// Windows ends a killed program with code 1, the code for "not set".
		return "", errors.New("git が時間内に終わりませんでした。")
	}
	return string(b), e
}

// readsOnly tells whether the command may be run again without a side effect.
func readsOnly(args []string) bool {
	switch args[0] {
	case "rev-parse", "merge-base", "ls-tree", "ls-files", "show", "status", "diff":
		return true
	case "symbolic-ref":
		return len(args) == 3 && args[1] == "--quiet"
	case "config":
		return slices.Contains(args, "--get-all")
	case "worktree":
		return len(args) > 1 && args[1] == "list"
	}
	return false
}

// unreadConfig tells whether git failed because another git was replacing the
// shared config at that moment. On Windows git then warns "Permission denied"
// and can end with code 1, the same code as for a key that is not set.
func unreadConfig(e error) bool {
	var ex *exec.ExitError
	if !errors.As(e, &ex) || len(bytes.TrimSpace(ex.Stderr)) == 0 {
		return false
	}
	return ex.ExitCode() == 1 || ex.ExitCode() == 128 && bytes.Contains(ex.Stderr, []byte("reading the configuration files"))
}

// Head is the commit checked out in dir.
func Head(dir string) (string, error) { return git(dir, "rev-parse", "HEAD") }

// ReviewBase is the full name of commit, which must come before HEAD
// and hold other files.
func ReviewBase(dir, commit string) (string, error) {
	base, err := git(dir, "rev-parse", "--verify", "--quiet", "--end-of-options", commit+"^{commit}")
	if strings.TrimSpace(commit) == "" || err != nil || base == "" {
		return "", errors.New("--review-from のコミットが作業フォルダーにありません。")
	}
	if _, err = git(dir, "merge-base", "--is-ancestor", base, "HEAD"); err != nil {
		return "", errors.New("--review-from のコミットは、HEAD より前のコミットを指定してください。")
	}
	// Another commit can hold the same files: an empty one, or one that undoes.
	var trees [2]string
	for i, name := range []string{base, "HEAD"} {
		if trees[i], err = git(dir, "rev-parse", "--verify", "--quiet", "--end-of-options", name+"^{tree}"); err != nil || trees[i] == "" {
			return "", errors.New("--review-from のコミットから HEAD までの変更を、git で確かめられません。")
		}
	}
	if trees[0] == trees[1] {
		return "", errors.New("--review-from のコミットから HEAD までに変更がありません。変更をコミットし、その前のコミットを指定してください。")
	}
	return base, nil
}

func decode(b []byte) (project, error) {
	var p project
	if json.Unmarshal(bytes.TrimPrefix(b, []byte{239, 187, 191}), &p) != nil || !casePattern.MatchString(p.Case) {
		return p, errors.New("案件の結び付けが不正です。")
	}
	return p, nil
}
func worktree(dir string) (project, error) {
	path := filepath.Join(dir, configName)
	info, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return project{}, nil
	}
	if e != nil || !info.Mode().IsRegular() || info.Size() > 200000 {
		return project{}, errors.New("案件の設定を読み取れません。")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return project{}, e
	}
	return decode(b)
}
func option(dir, k string) (string, error) {
	s, e := git(dir, "config", "--local", "--get-all", k)
	var ex *exec.ExitError
	if errors.As(e, &ex) && ex.ExitCode() == 1 {
		return "", nil
	}
	if strings.ContainsAny(s, "\r\n") {
		return "", fmt.Errorf("設定の重複 %s", k)
	}
	return s, e
}

// binding gives the case whose claim allows writing in the working copy.
func binding(dir string, pol policy) (project, error) {
	p, e := registered(dir)
	if e != nil {
		return p, e
	}
	return p.child(dir, pol)
}
func registered(dir string) (project, error) {
	work, e := worktree(dir)
	if e != nil {
		return work, e
	}
	local, e := option(dir, "ai-org.case")
	if e != nil {
		return work, e
	}
	data, e := option(dir, "ai-org.data")
	if e != nil {
		return work, e
	}
	var head project
	if _, err := git(dir, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
		s, err := git(dir, "ls-tree", "HEAD", "--", configName)
		if err != nil {
			return work, err
		}
		if s != "" {
			raw, err := git(dir, "show", "HEAD:"+configName)
			if err != nil {
				return work, err
			}
			head, e = decode([]byte(raw))
			if e != nil {
				return work, e
			}
		}
	} else {
		var ex *exec.ExitError
		if !errors.As(err, &ex) || ex.ExitCode() != 1 {
			return work, err
		}
	}
	for _, id := range []string{local, head.Case} {
		if id == "" {
			continue
		}
		if !casePattern.MatchString(id) || work.Case != "" && work.Case != id {
			return work, errors.New("git 設定・作業ツリー・直前コミットの案件が一致しません。")
		}
		work.Case = id
	}
	if data != "" {
		work.Data = data
	} else if work.Data == "" {
		work.Data = head.Data
	}
	return work, nil
}

// Resolve existing ancestors of a possibly new file. Refuse ambiguous device
// paths and unresolved junctions rather than silently treating them as external.
func resolve(path string) (string, error) {
	if path == "" {
		return "", errors.New("対象の場所が未指定です。")
	}
	path = filepath.FromSlash(path)
	if strings.HasPrefix(path, `\\?\`) && len(path) > 6 && path[5] == ':' {
		path = path[4:]
	}
	if strings.HasPrefix(path, `\\`) {
		return "", errors.New("ローカルの通常パスを指定してください。")
	}
	abs, e := filepath.Abs(path)
	if e != nil {
		return "", e
	}
	if strings.Contains(strings.TrimPrefix(abs, filepath.VolumeName(abs)), ":") {
		return "", errors.New("不正なパスです。")
	}
	var tail string
	for {
		if _, e = os.Lstat(abs); e == nil {
			real, e := filepath.EvalSymlinks(abs)
			if e != nil {
				return "", e
			}
			return filepath.Join(real, tail), nil
		}
		if !os.IsNotExist(e) || filepath.Dir(abs) == abs {
			return "", e
		}
		tail = filepath.Join(filepath.Base(abs), tail)
		abs = filepath.Dir(abs)
	}
}
func (p policy) unregistered(path string) error {
	for i, dirs := range [][]string{p.Exclude, p.Roots} {
		for _, base := range dirs {
			root, e := resolve(base)
			if e != nil {
				return e
			}
			if r, e := filepath.Rel(root, path); e == nil && filepath.IsLocal(r) {
				if i == 0 {
					return nil
				}
				return errors.New("案件と結び付いていない開発リポジトリです。")
			}
		}
	}
	return nil
}
func dataFor(p project, c policy) (string, error) {
	data := p.Data
	if data == "" {
		data = os.Getenv("AI_ORG_DATA")
	}
	if data == "" {
		data = c.Data
	}
	if !filepath.IsAbs(data) {
		return "", errors.New("データの絶対パスが必要です。")
	}
	return resolve(data)
}
