package dev

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"bufio"

	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"
)

func (rt Runtime) Run(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("dev の操作が必要です。")
	}
	pol, e := loadPolicy()
	if e != nil {
		return e
	}
	switch args[0] {
	case "git-guard":
		if len(args) != 2 || args[1] != "commit" && args[1] != "push" {
			return errors.New("commit または push が必要です。")
		}
		return rt.gitGuard(".", args[1], pol)
	case "claude-guard":
		return rt.claudeGuard(in, pol)
	case "branch":
		return rt.branch(args[1:], pol, out)
	case "register", "finish":
	default:
		return errors.New("dev の操作が不正です。")
	}
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	f.SetOutput(io.Discard)
	path := f.String("project", ".", "")
	token := f.String("token-file", os.Getenv("AI_ORG_TOKEN_FILE"), "")
	var p project
	var check string
	var unchanged, caseUnchanged, turn bool
	if args[0] == "register" {
		f.StringVar(&p.Case, "case", "", "")
		f.StringVar(&check, "check-json", "[]", "")
		f.Func("status-file", "", func(s string) error {
			if !filepath.IsLocal(s) {
				return errors.New("STATUS の相対パスを指定してください。")
			}
			p.Status = append(p.Status, s)
			return nil
		})
	} else {
		f.BoolVar(&unchanged, "status-unchanged", false, "")
		f.BoolVar(&caseUnchanged, "case-status-unchanged", false, "")
		f.BoolVar(&turn, "turn-done", false, "")
	}
	if f.Parse(args[1:]) != nil || f.NArg() != 0 {
		return errors.New("引数を確認してください。")
	}
	dir, e := resolve(*path)
	if e != nil {
		return e
	}
	top, e := git(dir, "rev-parse", "--show-toplevel")
	if e != nil {
		return e
	}
	root, e := resolve(top)
	if e != nil || !strings.EqualFold(root, dir) {
		return errors.New("リポジトリのルートを指定してください。")
	}
	prior, e := binding(dir, pol)
	if e != nil {
		return e
	}
	if args[0] == "register" {
		if prior.Case != "" {
			return errors.New("登録済みの案件を変更できません。")
		}
		if !casePattern.MatchString(p.Case) || json.Unmarshal([]byte(check), &p.Check) != nil || p.Check == nil {
			return errors.New("案件IDまたは検証コマンドが不正です。")
		}
		p.Data, e = dataFor(p, pol)
		if e != nil {
			return e
		}
		if p.Status == nil {
			p.Status = []string{}
		}
		return rt.withSession(p, pol, *token, func(_ *casestore.Store, m *editing.Manager, t string) error {
			return m.WithWrite(t, func() error { return register(dir, p) })
		})
	}
	p, e = worktree(dir)
	if e != nil {
		return e
	}
	base := prior.Case
	if prior.Parent != "" {
		base = prior.Parent
	}
	if p.Case == "" || p.Case != base {
		return errors.New("案件が未登録です。")
	}
	if len(p.Check) == 0 || p.Check[0] == "" {
		return errors.New("検証コマンドが未設定です。")
	}
	return rt.withSession(prior, pol, *token, func(s *casestore.Store, m *editing.Manager, t string) error {
		if e := m.WithWrite(t, func() error { return nil }); e != nil {
			return e
		}
		if e := settled(dir); e != nil {
			return e
		}
		before, err := git(dir, "rev-parse", "--verify", "HEAD")
		if err != nil {
			return errors.New("検証対象のコミットを確認できません。")
		}
		if dirty, err := git(dir, "status", "--porcelain", "--untracked-files=all"); err != nil || dirty != "" {
			return errors.New("検証開始前に未コミットの変更を確認してください。")
		}
		if e := runCheck(dir, p.Check, out, 30*time.Minute); e != nil {
			return fmt.Errorf("検証に失敗しました。編集権を保持します：%w", e)
		}
		after, err := git(dir, "rev-parse", "--verify", "HEAD")
		if err != nil || before != after {
			return errors.New("検証中にコミットが変わりました。")
		}
		latest, e := binding(dir, pol)
		if e != nil || !reflect.DeepEqual(prior, latest) {
			return errors.New("検証中に案件設定が変わりました。")
		}
		if !unchanged && prior.Parent == "" { // The parent keeps the STATUS of the repository.
			for _, name := range p.Status {
				if !dated(dir, name) {
					return fmt.Errorf("%s の更新日を確認してください。", name)
				}
			}
		}
		dirty, e := git(dir, "status", "--porcelain", "--untracked-files=all")
		if e != nil {
			return e
		}
		if dirty != "" {
			return errors.New("未コミットの変更があります。")
		}
		if e := settled(dir); e != nil {
			return e
		}
		if rt.ReadToken(*token) != t {
			return errors.New("検証中にトークンが変わりました。")
		}
		return rt.Finish(s, m, *token, t, caseUnchanged, turn, out)
	})
}

func register(dir string, p project) error {
	b, e := json.MarshalIndent(p, "", "  ")
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".ai-org-config-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(append(b, '\n')); e == nil {
		e = f.Sync()
	}
	if err := f.Close(); e == nil {
		e = err
	}
	if e != nil {
		return e
	}
	if e = os.Link(f.Name(), filepath.Join(dir, configName)); e != nil {
		return e
	}
	for _, pair := range [][2]string{{"ai-org.case", p.Case}, {"ai-org.data", p.Data}} {
		if _, e = git(dir, "config", "--local", pair[0], pair[1]); e != nil {
			return fmt.Errorf("設定ファイル作成後の git 登録が失敗しました：%w", e)
		}
	}
	return nil
}

func dated(root, name string) bool {
	if !filepath.IsLocal(name) {
		return false
	}
	r, e := os.OpenRoot(root)
	if e != nil {
		return false
	}
	defer r.Close()
	f, e := r.Open(name)
	if e != nil {
		return false
	}
	defer f.Close()
	pattern := regexp.MustCompile(`^更新[：:]\s*` + time.Now().Format("2006-01-02"))
	lines := bufio.NewScanner(f)
	for i := 0; i < 10 && lines.Scan(); i++ {
		if pattern.MatchString(lines.Text()) {
			return true
		}
	}
	return false
}
