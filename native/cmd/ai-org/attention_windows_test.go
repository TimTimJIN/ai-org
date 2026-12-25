package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAttentionCommand(t *testing.T) {
	data := t.TempDir()
	t.Setenv("AI_ORG_DATA", data)
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(data, filepath.FromSlash(name))
		check(t, os.MkdirAll(filepath.Dir(p), 0700))
		check(t, os.WriteFile(p, []byte(text), 0600))
	}
	show := func(args ...string) string {
		t.Helper()
		var out strings.Builder
		check(t, run(append([]string{"attention"}, args...), &out))
		return out.String()
	}
	var out strings.Builder
	if run([]string{"attention"}, &out) == nil {
		t.Error("no cases folder is not an empty list")
	}
	check(t, os.Mkdir(filepath.Join(data, "cases"), 0700))
	if got := show(); !strings.Contains(got, "ありません") {
		t.Error(got)
	}
	if got := show("--json"); got != `{"count":0,"items":[]}`+"\n" {
		t.Error(got)
	}
	id := "case-" + strings.Repeat("a", 32)
	secret := "ghp_" + strings.Repeat("Z", 20)
	write("cases/"+id+"/TASK.json", `{"schema_version":1,"id":"`+id+`","title":"見出し","created_at":"t","objective":"","acceptance":""}`)
	status := "## 判断待ち\n- 鍵 " + secret + "\n"
	for i := range 25 {
		status += fmt.Sprintf("- 質問%02d\n", i)
	}
	write("cases/"+id+"/STATUS.md", status)
	write("cases/"+id+"/relay/STOP", "")
	calm := "case-" + strings.Repeat("c", 32)
	write("cases/"+calm+"/TASK.json", `{"schema_version":1,"id":"`+calm+`","title":"平穏","created_at":"t","objective":"","acceptance":""}`)
	write("cases/"+calm+"/STATUS.md", "x")
	write("autopilot/STOP", "")
	write("autopilot/holds/"+id+".json", "\ufeff"+`{"at":"T1","reason":"失敗"}`)
	other := "case-" + strings.Repeat("b", 32)
	write("autopilot/holds/"+other+".json", "{")
	write("autopilot/holds/notes.txt", "")
	write("autopilot/holds/notes.json", "")
	got := show()
	for _, want := range []string{"事項：30件", "■ 全体停止（1件）", "■ 判断待ち（26件）", "・ほか6件", "［伏せ字］", "■ 中継の停止（1件）", "■ 自動運転の保留（2件）", "T1 失敗", "理由の記録を読めません", "次の操作：", id, other} {
		if !strings.Contains(got, want) {
			t.Error(want, got)
		}
	}
	if strings.Contains(got, "平穏") || strings.Contains(got, "notes") || strings.Count(got, "■") != 4 || strings.Count(got, "ほか") != 1 || strings.Contains(got, secret) || strings.Contains(got, "質問24") || strings.Index(got, "全体停止") > strings.Index(got, "判断待ち") {
		t.Error(got)
	}
	var all struct {
		Count int
		Items []struct{ Kind, Case, Title, Detail, Next string }
	}
	raw := show("--json")
	check(t, json.Unmarshal([]byte(raw), &all))
	if all.Count != 30 || len(all.Items) != 30 || all.Items[0].Kind != "全体停止" || !strings.Contains(raw, "質問24") || strings.Contains(raw, secret) {
		t.Error(raw)
	}
	check(t, os.RemoveAll(filepath.Join(data, "autopilot", "holds")))
	write("autopilot/holds", "")
	if got = show(); !strings.Contains(got, "保留の一覧を読めません") {
		t.Error(got)
	}
	for _, bad := range [][]string{{"attention", "x"}, {"attention", "--all"}, {"attention", "--json", "--help"}} {
		if run(bad, &out) == nil {
			t.Error(bad)
		}
	}
}
