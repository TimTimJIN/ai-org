package branchbind

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Record struct {
	Parent, Case, Branch, Path, Common string
}

type Facts struct {
	Path, GitDir, Common, Head  string
	Configured, Work, Committed string
}

type Decision struct {
	Case   string
	Child  bool
	Branch string
}

var (
	idPattern    = regexp.MustCompile("^case-[0-9a-f]{32}$")
	topicPattern = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$")
	errCase      = errors.New("案件IDが不正です")
	errPath      = errors.New("パスが不正です")
)

func BranchName(caseID, topic string) (string, error) {
	if !idPattern.MatchString(caseID) {
		return "", errCase
	}
	if !topicPattern.MatchString(topic) {
		return "", errors.New("ブランチの題が不正です")
	}
	return "refs/heads/case/" + caseID[5:13] + "-" + topic, nil
}

type pathParts []string

func separator(c rune) bool { return c == '/' || c == '\\' }

// Keep the drive as the first component, even for a drive root.
func parsePath(s string, absolute bool) (pathParts, error) {
	var parts pathParts
	if absolute {
		if len(s) < 3 || !isDrive(s[0]) || s[1] != ':' || !separator(rune(s[2])) {
			return nil, errPath
		}
		parts = append(parts, s[:2])
		s = s[2:]
	} else if s == "" || separator(rune(s[0])) {
		return nil, errPath
	}
	if !utf8.ValidString(s) || strings.Contains(s, ":") || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return nil, errPath
	}
	for _, p := range strings.FieldsFunc(s, separator) {
		if strings.HasSuffix(p, ".") || strings.HasSuffix(p, " ") {
			return nil, errPath
		}
		parts = append(parts, p)
	}
	return parts, nil
}

func isDrive(c byte) bool { return 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' }

func (p pathParts) within(root pathParts) bool {
	if len(p) < len(root) {
		return false
	}
	for i, v := range root {
		if !strings.EqualFold(p[i], v) {
			return false
		}
	}
	return true
}

func (p pathParts) same(q pathParts) bool { return len(p) == len(q) && p.within(q) }

type binding struct {
	Record
	root, common pathParts
}

func Validate(records []Record) error {
	_, err := validate(records)
	return err
}

func validate(records []Record) ([]binding, error) {
	all := make([]binding, 0, len(records))
	for _, r := range records {
		root, e1 := parsePath(r.Path, true)
		common, e2 := parsePath(r.Common, true)
		_, topic, _ := strings.Cut(r.Branch, "-")
		name, e3 := BranchName(r.Case, topic)
		if e1 != nil || e2 != nil || e3 != nil || name != r.Branch || !idPattern.MatchString(r.Parent) || r.Case == r.Parent || root.within(common) || common.within(root) {
			return nil, errors.New("登録内容が不正です")
		}
		all = append(all, binding{r, root, common})
	}
	for i, a := range all {
		for _, b := range all[:i] {
			if a.Case == b.Case || a.root.within(b.root) || b.root.within(a.root) ||
				(a.common.same(b.common) && (a.Parent != b.Parent || strings.EqualFold(a.Branch, b.Branch))) {
				return nil, errors.New("登録が競合しています")
			}
		}
	}
	return all, nil
}

func Resolve(f Facts, records []Record) (Decision, error) {
	all, err := validate(records)
	if err != nil {
		return Decision{}, err
	}
	root, e1 := parsePath(f.Path, true)
	git, e2 := parsePath(f.GitDir, true)
	common, e3 := parsePath(f.Common, true)
	if e1 != nil || e2 != nil || e3 != nil {
		return Decision{}, errPath
	}
	base := ""
	for _, id := range []string{f.Configured, f.Work, f.Committed} {
		if id == "" {
			continue
		}
		if !idPattern.MatchString(id) {
			return Decision{}, errCase
		}
		if base != "" && base != id {
			return Decision{}, errors.New("案件が一致しません")
		}
		base = id
	}
	for _, r := range all {
		if !common.same(r.common) || !root.same(r.root) {
			continue
		}
		if len(git) != len(common)+2 || !git.within(common) || !strings.EqualFold(git[len(common)], "worktrees") {
			return Decision{}, errors.New("子の管理フォルダーが不正です")
		}
		if f.Head != r.Branch {
			return Decision{}, errors.New("子のブランチが一致しません")
		}
		if base != r.Parent {
			return Decision{}, errors.New("親案件が一致しません")
		}
		return Decision{Case: r.Case, Child: true, Branch: r.Branch}, nil
	}
	main := git.same(common)
	for _, r := range all {
		if common.same(r.common) && strings.EqualFold(f.Head, r.Branch) ||
			root.within(r.root) || !main && r.root.within(root) {
			return Decision{}, errors.New("子の作業コピーと競合しています")
		}
	}
	return Decision{Case: base}, nil
}

func Require(d Decision, op, parent string) (string, error) {
	if !idPattern.MatchString(d.Case) || !idPattern.MatchString(parent) {
		return "", errCase
	}
	if d.Child == (d.Case == parent) {
		return "", errors.New("親子の関係が不正です")
	}
	switch op {
	case "write", "commit":
		return d.Case, nil
	case "push", "merge-main", "register":
		return parent, nil
	default:
		return "", errors.New("操作が不明です")
	}
}

func CheckPath(d Decision, rel string) error {
	parts, err := parsePath(rel, false)
	if err != nil || !d.Child {
		return err
	}
	for _, name := range []string{".git", ".ai-org.json", "AGENTS.md", "CLAUDE.md", "STATUS.md"} {
		if (name == ".git" || len(parts) == 1) && strings.EqualFold(parts[0], name) {
			return errors.New("子は管理ファイルを変更できません")
		}
	}
	return nil
}

func CheckCommit(d Decision, changed []string) error {
	for _, rel := range changed {
		if err := CheckPath(d, rel); err != nil {
			return err
		}
	}
	return nil
}
