package catalog

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDecisions(t *testing.T) {
	const h = "## 利用者の判断待ち\n"
	for text, want := range map[string][]string{
		"": nil, "判断待ち\n- a": nil, "## 判断待ちの扱い\n- a": nil, h + "なし": nil, h + "- なし。\n": nil,
		h + "- a\n1. b\n* c\n・d\n2．e\n3) f": {"a", "b", "c", "d", "e", "f"},
		h + "plain":                         {"plain"},
		h + "- a\n  more\n\n  still\n- b":   {"a", "b"},
		h + "- （済）a\n- (済) b\n- [x] c\n- ~~d~~\n- e（済）でない":                             {"e（済）でない"},
		h + "- a\n## 次\n- b\n" + h + "- old":                                           {"a"},
		h + "- a\n### 小見出し\n- b":                                                       {"a"},
		h + "1. （済。12-26 の指示）a\n2. (済: b) c\n3. （済んだら消す）d\n4. （未済）e":                   {"（済んだら消す）d", "（未済）e"},
		h + "- （済。a のみ、b は未回答）\n- （済 かは要確認）c\n- （済、d？）":                                {"（済。a のみ、b は未回答）", "（済 かは要確認）c", "（済、d？）"},
		h + "- （済）a。b は未回答\n- [x] c?\n- （済）d\n  - [ ] e\n  - f は要確認\n- （済）g\n  h\n- i": {"（済）a。b は未回答", "[x] c?", "（済）d", "i"},
		h + "- ~~a~~ b ~~c~~": {"~~a~~ b ~~c~~"},
		h + "- （済）a は要検討\n- （済）b。c は宿題\n- （済）d とするか\n- （済。e するか、f）\n- （済。無効を確認）g\n- （済）h\ni": {"（済）a は要検討", "（済）b。c は宿題", "（済）d とするか", "（済。e するか、f）", "i"},
		h + "- ~~a~~。\n- ~~a~~ b?\n- ~~c\n- [X] d\n- [ ] e": {"~~a~~ b?", "~~c", "[ ] e"},
		h + "- （済）a\n  why\n  - part\n- b\n  - part":        {"b"},
		h + "  - a\n- b\n-":          {"a", "b"},
		"\ufeff## 判断待ち\r\n- a\r\n":   {"a"},
		"### 未解決事項（利用者の判断・操作）\n4. x": {"x"},
		"# 利用者の判断待ち\n- title":        nil,
	} {
		if got, _ := decisions(text, false); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %q", text, got)
		}
	}
	for _, x := range []struct {
		text  string
		cut   bool
		doubt string
	}{
		{"x", false, ""}, {h + "- a", false, ""}, {h + "- a\n## b", true, ""}, {"## 判断待ちの扱い\n" + h + "- a", false, ""},
		{"## 判断待ちの扱い\n- a", false, "似た見出し"}, {"# 利用者の判断待ち\n- a", false, "似た見出し"},
		{"x", true, "最後まで"}, {h + "- a", true, "最後まで"}, {"## 判断待ちの扱い", true, "最後まで"},
	} {
		if _, got := decisions(x.text, x.cut); (got == "") != (x.doubt == "") || !strings.Contains(got, x.doubt) {
			t.Errorf("%q %v: %q", x.text, x.cut, got)
		}
	}
}

