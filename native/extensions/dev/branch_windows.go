package dev

import (
	"ai-org/native/extensions/dev/branchbind"
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// branchFile, in the folder of the parent case, lists the child working copies.
const branchFile = "branches.json"

func readBranches(s *casestore.Store) ([]branchbind.Record, error) {
	b, e := s.Read(branchFile)
	if errors.Is(e, fs.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, fmt.Errorf("ブランチの登録を読み取れません：%w", e)
	}
	var list []branchbind.Record
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&list) != nil || list == nil {
		return nil, errors.New("ブランチの登録が不正です。")
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, errors.New("ブランチの登録が不正です。")
	}
	for _, r := range list {
		if r.Parent != s.CaseID() {
			return nil, errors.New("ブランチの登録の親案件が違います。")
		}
	}
	return list, branchbind.Validate(list)
}

func writeBranches(s *casestore.Store, list []branchbind.Record) error {
	if e := branchbind.Validate(list); e != nil {
		return e
	}
	if list == nil {
		list = []branchbind.Record{} // null would read as a broken file
	}
	b, e := json.MarshalIndent(list, "", "  ")
	if e != nil {
		return e
	}
	if _, e = s.Read(branchFile); errors.Is(e, fs.ErrNotExist) {
		return s.Create(branchFile, append(b, '\n'))
	} else if e != nil {
		return e
	}
	return s.Replace(branchFile, append(b, '\n'))
}

// gitFacts asks Git for the folders and the branch of a working copy.
func gitFacts(dir string) (branchbind.Facts, error) {
	var f branchbind.Facts
	for _, v := range []struct {
		out  *string
		name string
	}{{&f.Path, "--show-toplevel"}, {&f.GitDir, "--absolute-git-dir"}, {&f.Common, "--git-common-dir"}} {
		s, e := git(dir, "rev-parse", "--path-format=absolute", v.name)
		if e != nil {
			return f, e
		}
		if *v.out, e = resolve(s); e != nil {
			return f, e
		}
	}
	var e error
	var ex *exec.ExitError
	f.Head, e = git(dir, "symbolic-ref", "--quiet", "HEAD")
	if errors.As(e, &ex) && ex.ExitCode() == 1 {
		return f, nil // A detached HEAD has no branch, and never matches a child.
	}
	return f, e
}

// child replaces the case of the project by the case of its branch when dir is
// a registered child working copy. Without records nothing changes.
func (p project) child(dir string, pol policy) (project, error) {
	if p.Case == "" || p.Data == "" && pol.Data == "" && os.Getenv("AI_ORG_DATA") == "" {
		return p, nil // Without a data folder there are no records, and no claim either.
	}
	root, e := dataFor(p, pol)
	if e != nil {
		return p, e
	}
	s, e := casestore.Open(filepath.Join(root, "cases"), p.Case)
	if e != nil {
		return p, e // Never take a child for its parent because the records are out of reach.
	}
	defer s.Close()
	records, e := readBranches(s)
	if e != nil || len(records) == 0 {
		return p, e
	}
	f, e := gitFacts(dir)
	if e != nil {
		return p, e
	}
	f.Configured = p.Case // binding has compared the three sources.
	d, e := branchbind.Resolve(f, records)
	if e != nil {
		return p, fmt.Errorf("作業コピーを確認できません：%w", e)
	}
	if d.Child {
		// Git keeps this file until a new copy is complete.
		if _, e := os.Lstat(filepath.Join(f.GitDir, "locked")); !os.IsNotExist(e) {
			return p, errors.New("作業コピーの作成が途中か、固定されています。")
		}
		p.Parent, p.Case = p.Case, d.Case
	}
	return p, nil
}

func (p project) decision() branchbind.Decision {
	return branchbind.Decision{Case: p.Case, Child: p.Parent != ""}
}

