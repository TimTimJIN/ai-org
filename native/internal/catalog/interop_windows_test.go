package catalog

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The legacy process only ever sees the synthetic fixture created by this test.
func TestLegacyCatalog(t *testing.T) {
	hub := os.Getenv("AI_ORG_TEST_LEGACY_HUB")
	if hub == "" {
		t.Skip("set AI_ORG_TEST_LEGACY_HUB for interoperability")
	}
	if !filepath.IsAbs(hub) {
		t.Fatal("absolute legacy path required")
	}
	c := fixture(t)
	t.Setenv("AI_ORG_DATA", filepath.Dir(c.Cases))
	old := func(action, id string) Record {
		cmd := exec.Command("python", "-I", "-B", "-X", "utf8", "-c", `
import sys,json
sys.path.insert(0,sys.argv[1])
from workspace_hub import CaseStore
from case_editing import CaseEditing
s=CaseStore()
action,key=sys.argv[2:]
if action=="queue": result={"key":s.queue_draft(json.dumps({"title":"旧版","objective":"合成データ"}).encode())}
if action=="confirm": result=s.confirm_draft(key,"Claude Code 例","claude-implements")
if action=="feedback": result=s.feedback(key,"変更内容")
if action=="read":
    task,status,comments=s.details(key)
    assert str(s.folder(key)) in s.handoff(key)
    assert task in s.list()[0]
    result={"task":task,"comments":comments,"work":CaseEditing(s,key).control_view()}
if action=="ack":
    task,status,comments=s.details(key)
    result=s.acknowledge(key,comments[0]["id"],"Claude Code","完了")
if action=="status":result=s.draft_status(key)
print(json.dumps(result))
`, hub, action, id)
		raw, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatal(action, e, string(raw))
		}
		var result Record
		if e = json.Unmarshal(raw, &result); e != nil {
			t.Fatal(e)
		}
		return result
	}
	key := old("queue", "")["key"].(string)
	r, e := c.Confirm(key, "Codex", "codex-implements", true)
	if e != nil {
		t.Fatal(e)
	}
	id := r["id"].(string)
	if old("status", key)["case_id"] != id {
		t.Fatal("draft status")
	}
	if _, e = c.Feedback(id, "変更"); e != nil {
		t.Fatal(e)
	}
	old("ack", id)
	d, e := c.Details(id)
	if e != nil || d["comments"].([]Record)[0]["report"] == nil {
		t.Fatal(d, e)
	}
	key, e = c.Queue([]byte(draft))
	if e != nil {
		t.Fatal(e)
	}
	id = old("confirm", key)["id"].(string)
	r, e = c.Search("合成案件")
	if e != nil || len(r["cases"].([]Record)) != 1 {
		t.Fatal(r, e)
	}
	key2 := old("feedback", id)["id"].(string)
	if _, e = c.Acknowledge(id, key2, "Codex", "対応済み"); e != nil {
		t.Fatal(e)
	}
	s, e := casestore.Open(c.Cases, id)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	m := editing.New(s)
	if _, e = m.RequestPause(); e != nil {
		t.Fatal(e)
	}
	v, e := m.Status("")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = m.Resume(*v.RequestID, "再開方針"); e != nil {
		t.Fatal(e)
	}
	r = old("read", id)
	if r["comments"].([]any)[0].(Record)["report"] == nil || r["work"].(Record)["direction"] != "再開方針" {
		t.Fatal(r)
	}
}
