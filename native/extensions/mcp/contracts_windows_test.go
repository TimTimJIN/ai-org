package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func contractFixture(t *testing.T) ResearchQueue {
	t.Helper()
	base := t.TempDir()
	t.Setenv("TEMP", base)
	t.Setenv("TMP", base)
	root, e := NewFixture(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	q := probeQueue(CaseService{DB: Store{Path: filepath.Join(root, "state.sqlite3"), Projects: map[string]bool{"one": true}}, Cases: filepath.Join(root, "cases")})
	q.Enabled["claude"] = true
	q.Allowed["one"]["claude"] = true
	return q
}

func TestContractWorkflow(t *testing.T) {
	q := contractFixture(t)
	p := Principal{"one", "client", []string{"cases:read", "cases:write", "cases:control", "research:run", "artifacts:read"}}
	ctx := context.Background()
	called := map[string]bool{}
	call := func(name string, args map[string]string) map[string]any {
		t.Helper()
		args["project_id"] = "one"
		b, _ := json.Marshal(args)
		raw, e := q.CallTool(ctx, p, name, b)
		var result map[string]any
		if e != nil || json.Unmarshal(raw, &result) != nil {
			t.Fatal(name, e)
		}
		called[name] = true
		return result
	}
	draft := call("register_case", map[string]string{"title": "合成😀", "objective": "test", "request_key": "draft"})
	key := map[string]string{"draft_id": draft["draft_id"].(string)}
	reg := call("confirm_case", key)
	id := reg["case_id"].(string)
	target := map[string]string{"case_id": id}
	if call("get_registration", key)["case_id"] != id {
		t.Fatal("binding")
	}
	if len(call("list_cases", map[string]string{})["cases"].([]any)) != 1 {
		t.Fatal("list")
	}
	pause := call("pause_case", target)
	if call("get_progress", target)["state"] != "paused" {
		t.Fatal("pause")
	}
	call("resume_case", map[string]string{"case_id": id, "request_id": pause["request_id"].(string), "direction": "continue"})
	job := call("request_research", map[string]string{"case_id": id, "task": "test", "request_key": "job"})
	worker := ResearchWorker{Queue: q, Clients: map[string]Principal{"client": p}}
	if r, e := worker.RunReportFixture(ctx, syntheticReport); e != nil || r.Status != "completed" {
		t.Fatal(r, e)
	}
	got := call("get_job", map[string]string{"job_id": job["job_id"].(string)})
	if got["status"] != "completed" || got["profile"] != "claude" {
		t.Fatal("default")
	}
	artifact := call("list_artifacts", target)["artifacts"].([]any)[0].(map[string]any)
	content := call("get_artifact", map[string]string{"artifact_id": artifact["id"].(string)})
	if content["data"] != base64.StdEncoding.EncodeToString([]byte(reportBody)) {
		t.Fatal("readback")
	}
	if len(called) != len(ToolContracts()) {
		t.Fatal("coverage")
	}
	expected := []string{"artifact.publish:ok=1", "job.finish:completed=1", "job.start:ok=1"}
	for name := range called {
		expected = append(expected, name+":attempt=1", name+":ok=1")
	}
	sort.Strings(expected)
	checkOutcomes(t, q.Service.DB, strings.Join(expected, ","))
	if a, e := q.Service.DB.VerifyAudit(ctx); e != nil || a.Events != 25 {
		t.Fatal(a, e)
	}
}
func TestContractReject(t *testing.T) {
	q := contractFixture(t)
	ctx := context.Background()
	p := Principal{"one", "client", []string{"cases:write"}}
	prefix := `{"project_id":"one","title":"test","objective":"a","request_key":"k"`
	for _, tail := range []string{`,"client":"other"}`, `,"Title":"other"}`, `,"title":"other"}`, `,"acceptance":null}`, `,"acceptance":1}`, `,"acceptance":"\udabc"}`, `}{}`, `,"acceptance":"` + strings.Repeat("x", 65536) + `"}`} {
		if b, e := q.CallTool(ctx, p, "register_case", []byte(prefix+tail)); e != ErrArguments || b != nil {
			t.Fatal("ambiguous input", e)
		}
	}
	for _, name := range []string{"register_case", "request_pc_task", "get_job", "unknown", "resume_case"} {
		if b, e := q.CallTool(ctx, p, name, []byte(`{"project_id":"one"}`)); e != ErrArguments || b != nil {
			t.Fatal(name, e)
		}
	}
	if h, e := q.Service.DB.VerifyAudit(ctx); e != nil || h.Events != 0 {
		t.Fatal(h, e)
	}
	if b, e := q.CallTool(ctx, controller, "register_case", []byte(prefix+"}")); e != ErrDenied || b != nil {
		t.Fatal("ACL", e)
	}
	if r, e := q.Service.DB.CheckBindings(ctx); e != nil || r.Pending != 0 {
		t.Fatal("unexpected mutation")
	}
}