// forOperation gives the project whose claim allows op.
func (p project) forOperation(op string) (project, error) {
	parent := p.Parent
	if parent == "" {
		parent = p.Case
	}
	id, e := branchbind.Require(p.decision(), op, parent)
	p.Case = id
	return p, e
}

// checkStaged refuses a child commit that contains files of the parent. Both
// names of a renamed file are listed.
func (p project) checkStaged(dir string) error {
	if p.Parent == "" {
		return nil
	}
	// A merge that keeps the old files of the parent shows no change here, and
	// would take back the work of the parent later. The parent merges.
	merge, e := git(dir, "rev-parse", "--path-format=absolute", "--git-path", "MERGE_HEAD")
	if e != nil {
		return e
	}
	if _, e = os.Lstat(merge); !os.IsNotExist(e) {
		return errors.New("子の作業コピーでは統合のコミットを作りません。git merge --abort で戻し、統合は親の案件で行ってください。")
	}
	s, e := gitRaw(dir, "diff", "--cached", "--name-only", "--no-renames", "--ignore-submodules=none", "-z", "HEAD")
	if e != nil {
		return e
	}
	var names []string
	if s = strings.TrimSuffix(s, "\x00"); s != "" {
		names = strings.Split(s, "\x00")
	}
	return branchbind.CheckCommit(p.decision(), names)
}

