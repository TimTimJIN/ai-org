package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func body(name string, branches int) string {
	return "func " + name + "(){" + strings.Repeat("if true{};", branches-1) + "}\n"
}

// tree writes a module tree and returns its folder.
func tree(t *testing.T, policy string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files["cmd/complexity/functions.json"] = policy
	for name, text := range files {
		if text == "" {
			continue
		}
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(name, ".go") {
			text = "package p\n" + text
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func capOf(name string, v int) string {
	return fmt.Sprintf(`{"Caps":[{"Key":{"Package":"p","Name":%q},"Value":%d}]}`, name, v)
}

func exception(expires string) string {
	return `{"Exceptions":[{"Key":{"Package":"p","Name":"F"},"Value":35,"Reason":"理由","Approved":"2026-01-01","Expires":"` + expires + `"}]}`
}

func TestFunctions(t *testing.T) {
	const none = "{}"
	same := func(text string) [2]map[string]string {
		return [2]map[string]string{{"p/a.go": text}, {"p/a.go": text}}
	}
	for _, tc := range []struct {
		name     string
		now, old string
		files    [2]map[string]string
		want     string
	}{
		{"上限内", capOf("F", 35), capOf("F", 35), same(body("F", 35)), ""},
		{"最初の一覧", capOf("F", 35), "", same(body("F", 35)), "cap-new"},
		{"改名", capOf("F", 35), capOf("F", 35), [2]map[string]string{{"p/a.go": body("G", 35)}, {"p/a.go": body("F", 35)}}, "ledger-missing over"},
		{"期限の当日", exception("2026-03-31"), none, same(body("F", 35)), ""},
		{"例外延長", exception("2026-03-31"), exception("2026-03-30"), same(body("F", 35)), "exception-renewal over"},
		{"期限切れ", exception("2026-03-30"), none, same(body("F", 35)), "exception-expired over"},
		{"相殺", none, none, [2]map[string]string{{"p/a.go": body("F", 22) + body("G", 23)}, {"p/a.go": body("F", 23) + body("G", 22)}}, "ledger-missing"},
		{"同名", capOf("F", 35), capOf("F", 35), [2]map[string]string{
			{"p/a_linux.go": body("F", 35), "p/a_windows.go": body("F", 35)},
			{"p/a_linux.go": body("F", 35), "p/a_windows.go": body("F", 35)}}, "over"},
		{"パッケージ", none, none, [2]map[string]string{{"p/a.go": body("F", 2), "q/a.go": body("F", 1)}, {"p/a.go": body("F", 2)}}, "ledger-missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := functions(tree(t, tc.now, tc.files[0]), tree(t, tc.old, tc.files[1]), "2026-03-31")
			if err != nil {
				t.Fatal(err)
			}
			var rules []string
			for _, v := range out.Violations {
				rules = append(rules, v.Rule)
			}
			slices.Sort(rules)
			if got := strings.Join(rules, " "); got != tc.want || !out.AdvisoryOnly || out.ViolationCount != len(rules) || out.BasePolicy != (tc.old != "") {
				t.Fatalf("%q、期待 %q: %+v", got, tc.want, out)
			}
		})
	}
}

func TestFunctionsRejectsInput(t *testing.T) {
	good := tree(t, "{}", map[string]string{"p/a.go": body("F", 1)})
	for name, dir := range map[string]string{
		"一覧なし":   tree(t, "", map[string]string{"p/a.go": body("F", 1)}),
		"知らない項目": tree(t, `{"Capz":[]}`, map[string]string{"p/a.go": body("F", 1)}),
		"余分な内容":  tree(t, `{} {}`, map[string]string{"p/a.go": body("F", 1)}),
		"構文":     tree(t, "{}", map[string]string{"p/a.go": "func ("}),
		"なし":     filepath.Join(t.TempDir(), "none"),
	} {
		if _, err := functions(dir, good, "2026-03-31"); err == nil {
			t.Error(name)
		}
	}
	for _, dir := range []string{tree(t, "{", map[string]string{"p/a.go": body("F", 1)}), filepath.Join(t.TempDir(), "none")} {
		if _, err := functions(good, dir, "2026-03-31"); err == nil {
			t.Error("比較元の誤りを受け入れた")
		}
	}
}

// The two tools measure the same tree, so their totals must agree.
func TestSizesAgree(t *testing.T) {
	out, err := functions("../..", "../..", "2026-03-31")
	if err != nil {
		t.Fatal(err)
	}
	packages, err := scan("../..")
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, s := range packages {
		total += s.Functions
	}
	if total != out.Functions || len(out.Increases) != 0 {
		t.Fatal(total, out.Functions, out.Increases)
	}
}

func TestFunctionCommand(t *testing.T) {
	const date = "2026-12-27"
	base := tree(t, "{}", map[string]string{"p/p.go": body("F", 1)})
	missing := tree(t, "", map[string]string{"p/p.go": body("F", 1)})
	bad := tree(t, "{", map[string]string{"p/p.go": body("F", 1)})
	over := tree(t, "{}", map[string]string{"p/p.go": body("F", 31)})
	for _, tc := range []struct {
		name, dir, old string
		enforce        bool
		want           int
	}{
		{"ok", base, base, true, 0},
		{"violation", over, base, true, 1},
		{"report only", over, base, false, 0},
		{"missing policy", base, missing, true, 2},
		{"invalid policy", bad, base, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, stderr bytes.Buffer
			if code := functionCommand(&out, &stderr, tc.dir, tc.old, date, tc.enforce); code != tc.want {
				t.Fatalf("exit %d: %s", code, stderr.String())
			}
			if tc.want == 2 {
				if out.Len() != 0 || stderr.Len() == 0 {
					t.Fatal("invalid error output")
				}
				return
			}
			var report functionReport
			if err := json.Unmarshal(out.Bytes(), &report); err != nil || report.AdvisoryOnly == tc.enforce || (report.ViolationCount > 0) != (tc.dir == over) {
				t.Fatalf("report: %s", out.String())
			}
		})
	}
	if code := functionCommand(failedOutput{}, io.Discard, base, base, date, true); code != 2 {
		t.Fatal(code)
	}
}

type failedOutput struct{}

func (failedOutput) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
