package branchbind

import (
	"slices"
	"strings"
	"testing"
)

const (
	parent = "case-00000000000000000000000000000000"
	child  = "case-abcdef12111111111111111111111111"
	other  = "case-abcdef12222222222222222222222222"
	branch = "refs/heads/case/abcdef12-a"
	common = "C:/main/.git"
)

func sample() Record { return Record{parent, child, branch, "C:/a", common} }

func TestBranchName(t *testing.T) {
	for _, tt := range []struct {
		id, topic string
		ok        bool
	}{
		{child, "a", true}, {child, "0--9", true}, {child, strings.Repeat("x", 40), true},
		{child, strings.Repeat("x", 41), false}, {child, "", false}, {child, "-a", false},
		{child, "a-", false}, {child, "A", false}, {child, "a/b", false}, {child, "題", false},
		{child[:36], "a", false}, {child + "0", "a", false}, {strings.ToUpper(child), "a", false}, {"", "a", false},
	} {
		got, err := BranchName(tt.id, tt.topic)
		want := ""
		if tt.ok {
			want = "refs/heads/case/abcdef12-" + tt.topic
		}
		if got != want || (err == nil) != tt.ok {
			t.Errorf("%q %q: %q %v", tt.id, tt.topic, got, err)
		}
	}
}

func TestValidate(t *testing.T) {
	a := sample()
	b := Record{parent, other, branch + "b", "C:/ab", "c:\\MAIN\\.git\\"}
	if Validate(nil) != nil {
		t.Fatal("empty")
	}
	for _, tt := range []struct {
		r  Record
		ok bool
	}{
		{b, true},
		{Record{parent, other, branch, b.Path, "D:/git"}, true},
		{Record{parent, other, branch, b.Path, b.Common}, false},
		{Record{parent, child, b.Branch, b.Path, "D:/git"}, false},
		{Record{parent, other, b.Branch, "c:\\A\\", "D:/git"}, false},
		{Record{parent, other, b.Branch, "C:/a/src", "D:/git"}, false},
		{Record{child, other, b.Branch, b.Path, b.Common}, false},
		{Record{other, other, b.Branch, b.Path, "D:/git"}, false},
		{Record{"bad", other, b.Branch, b.Path, "D:/git"}, false},
		{Record{parent, other, "refs/heads/case/00000000-x", b.Path, b.Common}, false},
		{Record{parent, other, b.Branch, "C:/main", common}, false},
		{Record{parent, other, b.Branch, common, common}, false},
		{Record{parent, other, b.Branch, common + "/x", common}, false},
		{Record{parent, other, b.Branch, b.Path, "git"}, false},
	} {
		for _, rs := range [][]Record{{a, tt.r}, {tt.r, a}} {
			before := slices.Clone(rs)
			if err := Validate(rs); (err == nil) != tt.ok || !slices.Equal(rs, before) {
				t.Errorf("%+v: %v", tt.r, err)
			}
		}
	}
}

func TestResolve(t *testing.T) {
	a := sample()
	b := Record{parent, other, branch + "b", "C:/ab", common}
	p := Decision{Case: parent}
	c := Decision{child, true, branch}
	zero := Decision{}
	git := "c:\\MAIN\\.Git\\WORKTREES\\a\\"
	for _, tt := range []struct {
		name, path, dir, shared, head string
		want                          Decision
		fail                          bool
	}{
		{"main", "C:/main", common, common, "refs/heads/main", p, false},
		{"child", "c:\\A\\", git, common, branch, c, false},
		{"prefix", "C:/ab", git, common, b.Branch, Decision{other, true, b.Branch}, false},
		{"detached", a.Path, git, common, "", zero, true},
		{"switched", a.Path, git, common, "refs/heads/x", zero, true},
		{"main branch", a.Path, git, common, "refs/heads/main", zero, true},
		{"case", a.Path, git, common, strings.ToUpper(branch), zero, true},
		{"main dir", a.Path, common, common, branch, zero, true},
		{"nested dir", a.Path, git + "x", common, branch, zero, true},
		{"missing name", a.Path, common + "/worktrees", common, branch, zero, true},
		{"foreign dir", a.Path, "C:/git/worktrees/a", common, branch, zero, true},
		{"wrong folder", a.Path, common + "/other/a", common, branch, zero, true},
		{"foreign common", a.Path, "D:/git", "D:/git", branch, zero, true},
		{"other child", a.Path, git, common, b.Branch, zero, true},
		{"borrowed", "C:/x", common, common, strings.ToUpper(branch), zero, true},
		{"other repo", "D:/x", "D:/git", "D:/git", branch, p, false},
		{"longer", "C:/x", git, common, branch + "bc", p, false},
		{"inside", "C:/a/x", common, common, "", zero, true},
		{"outside", "C:/", git, common, "", zero, true},
		{"main outside", "C:/", common, common, "", p, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := Facts{tt.path, tt.dir, tt.shared, tt.head, parent, parent, parent}
			for _, rs := range [][]Record{{a, b}, {b, a}} {
				before := slices.Clone(rs)
				got, err := Resolve(f, rs)
				if got != tt.want || (err != nil) != tt.fail || !slices.Equal(rs, before) {
					t.Fatalf("%+v %v", got, err)
				}
			}
		})
	}
}

