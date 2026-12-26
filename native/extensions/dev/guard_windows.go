package dev

import (
	"ai-org/native/extensions/dev/branchbind"
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

type Runtime struct {
	ReadToken func(string) string
	Finish    func(*casestore.Store, *editing.Manager, string, string, bool, bool, io.Writer) error
}

func (rt Runtime) withSession(p project, pol policy, path string, fn func(*casestore.Store, *editing.Manager, string) error) error {
	root, e := dataFor(p, pol)
	if e != nil {
		return e
	}
	token := rt.ReadToken(path)
	if token == "" {
		return errors.New("この会話のトークンを確認できません。")
	}
	s, e := casestore.Open(filepath.Join(root, "cases"), p.Case)
	if e != nil {
		return e
	}
	defer s.Close()
	return fn(s, editing.New(s), token)
}
func (rt Runtime) guard(p project, pol policy, path string) error {
	return rt.withSession(p, pol, path, func(_ *casestore.Store, m *editing.Manager, t string) error {
		return m.WithWrite(t, func() error { return nil })
	})
}
func (rt Runtime) gitGuard(dir, op string, pol policy) error {
	top, e := git(dir, "rev-parse", "--show-toplevel")
	if e != nil {
		return e
	}
	root, e := resolve(top)
	if e != nil {
		return e
	}
	p, e := binding(root, pol)
	if e != nil {
		return e
	}
	if p.Case == "" {
		return pol.unregistered(root)
	}
	if op == "commit" {
		if e = p.checkStaged(root); e != nil {
			return e
		}
	}
	if p, e = p.forOperation(op); e != nil {
		return e
	}
	if e = rt.guard(p, pol, os.Getenv("AI_ORG_TOKEN_FILE")); e != nil {
		owner, _ := holder(p, pol)
		if owner == "" {
			owner = "なし"
		}
		return fmt.Errorf("%w（現在の保持者：%s）AI_ORG_TOKEN_FILE に、ai-org start で表示されたトークンファイルを、git と同じコマンドの中で設定してください。", e, owner)
	}
	return nil
}

type input struct {
	Session string `json:"session_id"`
	Sub     string `json:"agent_id"`
	CWD     string `json:"cwd"`
	Tool    struct {
		File     string `json:"file_path"`
		Notebook string `json:"notebook_path"`
		Content  string `json:"content"`
	} `json:"tool_input"`
}

var sessionName = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

func targetBinding(target, content string, pol policy) (project, error) {
	var repo, config string
	for dir := filepath.Dir(target); ; dir = filepath.Dir(dir) {
		name := strings.ToLower(filepath.Base(dir))
		if casePattern.MatchString(name) && strings.EqualFold(filepath.Base(filepath.Dir(dir)), "cases") {
			rel, e := filepath.Rel(dir, target)
			if e != nil {
				return project{}, e
			}
			first := strings.TrimRight(strings.ToLower(strings.Split(rel, string(filepath.Separator))[0]), " .")
			if first == ".editing" || first == "roles.json" || first == branchFile {
				return project{}, errors.New("ROLES.json・branches.json・.editing は AI が直接編集しません。")
			}
			return project{Case: name, Data: filepath.Dir(filepath.Dir(dir))}, nil
		}
		for _, entry := range []string{".git", configName} {
			_, e := os.Lstat(filepath.Join(dir, entry))
			if os.IsNotExist(e) {
				continue
			}
			if e != nil {
				return project{}, e
			}
			if entry == ".git" && repo == "" {
				repo = dir
			}
			if entry == configName && config == "" {
				config = dir
			}
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	var p project
	var e error
	if repo != "" {
		p, e = binding(repo, pol)
		if e == nil && p.Parent != "" {
			rel, err := filepath.Rel(repo, target)
			if err != nil {
				return project{}, err
			}
			e = branchbind.CheckPath(p.decision(), rel)
		}
	} else if config != "" {
		p, e = worktree(config)
	}
	if e == nil && p.Case == "" && strings.EqualFold(filepath.Base(target), configName) {
		return decode([]byte(content))
	}
	return p, e
}
func (rt Runtime) claudeGuard(in io.Reader, pol policy) error {
	var v *input
	b, e := io.ReadAll(io.LimitReader(in, 8<<20+1))
	if e != nil || len(b) > 8<<20 || !utf8.Valid(b) || json.Unmarshal(b, &v) != nil || v == nil {
		return errors.New("編集前の入力が不正です。")
	}
	path := v.Tool.File
	if path == "" {
		path = v.Tool.Notebook
	}
	if path == "" {
		return nil
	}
	if !filepath.IsAbs(path) && v.CWD != "" {
		path = filepath.Join(v.CWD, path)
	}
	target, e := resolve(path)
	if e != nil {
		return e
	}
	p, e := targetBinding(target, v.Tool.Content, pol)
	if e != nil {
		return e
	}
	if p.Case == "" {
		return pol.unregistered(target)
	}
	if v.Sub != "" || !sessionName.MatchString(v.Session) {
		return errors.New("この会話に編集権がありません。")
	}
	return rt.sessionGuard(p, pol, v.Session)
}

// sessionGuard looks for the claim of this conversation. Some versions of the
// app name the scratchpad after something other than the session, so any other
// folder counts only when its token holds the claim and the holder is named
// after this session.
func (rt Runtime) sessionGuard(p project, pol policy, session string) error {
	owner, e := holder(p, pol)
	if e != nil {
		return e
	}
	reason := errors.New("会話用のトークンファイルが見つかりません。")
	named := len(session) >= 8 && slices.Contains(strings.Fields(owner), session[:8])
	files, e := filepath.Glob(filepath.Join(globEscape(os.TempDir()), "claude", "*", "*", "scratchpad", "ai-org-"+p.Case+".token"))
	if e != nil {
		return e
	}
	for _, path := range files {
		own := filepath.Base(filepath.Dir(filepath.Dir(path))) == session
		if !own && !named {
			continue
		}
		if e := rt.guard(p, pol, path); e == nil {
			return nil
		} else if own {
			reason = e
		}
	}
	if owner == "" {
		owner = "なし"
	}
	return fmt.Errorf("編集を止めました：%w（現在の保持者：%s）先に ai-org start を、--token-file に会話用の一時フォルダーの ai-org-%s.token を指定し、担当名に会話IDの先頭8桁を入れて実行してください。", reason, owner, p.Case)
}

// globEscape keeps a folder name with brackets from being read as a pattern.
func globEscape(path string) string { return strings.ReplaceAll(path, "[", "[[]") }

func holder(p project, pol policy) (string, error) {
	root, e := dataFor(p, pol)
	if e != nil {
		return "", e
	}
	s, e := casestore.Open(filepath.Join(root, "cases"), p.Case)
	if e != nil {
		return "", e
	}
	defer s.Close()
	status, e := editing.New(s).Observe()
	if e != nil || status.Owner == nil {
		return "", e
	}
	return *status.Owner, nil
}
