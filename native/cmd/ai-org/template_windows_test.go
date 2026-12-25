package main

import (
	"ai-org/native/internal/casetemplate"
	"ai-org/native/internal/catalog"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTemplateCommand(t *testing.T) {
	data := t.TempDir()
	t.Setenv("AI_ORG_DATA", data)
	check(t, os.Mkdir(filepath.Join(data, "cases"), 0700))
	inbox := func() int {
		list, _ := os.ReadDir(filepath.Join(data, "inbox"))
		return len(list)
	}
	do := func(args ...string) string {
		t.Helper()
		var out strings.Builder
		check(t, run(append([]string{"template"}, args...), &out))
		return out.String()
	}
	if got := do("list"); strings.Count(got, "\n") != len(casetemplate.Builtin()) || !strings.Contains(got, "web：ウェブページ（版1、完成条件5件、値：subject（対象））") {
		t.Error(got)
	}
	type result struct {
		Draft   map[string]string
		ID      string `json:"draft_id"`
		Omitted []string
	}
	read := func(s string) (r result) {
		t.Helper()
		check(t, json.Unmarshal([]byte(s), &r))
		return r
	}
	got := do("draft", "--id", "web", "--value", "subject=屋号=ページ")
	r := read(got)
	if r.Draft["title"] != "屋号=ページのウェブページ" || !strings.Contains(r.Draft["objective"], "確認の手順（テンプレート web 版1）\n- 幅1280px") || r.ID != "" || !strings.Contains(got, `"omitted":[]`) || inbox() != 0 {
		t.Error(got)
	}
	if n := len(catalog.Conditions(r.Draft["acceptance"])); n != 5 {
		t.Error("one criterion a line", n)
	}
	r = read(do("draft", "--id", "web", "--value", "subject=a", "--queue"))
	status, err := catalog.Catalog{Cases: filepath.Join(data, "cases")}.DraftStatus(r.ID)
	if err != nil || status["status"] != "pending" || inbox() != 1 {
		t.Error(status, err, inbox())
	}
	// What show prints is a template that can be changed and used again.
	file := filepath.Join(data, "t.json")
	own := strings.ReplaceAll(do("show", "--id", "research"), `"required": true`, `"required": true},{"key":"by","label":"期限","required":false`)
	own = strings.Replace(own, `"checks": [`, `"checks": ["{{by}}までに確認する",`, 1)
	check(t, os.WriteFile(file, []byte(own), 0600))
	if r = read(do("draft", "--file", file, "--value", "subject=a")); len(r.Omitted) != 1 || strings.Contains(r.Draft["objective"], "までに") {
		t.Error(r)
	}
	none := `{"schema_version":1,"id":"x","name":"x","revision":1,"title":"x","objective":"x","acceptance":["x"],"checks":["{{by}}"],"fields":[{"key":"by","label":"x","required":false}]}`
	check(t, os.WriteFile(file, []byte(none), 0600))
	if r = read(do("draft", "--file", file)); !strings.Contains(r.Draft["objective"], "着手の前に決める") {
		t.Error(r)
	}
	for _, args := range [][]string{{}, {"x"}, {"x", "--id", "web"}, {"list", "x"}, {"list", "--id", "web"}, {"show", "--queue"}, {"show", "--id", "web", "--file", file},
		{"draft", "--id", "web", "--value", "subject"}, {"draft", "--id", "web", "--value", "subject=a", "--value", "subject=b"}} {
		if err := run(append([]string{"template"}, args...), io.Discard); !errors.Is(err, errArguments) {
			t.Error(args, err)
		}
	}
	check(t, os.WriteFile(file, []byte("{"), 0600))
	for _, args := range [][]string{{"show"}, {"show", "--id", "none"}, {"show", "--file", file}, {"show", "--file", file + "x"}, {"draft", "--id", "web", "--queue"},
		{"draft", "--id", "web", "--value", "other=a", "--queue"}, {"draft", "--id", "web", "--value", "subject=" + strings.Repeat("a", 1001), "--queue"}} {
		if run(append([]string{"template"}, args...), io.Discard) == nil {
			t.Error(args)
		}
	}
	if inbox() != 1 {
		t.Error("a refused draft was queued")
	}
	if run([]string{"template", "list"}, brokenHelp{}) == nil {
		t.Error("output error")
	}
	t.Setenv("AI_ORG_DATA", "relative")
	if run([]string{"template", "draft", "--id", "web", "--value", "subject=a", "--queue"}, io.Discard) == nil {
		t.Error("no data folder")
	}
}
