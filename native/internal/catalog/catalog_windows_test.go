package catalog

import (
	"ai-org/native/internal/casestore"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const draft = `{"title":" 合成案件 ","objective":"検証","acceptance":"完了"}`

func fixture(t *testing.T) Catalog {
	c := Catalog{Cases: filepath.Join(t.TempDir(), "cases")}
	if e := os.Mkdir(c.Cases, 0700); e != nil {
		t.Fatal(e)
	}
	return c
}
func TestDraft(t *testing.T) {
	c := fixture(t)
	id, e := c.Queue([]byte(draft))
	if e != nil {
		t.Fatal(e)
	}
	task, e := c.Confirm(id, "Codex 試験", "codex-implements", true)
	if e != nil {
		t.Fatal(e)
	}
	if task["title"] != "合成案件" {
		t.Fatal(task)
	}
	s, e := casestore.Open(c.Cases, "case-"+id)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e = c.Confirm(id, "Codex 試験", "claude-implements", false); e == nil {
		t.Fatal("duplicate confirmation")
	}
	for _, bad := range []string{draft + draft, strings.Replace(draft, "検証", `\ud800`, 1), `{"title":"a","title":"b","objective":"x"}`, `{"title":"a","objective":"y","extra":"x"}`, `{"title":"a","objective":null}`} {
		if _, e = c.Queue([]byte(bad)); e == nil {
			t.Fatal("invalid draft accepted")
		}
	}
}

func TestDetails(t *testing.T) {
	c := fixture(t)
	r, e := c.Create([]byte(draft), "claude-implements", true)
	if e != nil {
		t.Fatal(e)
	}
	key := r["id"].(string)
	feedback, e := c.Feedback(key, "変更")
	if e != nil {
		t.Fatal(e)
	}
	id := feedback["id"].(string)
	if _, e = c.Acknowledge(key, id, "Codex", "対応"); e != nil {
		t.Fatal(e)
	}
	if _, e = c.Acknowledge(key, id, "Codex", "改変"); e == nil {
		t.Fatal("receipt overwritten")
	}
	details, e := c.Details(key)
	if e != nil {
		t.Fatal(e)
	}
	if len(details["comments"].([]Record)) != 1 || details["comments"].([]Record)[0]["report"] == nil {
		t.Fatal(details)
	}
	if _, e = c.Acknowledge(key, "../x", "Codex", "変更"); e == nil {
		t.Fatal("invalid key")
	}
}
func TestConcurrentConfirm(t *testing.T) {
	c := fixture(t)
	id, e := c.Queue([]byte(draft))
	if e != nil {
		t.Fatal(e)
	}
	ch := make(chan error, 4)
	for i := 0; i < 4; i++ {
		go func() { _, e := c.Confirm(id, "Codex", "codex-implements", true); ch <- e }()
	}
	wins := 0
	for i := 0; i < 4; i++ {
		if <-ch == nil {
			wins++
		}
	}
	if dirs, e := os.ReadDir(c.Cases); e != nil || len(dirs) != 1 {
		t.Fatal("staging leak", dirs, e)
	}
	if wins != 1 {
		t.Fatal("wins", wins)
	}
	r, e := c.DraftStatus(id)
	if e != nil || r["work_phase"] != "active" {
		t.Fatal(r, e)
	}
}
