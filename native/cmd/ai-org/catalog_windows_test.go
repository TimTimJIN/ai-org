package main

import (
	"ai-org/native/internal/catalog"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogCommands(t *testing.T) {
	setup(t)
	source := filepath.Join(t.TempDir(), "draft.json")
	check(t, os.WriteFile(source, []byte(`{"title":"Go 検証","objective":"例"}`), 0600))
	call := func(args ...string) string {
		t.Helper()
		var b bytes.Buffer
		check(t, run(args, &b))
		return strings.TrimSpace(b.String())
	}
	parse := func(args ...string) catalog.Record {
		t.Helper()
		var result catalog.Record
		check(t, json.Unmarshal([]byte(call(args...)), &result))
		return result
	}
	draft := call("queue-draft", "--file", source)
	if parse("draft-status", "--draft", draft)["status"] != "pending" {
		t.Fatal("not pending")
	}
	r := parse("confirm-draft", "--draft", draft, "--agent", "Codex")
	id := r["case_id"].(string)
	if parse("draft-status", "--draft", draft)["case_id"] != id || !strings.Contains(call("handoff", "--case", id), id) {
		t.Fatal("not created")
	}
	if !strings.Contains(call("search", "--query", "Go 検証"), id) {
		t.Fatal("not found")
	}
	key := parse("comment", "--case", id, "--message", "追記")["id"].(string)
	parse("acknowledge", "--case", id, "--agent", "Codex", "--comment", key, "--note", "対応")
	if !strings.Contains(call("details", "--case", id), "未検証") {
		t.Fatal("no note")
	}
	token := filepath.Join(t.TempDir(), "test.token")
	call("start", "--case", id, "--agent", "Codex", "--token-file", token)
	review := call("snapshot", "--case", id, "--token-file", token, "STATUS.md")
	if parse("review-note", "--case", id, "--agent", "Claude Code", "--review", review, "--note", "確認")["changed"] != float64(0) {
		t.Fatal("review drift")
	}
	if !strings.Contains(call("history", "--case", id), review) {
		t.Fatal("history")
	}
	call("finish", "--case", id, "--token-file", token, "--status-unchanged")
}

func TestReport(t *testing.T) {
	id, _ := setup(t)
	data := os.Getenv("AI_ORG_DATA")
	dir := filepath.Join(data, "cases", id)
	status := filepath.Join(dir, "STATUS.md")
	check(t, os.WriteFile(status, []byte("状態: 非公開|sk-abcdefghijk "+id), 0600))
	var out bytes.Buffer
	check(t, run([]string{"report"}, &out))
	if strings.Contains(out.String(), "非公開") {
		t.Fatal("status disclosure")
	}
	if _, err := os.Stat(filepath.Join(dir, ".editing")); !os.IsNotExist(err) {
		t.Fatal("report modified case")
	}
	dest := filepath.Join(t.TempDir(), "copy.md")
	for i := 0; i < 2; i++ {
		check(t, run([]string{"report", "--include-status", "--out", dest}, &out))
	}
	b, e := os.ReadFile(dest)
	check(t, e)
	if !strings.Contains(string(b), "非公開／［伏せ字］ "+id) {
		t.Fatal(string(b))
	}
	other := filepath.Join(t.TempDir(), "user.md")
	check(t, os.WriteFile(other, []byte("user"), 0600))
	for _, p := range []string{other, status, filepath.Join(data, "new.md")} {
		if run([]string{"report", "--out", p}, &out) == nil {
			t.Fatal("unsafe destination", p)
		}
	}
}

func TestReportAttachmentReference(t *testing.T) {
	id, _ := setup(t)
	root := filepath.Join(os.Getenv("AI_ORG_DATA"), "cases", id)
	const ref = "添付：確認／[資料](outputs/資料.md)"
	check(t, os.WriteFile(filepath.Join(root, "STATUS.md"), []byte("状態: 添付：確認|[資料](outputs/資料.md)\r\n更新：日付：朝\r\n状態: 古い"), 0600))
	var b bytes.Buffer
	check(t, run([]string{"report", "--include-status"}, &b))
	if !strings.Contains(b.String(), ref) || !strings.Contains(b.String(), "日付：朝") || strings.Contains(b.String(), "古い") {
		t.Fatal(b.String())
	}
}