func TestBase(t *testing.T) {
	for _, tt := range []struct {
		cfg, work, committed, want string
		fail                       bool
	}{
		{"", "", "", "", false}, {parent, "", "", parent, false}, {"", parent, "", parent, false}, {"", "", parent, parent, false},
		{other, parent, parent, "", true}, {parent, other, parent, "", true}, {parent, parent, other, "", true},
		{"", parent, other, "", true}, {"bad", "", "", "", true}, {other, other, other, other, false},
	} {
		f := Facts{"C:/main", common, common, "", tt.cfg, tt.work, tt.committed}
		got, err := Resolve(f, nil)
		if got != (Decision{Case: tt.want}) || (err != nil) != tt.fail {
			t.Errorf("%+v: %+v %v", tt, got, err)
		}
		f.Path, f.GitDir, f.Head = sample().Path, common+"/worktrees/a", branch
		got, err = Resolve(f, []Record{sample()})
		if (err == nil) != (tt.want == parent) || err != nil && got != (Decision{}) {
			t.Errorf("%+v: %+v %v", tt, got, err)
		}
	}
}

func TestInvalidPaths(t *testing.T) {
	for _, s := range []string{"", "a", "C:a", "1:/a", "//host/share", "\\\\?\\C:\\a", "C:/../a", "C:/./a", "C:/a:b", "C:/a /b", "C:/a.", "C:/\x00", "C:/a\x7f"} {
		for _, f := range []Facts{{Path: s, GitDir: common, Common: common}, {Path: "C:/main", GitDir: s, Common: common}, {Path: "C:/main", GitDir: common, Common: s}} {
			if d, err := Resolve(f, nil); err == nil || d != (Decision{}) {
				t.Errorf("%q: %+v %v", s, d, err)
			}
		}
	}
}

func TestRequire(t *testing.T) {
	c, p := Decision{child, true, branch}, Decision{Case: parent}
	for _, tt := range []struct {
		d              Decision
		op, base, want string
	}{
		{c, "write", parent, child}, {c, "commit", parent, child}, {c, "push", parent, parent},
		{c, "merge-main", parent, parent}, {c, "register", parent, parent}, {p, "write", parent, parent},
		{p, "push", parent, parent}, {p, "push", other, ""}, {c, "write", child, ""}, {c, "delete", parent, ""},
		{c, "write", "bad", ""}, {Decision{Child: true}, "push", parent, ""}, {Decision{}, "commit", "", ""},
	} {
		got, err := Require(tt.d, tt.op, tt.base)
		if got != tt.want || (err != nil) != (tt.want == "") {
			t.Errorf("%+v: %q %v", tt, got, err)
		}
	}
}

func TestPathsAndCommit(t *testing.T) {
	for _, tt := range []struct {
		paths             []string
		parentOK, childOK bool
	}{
		{[]string{"src/a", "dir\\STATUS.md", "src/.git/config", ".gitignore"}, true, true},
		{[]string{".GIT", ".git\\config", ".git/hooks/x", ".ai-org.json", "AGENTS.MD", "Claude.md", "status.md"}, true, false},
		{[]string{"", "/x", "\\x", "C:/x", "../x", "x\\..\\y", "a:b", "a\n", "a./b", "a ", "."}, false, false},
	} {
		for _, isChild := range []bool{true, false} {
			d := Decision{Child: isChild}
			ok := tt.parentOK
			if isChild {
				ok = tt.childOK
			}
			if CheckCommit(d, nil) != nil {
				t.Fatal("empty")
			}
			for _, s := range tt.paths {
				files := []string{"ok", s, "end"}
				before := slices.Clone(files)
				if (CheckPath(d, s) == nil) != ok || (CheckCommit(d, files) == nil) != ok || !slices.Equal(files, before) {
					t.Errorf("%q child=%v", s, isChild)
				}
			}
		}
	}
}

func FuzzResolve(f *testing.F) {
	f.Add("C:/a", common+"/worktrees/a", common, branch, parent, parent, parent, "C:/a")
	f.Add("C:/a", common, common, "", parent, "", "", "C:/a")
	f.Add("C:/main", common, common, "", "", "", "", "")
	f.Fuzz(func(t *testing.T, path, dir, shared, head, cfg, work, committed, registered string) {
		r := sample()
		r.Path = registered
		d, err := Resolve(Facts{path, dir, shared, head, cfg, work, committed}, []Record{r})
		if err != nil && d != (Decision{}) {
			t.Fatalf("%+v %v", d, err)
		}
	})
}
