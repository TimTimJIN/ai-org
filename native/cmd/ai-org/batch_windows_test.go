package main

import (
	"ai-org/native/internal/catalog"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBatchCommand(t *testing.T) {
	data := t.TempDir()
	t.Setenv("AI_ORG_DATA", data)
	id := "case-" + strings.Repeat("a", 32)
	check(t, os.MkdirAll(filepath.Join(data, "cases", id), 0700))
	check(t, os.WriteFile(filepath.Join(data, "cases", id, "TASK.json"), []byte(`{"schema_version":1,"id":"`+id+`","title":"元の案件","created_at":"t","objective":"","acceptance":""}`), 0600))
	write := func(name, text string) string {
		t.Helper()
		p := filepath.Join(data, name)
		check(t, os.WriteFile(p, []byte(text), 0600))
		return p
	}
	drafts := func() []os.DirEntry {
		list, _ := os.ReadDir(filepath.Join(data, "inbox"))
		return list
	}
	item := func(key, title, quote, depends, existing, action string) string {
		return `{"key":"` + key + `","title":"` + title + `","objective":"内容","acceptance":"できる","quote":"` + quote + `","depends_on":[` + depends + `],"existing_case":"` + existing + `","action":"` + action + `"}`
	}
	record := func(items ...string) string {
		return write("record.json", `{"schema_version":1,"items":[`+strings.Join(items, ",")+`]}`)
	}
	request := write("request.txt", "表を作る。図も作る。元の案件を直す。")
	show := func(args ...string) (string, error) {
		var out strings.Builder
		err := run(append([]string{"batch", "--request", request}, args...), &out)
		return out.String(), err
	}
	chart, table, old := item("chart", "図", "図も作る", `"table","old"`, "", "create"), item("table", "表", "表を作る", "", "", "create"), item("old", "", "元の案件を直す", "", id, "update")
	good := record(chart, table, old)
	got, err := show("--record", good)
	if err != nil || len(drafts()) != 0 {
		t.Fatal(got, err)
	}
	for _, want := range []string{"■ chart［新規・確認事項なし］図\n　依頼文：「図も作る」\n", "対象：" + id + "（元の案件）", "順番：table → old → chart\n", "担当が確かめて"} {
		if !strings.Contains(got, want) {
			t.Error(want, got)
		}
	}
	got, err = show("--record", good, "--queue")
	if err != nil || strings.Count(got, "下書き：") != 2 || len(drafts()) != 2 {
		t.Fatal(got, err, drafts())
	}
	_, last, _ := strings.Cut(got[strings.LastIndex(got, "下書き："):], "：")
	status, err := catalog.Catalog{Cases: filepath.Join(data, "cases")}.DraftStatus(strings.TrimSpace(last))
	if err != nil || status["status"] != "pending" {
		t.Error(status, err)
	}
	found := false
	for _, d := range drafts() {
		raw, err := os.ReadFile(filepath.Join(data, "inbox", d.Name()))
		found = found || err == nil && strings.Contains(string(raw), "先に済ませる件：表") && strings.Contains(string(raw), "先に済ませる件："+id)
	}
	if !found {
		t.Error("the order is lost")
	}
	missing := "case-" + strings.Repeat("b", 32)
	for want, items := range map[string][]string{
		"停止には利用者の確認": {chart, table, item("old", "", "元の案件を直す", "", id, "stop")},
		"読み取れません":    {chart, table, item("old", "", "元の案件を直す", "", missing, "update")},
		"形に合いません":    {chart, item("table", strings.Repeat("表", 101), "表を作る", "", "", "create"), old},
		"入っていない部分がある文（1件）\n　・元の案件を直す": {item("chart", "図", "図も作る", "", "", "create"), table},
	} {
		if got, err := show("--record", record(items...), "--queue"); !errors.Is(err, errBatchNotReady) || !strings.Contains(got, want) || len(drafts()) != 2 {
			t.Error(want, got, err)
		}
	}
	long := strings.Replace(chart, `"内容"`, `"`+strings.Repeat("あ", 12000)+`"`, 1)
	if _, err := show("--record", record(long, table, old), "--queue"); err == nil || !strings.Contains(err.Error(), "長すぎ") || len(drafts()) != 2 {
		t.Error("a part was queued", err)
	}
	for _, args := range [][]string{{}, {"--record", good, "x"}} {
		if _, err := show(args...); !errors.Is(err, errArguments) {
			t.Error(args, err)
		}
	}
	for _, args := range [][]string{{"--record", write("bad.json", "{")}, {"--record", filepath.Join(data, "none")}, {"--record", good, "--answers", write("empty", "")}} {
		if _, err := show(args...); err == nil || errors.Is(err, errBatchNotReady) {
			t.Error(args, err)
		}
	}
	if err := run([]string{"batch", "--request", request, "--record", good, "--queue"}, brokenHelp{}); !errors.Is(err, io.ErrClosedPipe) || len(drafts()) != 2 {
		t.Error("queued without showing", err)
	}
}

func TestPreviewCommand(t *testing.T) {
	data := t.TempDir()
	t.Setenv("AI_ORG_DATA", data)
	id := "case-" + strings.Repeat("a", 32)
	folder := filepath.Join(data, "cases", id)
	check(t, os.MkdirAll(filepath.Join(folder, "outputs", "sub"), 0700))
	write := func(name, text string) {
		t.Helper()
		check(t, os.WriteFile(filepath.Join(folder, filepath.FromSlash(name)), []byte(text), 0600))
	}
	write("TASK.json", `{"schema_version":1,"id":"`+id+`","title":"題","created_at":"t","objective":"","acceptance":""}`)
	show := func(args ...string) (string, error) {
		var out strings.Builder
		err := run(append([]string{"preview", "--case", id}, args...), &out)
		return out.String(), err
	}
	if got, err := show(); err != nil || got != "成果物はありません。\n" {
		t.Error(got, err)
	}
	secret := "ghp_" + strings.Repeat("Z", 20)
	write("outputs/a.txt", "本文\n鍵 "+secret+"\n"+strings.Repeat("x\n", 50))
	write("outputs/sub/b.txt", "MZ")
	if got, err := show(); err != nil || !strings.HasPrefix(got, "a.txt  ") || !strings.Contains(got, "sub/b.txt  2 バイト\n") {
		t.Error(got, err)
	}
	got, err := show("--file", "a.txt")
	if err != nil || !strings.HasPrefix(got, "outputs/a.txt（text、") || !strings.Contains(got, "  鍵 ［伏せ字］\n") || !strings.HasSuffix(got, "（続きは省略）\n") || strings.Contains(got, secret) {
		t.Error(got, err)
	}
	if got, err = show("--file", `sub\b.txt`); err != nil || !strings.Contains(got, "注意：拡張子と中身が違う。実行しない\n") {
		t.Error(got, err)
	}
	for _, bad := range []string{"none", "../TASK.json", "sub", "sub/../../TASK.json", "a.txt:x"} {
		if got, err := show("--file", bad); err == nil {
			t.Error(bad, got)
		}
	}
	if _, err := show("x"); !errors.Is(err, errArguments) {
		t.Error(err)
	}
	for i := range 201 {
		write("outputs/n"+strings.Repeat("0", i%7)+string(rune('a'+i%26))+strings.Repeat("z", i/26), "")
	}
	if got, err := show(); err != nil || !strings.HasSuffix(got, "（201件目からは省略）\n") {
		t.Error(len(got), err)
	}
	check(t, os.RemoveAll(filepath.Join(folder, "outputs")))
	if _, err := show(); err == nil {
		t.Error("no folder")
	}
}