func TestAttention(t *testing.T) {
	data := t.TempDir()
	cat := Catalog{Cases: filepath.Join(data, "cases")}
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(data, filepath.FromSlash(name))
		must(os.MkdirAll(filepath.Dir(p), 0700))
		must(os.WriteFile(p, []byte(text), 0600))
	}
	must(os.Mkdir(cat.Cases, 0700))
	now := time.Now()
	if got, err := cat.Attention(now); err != nil || got == nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	n := 0
	add := func(title, status string) string {
		n++
		id := fmt.Sprintf("case-%032x", n)
		write("cases/"+id+"/TASK.json", fmt.Sprintf(`{"schema_version":1,"id":"%s","title":"%s","created_at":"t","objective":"","acceptance":""}`, id, title))
		if status != "" {
			write("cases/"+id+"/STATUS.md", status)
		}
		return id
	}
	manager := func(id string, use func(*editing.Manager)) {
		s, err := casestore.Open(cat.Cases, id)
		must(err)
		defer s.Close()
		use(editing.New(s))
	}
	add("quiet", "状態: 完了\n## 判断待ち\nなし\n")
	add("asks", "## 利用者の判断待ち\n- one\n- two\n")
	add("long", "## 判断待ち\n- top\n## 履歴\n"+strings.Repeat("あいう\n", 60000)+"## 判断待ち\n- old\n")
	manager(add("paused", "x"), func(m *editing.Manager) { _, err := m.RequestPause(); must(err) })
	manager(add("stopping", "x"), func(m *editing.Manager) {
		_, err := m.Acquire("A")
		must(err)
		_, err = m.RequestPause()
		must(err)
	})
	held := add("held", "x")
	manager(held, func(m *editing.Manager) { _, err := m.Acquire("Codex"); must(err) })
	add("no status", "")
	add("not text", "\xff")
	add("other words", "## 判断待ちの扱い\n- a\n")
	bad := add("damaged", "x")
	write("cases/"+bad+"/.editing/owner.json", "{")
	talk := add("comments", "x")
	first, err := cat.Feedback(talk, "please")
	must(err)
	_, err = cat.Feedback(talk, "again")
	must(err)
	write("cases/case-unreadable/x", "")
	write("inbox/"+strings.Repeat("a", 32)+".json", `{"title":"draft","objective":"o","acceptance":"a"}`)
	write("inbox/"+strings.Repeat("b", 32)+".json", "{")
	write("inbox/"+fmt.Sprintf("%032x", 1)+".json", `{"title":"confirmed","objective":"o","acceptance":"a"}`)
	write("inbox/notes.txt", "")
	write("inbox/other.json", "")

	show := func(at time.Time) string {
		t.Helper()
		list, err := cat.Attention(at)
		must(err)
		var b strings.Builder
		for _, a := range list {
			if a.Next == "" || a.Detail == "" || a.Case != "" && a.Draft != "" {
				t.Error("incomplete", a)
			}
			detail := ""
			if a.Rank == RankDecision || a.Rank == RankComment {
				detail = ":" + a.Detail
			}
			fmt.Fprintf(&b, "%s/%s%s\n", a.Kind, a.Title, detail)
		}
		return b.String()
	}
	has := func(got string, want bool, lines ...string) {
		t.Helper()
		for _, l := range lines {
			if strings.Contains(got, l+"\n") != want {
				t.Errorf("%q %v in\n%s", l, want, got)
			}
		}
	}
	got := show(now)
	has(got, true, "判断待ち/asks:one", "判断待ち/asks:two", "判断待ち/long:top", "停止中/paused", "停止要求中/stopping", "記録の確認/no status", "記録の確認/not text", "記録の確認/other words",
		"記録の確認/damaged", "未反映のコメント/comments:反映の報告がないコメントが2件あります。", "記録の確認/case-unreadable", "未確定の下書き/draft", "記録の確認/受信箱")
	if strings.Count(got, "\n") != 13 || strings.Contains(got, "quiet") || strings.Contains(got, "confirmed") || strings.Contains(got, "old") {
		t.Error(got)
	}
	if !strings.HasPrefix(got, "判断待ち/") || strings.Index(got, "停止中/") > strings.Index(got, "未反映") || strings.Index(got, "未確定") > strings.Index(got, "記録の確認") {
		t.Error("order", got)
	}
	files := func() string { // Looking changes nothing.
		var b strings.Builder
		must(filepath.WalkDir(data, func(p string, e os.DirEntry, err error) error {
			info, _ := os.Stat(p) // Not e.Info: a listing may lag behind.
			raw, _ := os.ReadFile(p)
			fmt.Fprintf(&b, "%s %v %x\n", p, info.ModTime(), raw)
			return err
		}))
		return b.String()
	}
	before := files()
	show(now)
	if after := files(); after != before {
		t.Errorf("changed a record\n%s\n%s", before, after)
	}
	has(show(now.Add(11*time.Hour)), false, "長い編集権/held")
	has(show(now.Add(13*time.Hour)), true, "長い編集権/held")

	// A report closes a comment, unless the comment is not the one that was reported.
	key := first["id"].(string)
	_, err = cat.Acknowledge(talk, key, "Codex", "done")
	must(err)
	has(show(now), true, "未反映のコメント/comments:反映の報告がないコメントが1件あります。")
	write("cases/"+talk+"/feedback/applied/"+key+".json", "{}")
	got = show(now)
	has(got, true, "未反映のコメント/comments:反映の報告がないコメントが1件あります。", "記録の確認/comments")
	write("cases/"+talk+"/feedback/"+key+".json", "{")
	has(show(now), true, "記録の確認/comments")

	owner := filepath.Join(cat.Cases, held, ".editing", "owner.json")
	raw, err := os.ReadFile(owner)
	must(err)
	i := strings.Index(string(raw), `"since": "`) + len(`"since": "`)
	must(os.WriteFile(owner, append(append(append([]byte{}, raw[:i]...), "soon"...), raw[i+strings.IndexByte(string(raw[i:]), '"'):]...), 0600))
	has(show(now), true, "記録の確認/held")

	if _, err := (Catalog{Cases: filepath.Join(data, "missing")}).Attention(now); err == nil {
		t.Error("no folder is not an empty list")
	}
	must(os.RemoveAll(filepath.Join(data, "inbox")))
	write("inbox", "")
	has(show(now), true, "記録の確認/受信箱")
}

// A paused case with a waiting owner is asked to confirm only after it was resumed.
func TestAttentionResumed(t *testing.T) {
	root := t.TempDir()
	id := "case-" + strings.Repeat("c", 32)
	if err := os.MkdirAll(filepath.Join(root, id), 0700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, id, "TASK.json"), []byte(`{"schema_version":1,"id":"`+id+`","title":"x","created_at":"t","objective":"","acceptance":""}`), 0600)
	os.WriteFile(filepath.Join(root, id, "STATUS.md"), []byte("x"), 0600)
	s, err := casestore.Open(root, id)
	if err != nil {
		t.Fatal(err)
	}
	m := editing.New(s)
	token, err := m.Acquire("A")
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"停止要求中", "停止中", "再開待ち", ""} {
		switch v, _ := m.Observe(); i {
		case 0:
			_, err = m.RequestPause()
		case 1:
			_, err = m.AcknowledgePause(token, *v.RequestID)
		case 2:
			_, err = m.Resume(*v.RequestID, "go")
		case 3:
			_, err = m.ConfirmDirection(token, *v.RequestID)
		}
		if err != nil {
			t.Fatal(i, err)
		}
		list, err := (Catalog{Cases: root}).Attention(time.Now())
		if err != nil || (want == "") != (len(list) == 0) || want != "" && list[0].Kind != want {
			t.Error(want, list, err)
		}
	}
	s.Close()
}
