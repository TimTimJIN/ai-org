package dev

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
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
func (rt Runtime) gitGuard(dir string, pol policy) error {
	top, e := git(dir, "rev-parse", "--show-toplevel")
	if e != nil {
		return e
	}
	root, e := resolve(top)
	if e != nil {
		return e
	}
	p, e := binding(root)
	if e != nil {
		return e
	}
	if p.Case == "" {
		return pol.unregistered(root)
	}
	return rt.guard(p, pol, os.Getenv("AI_ORG_TOKEN_FILE"))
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

func targetBinding(target, content string) (project, error) {
	var repo, config string
	for dir := filepath.Dir(target); ; dir = filepath.Dir(dir) {
		name := strings.ToLower(filepath.Base(dir))
		if casePattern.MatchString(name) && strings.EqualFold(filepath.Base(filepath.Dir(dir)), "cases") {
			rel, e := filepath.Rel(dir, target)
			if e != nil {
				return project{}, e
			}
			first := strings.TrimRight(strings.ToLower(strings.Split(rel, string(filepath.Separator))[0]), " .")
			if first == ".editing" || first == "roles.json" {
				return project{}, errors.New("ROLES.json と .editing は AI が編集しません。")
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
		p, e = binding(repo)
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
	p, e := targetBinding(target, v.Tool.Content)
	if e != nil {
		return e
	}
	if p.Case == "" {
		return pol.unregistered(target)
	}
	if v.Sub != "" || !sessionName.MatchString(v.Session) {
		return errors.New("この会話に編集権がありません。")
	}
	dirs, e := os.ReadDir(filepath.Join(os.TempDir(), "claude"))
	if e != nil {
		return e
	}
	for _, folder := range dirs {
		if !folder.IsDir() {
			continue
		}
		path := filepath.Join(os.TempDir(), "claude", folder.Name(), v.Session, "scratchpad", "ai-org-"+p.Case+".token")
		if _, e := os.Lstat(path); e == nil {
			return rt.guard(p, pol, path)
		}
	}
	return errors.New("会話用のトークンファイルが見つかりません。")
}