// branch adds or removes a child working copy. Both need the claim of the parent.
func (rt Runtime) branch(args []string, pol policy, out io.Writer) error {
	if len(args) == 0 || args[0] != "add" && args[0] != "remove" {
		return errors.New("branch の操作は add または remove です。")
	}
	f := flag.NewFlagSet("branch", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	where := f.String("project", ".", "")
	id := f.String("case", "", "")
	token := f.String("token-file", os.Getenv("AI_ORG_TOKEN_FILE"), "")
	var topic, path string
	if args[0] == "add" {
		f.StringVar(&topic, "topic", "", "")
		f.StringVar(&path, "path", "", "")
	}
	if f.Parse(args[1:]) != nil || f.NArg() != 0 {
		return errors.New("引数を確認してください。")
	}
	dir, e := resolve(*where)
	if e != nil {
		return e
	}
	p, e := binding(dir, pol)
	if e != nil {
		return e
	}
	facts, e := gitFacts(dir)
	if e != nil {
		return e
	}
	if p.Case == "" || p.Parent != "" || !strings.EqualFold(facts.Path, dir) || !strings.EqualFold(facts.GitDir, facts.Common) {
		return errors.New("登録済みの元の作業コピーのルートを指定してください。")
	}
	return rt.withSession(p, pol, *token, func(s *casestore.Store, m *editing.Manager, t string) error {
		return m.WithWrite(t, func() error {
			list, e := readBranches(s)
			if e != nil {
				return e
			}
			if args[0] == "remove" {
				return idleCase(p, pol, *id, func() error { return removeBranch(dir, *id, s, list, pol, out) })
			}
			r := branchbind.Record{Parent: p.Case, Case: *id, Common: facts.Common}
			if r.Branch, e = branchbind.BranchName(*id, topic); e != nil {
				return e
			}
			if !filepath.IsAbs(path) {
				return errors.New("作業コピーの絶対パスが必要です。")
			}
			if r.Path, e = resolve(path); e != nil {
				return e
			}
			return idleCase(p, pol, *id, func() error { return addBranch(dir, r, s, list, pol, out) })
		})
	})
}

func addBranch(dir string, r branchbind.Record, s *casestore.Store, list []branchbind.Record, pol policy, out io.Writer) error {
	if rel, e := filepath.Rel(dir, r.Path); e == nil && filepath.IsLocal(rel) {
		return errors.New("元の作業コピーの外を指定してください。")
	}
	if _, e := os.Lstat(r.Path); !os.IsNotExist(e) {
		return errors.New("作業コピーの場所が既にあります。")
	}
	// The record comes first: a record without a working copy allows nothing.
	if e := writeBranches(s, append(slices.Clone(list), r)); e != nil {
		return e
	}
	if _, e := git(dir, "worktree", "add", "-b", strings.TrimPrefix(r.Branch, "refs/heads/"), r.Path, "HEAD"); e != nil {
		if _, left := os.Lstat(r.Path); !os.IsNotExist(left) {
			// A hook can fail after the copy exists. Without its record it would belong to the parent.
			return errors.Join(errors.New("作業コピーの作成が途中で失敗しました。登録を残したので、branch remove で戻してください。"), e)
		}
		return errors.Join(errors.New("作業コピーを作れませんでした。"), e, writeBranches(s, list))
	}
	got, e := binding(r.Path, pol)
	if e != nil || got.Case != r.Case || got.Parent != r.Parent {
		return errors.Join(errors.New("作成した作業コピーを確認できません。branch remove で戻してください。"), e)
	}
	_, e = fmt.Fprintln(out, "作業コピーを登録しました：", r.Path)
	return e
}

// removeBranch keeps the branch and its commits. It refuses a copy that holds
// anything else, and a copy that Git knows but that is not in its place.
func removeBranch(dir, id string, s *casestore.Store, list []branchbind.Record, pol policy, out io.Writer) error {
	i := slices.IndexFunc(list, func(r branchbind.Record) bool { return r.Case == id })
	if i < 0 {
		return errors.New("登録のない案件です。")
	}
	path := list[i].Path
	known, e := listed(dir, list[i])
	if e != nil {
		return e
	}
	if known {
		if _, e = os.Lstat(path); e != nil {
			return errors.New("作業コピーが登録の場所にありません。移動や未接続のドライブを確かめ、不要と確かめたら git worktree remove <場所> の後にやり直してください。")
		}
		// The right branch: commits on a detached HEAD would be lost.
		if got, e := binding(path, pol); e != nil || got.Case != id || got.Parent == "" {
			return errors.Join(errors.New("作業コピーの状態を確認できません。"), e)
		}
		if left, e := git(path, "status", "--porcelain", "--untracked-files=all", "--ignored"); e != nil || left != "" {
			return errors.New("未コミットのファイルか、無視の対象のファイルが残っています。移すか消してからやり直してください。")
		}
		if _, e = git(dir, "worktree", "remove", path); e != nil {
			return errors.New("作業コピーを外せません。使用中のプログラムを閉じてやり直してください。")
		}
	} else if _, e = os.Lstat(filepath.Join(path, ".git")); !os.IsNotExist(e) {
		return errors.New("作業コピーの場所に別のリポジトリがあります。")
	}
	if e := writeBranches(s, slices.Delete(slices.Clone(list), i, i+1)); e != nil {
		return e
	}
	_, e = fmt.Fprintln(out, "作業コピーの登録を外しました。ブランチは残しています。")
	return e
}

// listed tells whether Git still knows a working copy at the path or with the
// branch of the record. git worktree move changes only the path.
func listed(dir string, r branchbind.Record) (bool, error) {
	s, e := gitRaw(dir, "worktree", "list", "--porcelain", "-z")
	if e != nil {
		return false, e
	}
	for _, line := range strings.Split(s, "\x00") {
		v, ok := strings.CutPrefix(line, "worktree ")
		if line == "branch "+r.Branch || ok && strings.EqualFold(filepath.Clean(filepath.FromSlash(v)), filepath.Clean(r.Path)) {
			return true, nil
		}
	}
	return false, nil
}

// idleCase runs fn while nobody holds the existing case, and nobody can take it.
func idleCase(p project, pol policy, id string, fn func() error) error {
	p.Case = id
	root, e := dataFor(p, pol)
	if e != nil {
		return e
	}
	s, e := casestore.Open(filepath.Join(root, "cases"), id)
	if e != nil {
		return e
	}
	defer s.Close()
	return editing.New(s).WithIdle(func(string) error { return fn() })
}
