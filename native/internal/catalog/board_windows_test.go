package catalog

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBoardStatus(t *testing.T) {
	for input, want := range map[string]string{
		"状態: P1-57 隔離検証済み・本番受入未完了。確認": "本番受入待ち",
		"状態: 完了。確認済み":                 "完了", "状態：完了（照合済み）": "完了", "状態: 完了予定": "要確認", "状態: ほぼ完了": "要確認", "状態: 未完了": "要確認", "## 履歴\n状態: 完了": "開始待ち", "状態: 開発版実装・検証完了": "開発完了", "状態: 進行中\n状態: 完了": "進行中", strings.Repeat("\n", 10) + "状態: 完了": "開始待ち",
		"状態: 検証範囲内で完了（受入済み）": "完了", "状態: 受入済み（2026-12-28）": "完了", "状態: 受入済み [Notion](https://example.com/a) sync-r1": "完了", "状態: 完了（受入済み。実機は報告が根拠）": "完了",
		"状態: 検証範囲内で完了": "要確認", "状態: 検証範囲内で完了（未受入）": "要確認", "状態: 受入済み予定": "要確認", "状態: 進行中（未受入）": "進行中",
		"状態: 中止（対象外・未受入）": "中止", "状態: 中止予定": "要確認", "状態: Phase 5 再評価待ち（未完了）": "再評価待ち", "状態: Phase 5 再評価待ち。未着手。": "再評価待ち",
	} {
		if got := progress(input); got != want {
			t.Fatal(input, got)
		}
	}
}
func TestBoardOrder(t *testing.T) {
	root := "case-" + strings.Repeat("a", 32)
	items := []boardItem{makeItem(Record{"id": root, "title": "例：案件"}, "進行中")}
	for _, n := range []string{"10", "2", "4", "1", "7", "5", "9"} {
		r := Record{"id": n, "title": "例 改善 P1-" + n, "objective": "親案件：" + root}
		if n == "4" {
			r["priority"] = "HIGH"
		}
		if n == "7" {
			r["priority"] = "低"
		}
		if n == "10" {
			r["parent_case"] = "2"
		}
		label := map[string]string{"1": "完了", "5": "開発完了", "9": "作業中"}[n]
		items = append(items, makeItem(r, label))
	}
	got := rows(items)
	if len(got) != 9 || got[0].Label != "1/8完了" || got[1].Title != "案件" || got[2].Title != "高 P1-4" {
		t.Fatal(got)
	}
	for i, id := range []string{"4", "9", "2", "10", "7", "1", "5"} {
		if got[i+2].Parent != root || got[i+2].Key != id {
			t.Fatal(got)
		}
	}
}
func TestBoardCycles(t *testing.T) {
	var items []boardItem
	for i, p := range []string{"b", "a", "x", "c", "d", "a"} {
		items = append(items, makeItem(Record{"id": string(rune('a' + i)), "parent_case": p}, "開始待ち"))
	}
	got := rows(items)
	if len(got) != 7 {
		t.Fatal(got)
	}
	seen := map[string]bool{}
	for _, r := range got[1:] {
		if seen[r.Key] {
			t.Fatal(got)
		}
		seen[r.Key] = true
	}
}
func TestBoardReadOnly(t *testing.T) {
	root := t.TempDir()
	id := "case-" + strings.Repeat("a", 32)
	dir := filepath.Join(root, id)
	must := func(e error) {
		if e != nil {
			t.Fatal(e)
		}
	}
	must(os.Mkdir(dir, 0700))
	must(os.WriteFile(filepath.Join(dir, "TASK.json"), []byte(fmt.Sprintf(`{"schema_version":1,"id":"%s","title":"案件","created_at":"now","objective":"","acceptance":""}`, id)), 0600))
	must(os.Mkdir(filepath.Join(root, "case-invalid"), 0700))
	for _, want := range []string{"要確認", "完了"} {
		if want == "完了" {
			must(os.WriteFile(filepath.Join(dir, "STATUS.md"), []byte("状態: 完了"), 0600))
		}
		list, w, e := (Catalog{Cases: root}).Board()
		if e != nil || len(w) != 1 || len(list) != 2 || list[1].Label != want {
			t.Fatal(list, w, e)
		}
	}
	if _, e := os.Lstat(filepath.Join(dir, ".editing")); !os.IsNotExist(e) {
		t.Fatal("write", e)
	}
	s, e := casestore.Open(root, id)
	must(e)
	defer s.Close()
	_, e = editing.New(s).RequestPause()
	must(e)
	if got := boardLabel(root, id); got != "停止中" {
		t.Fatal(got)
	}
}
