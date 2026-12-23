package mcp

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const initRPC = `{"jsonrpc":"2.0","id":"init","method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"probe","version":"1"}}}`
const readyRPC = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
const callRPC = `{"jsonrpc":"2.0","id":9007199254740993,"method":"tools/call","params":{"name":"register_case","arguments":{"project_id":"one","title":"test","objective":"example","request_key":"key"}}}`

func checkRPC(t *testing.T, s *OfflineSession, raw string, code int) fields {
	t.Helper()
	b := s.Handle(context.Background(), []byte(raw))
	if code == 1 {
		if b != nil {
			t.Fatal(string(b))
		}
		return nil
	}
	var r struct{ Error *struct{ Code int } }
	if json.Unmarshal(b, &r) != nil {
		t.Fatal("bad response")
	}
	f := object(b)
	if f.str("jsonrpc") != "2.0" || f["id"] == nil {
		t.Fatal(string(b))
	}
	if code != 0 {
		if r.Error == nil || r.Error.Code != code || f["result"] != nil {
			t.Fatal(string(b))
		}
	} else if r.Error != nil || f["result"] == nil {
		t.Fatal(string(b))
	}
	return f
}
func TestRPCWorkflow(t *testing.T) {
	q := contractFixture(t)
	p := Principal{"one", "client", []string{"cases:write", "cases:read"}}
	s := q.OfflineSession(p)
	p.Scopes[0] = ""
	checkRPC(t, s, readyRPC, 1)
	checkRPC(t, s, callRPC, -32002)
	f := checkRPC(t, s, initRPC, 0)
	if f.str("id") != "init" || object(f["result"]).str("protocolVersion") != "2025-06-18" {
		t.Fatal("initialize")
	}
	checkRPC(t, s, callRPC, -32002)
	checkRPC(t, s, readyRPC, 1)
	checkRPC(t, s, initRPC, -32602)
	checkRPC(t, s, `{"jsonrpc":"2.0","method":"ping","id":0}`, 0)
	checkRPC(t, s, `{"jsonrpc":"2.0","method":"unsupported","id":1}`, -32601)
	list := checkRPC(t, s, `{"jsonrpc":"2.0","method":"tools/list","id":2,"params":{}}`, 0)
	var names []ToolContract
	if json.Unmarshal(object(list["result"])["tools"], &names) != nil || len(names) != 11 {
		t.Fatal("tools")
	}
	reply := checkRPC(t, s, callRPC, 0)
	result := object(reply["result"])
	var c []map[string]string
	if string(reply["id"]) != "9007199254740993" || json.Unmarshal(result["content"], &c) != nil || len(c) != 1 || c[0]["text"] != string(result["structuredContent"]) || object(result["structuredContent"]).str("draft_id") == "" {
		t.Fatal("tool response")
	}
}
func TestRPCRefusal(t *testing.T) {
	q := contractFixture(t)
	s := q.OfflineSession(Principal{"one", "client", []string{"cases:write"}})
	checkRPC(t, s, initRPC, 0)
	checkRPC(t, s, readyRPC, 1)
	edit := func(a, b string) string { return strings.Replace(callRPC, a, b, 1) }
	checkRPC(t, s, edit(`"id":9007199254740993,`, ""), 1)
	for _, v := range []string{callRPC + "{}", strings.Repeat(" ", 131073), edit("test", `\udfff`)} {
		checkRPC(t, s, v, -32700)
	}
	for _, v := range []string{edit("9007199254740993", "null"), edit("9007199254740993", "1.1"), edit(`"id":`, `"id":1,"id":`), edit("id", "Id"), "[]"} {
		checkRPC(t, s, v, -32600)
	}
	for _, v := range []string{edit("register_case", "unknown"), edit(`"name":`, `"name":"x","name":`), edit(`"title":`, `"title":"x","title":`), edit(`"name":`, `"principal":"a","name":`)} {
		checkRPC(t, s, v, -32602)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !strings.Contains(string(s.Handle(ctx, []byte(callRPC))), "-32603") {
		t.Fatal("canceled")
	}
	db := q.Service.DB
	if a, e := db.VerifyAudit(context.Background()); e != nil || a.Events != 0 {
		t.Fatal(a, e)
	}
	denied := q.OfflineSession(Principal{"one", "client", nil})
	checkRPC(t, denied, initRPC, 0)
	checkRPC(t, denied, readyRPC, 1)
	r := checkRPC(t, denied, callRPC, 0)
	if string(object(r["result"])["isError"]) != "true" || strings.Contains(string(r["result"]), "example") {
		t.Fatal("refusal")
	}
	if a, e := db.VerifyAudit(context.Background()); e != nil || a.Events != 1 {
		t.Fatal(a, e)
	}
	if b, e := db.CheckBindings(context.Background()); e != nil || b.Pending != 0 {
		t.Fatal(b, e)
	}
	checkOutcomes(t, db, "acl:denied=1")
}
func checkOutcomes(t *testing.T, s Store, want string) {
	t.Helper()
	err := s.changeJournal(context.Background(), func(db connection, _ *os.Root) error {
		b, e := db.one("SELECT group_concat(k, ',') FROM (SELECT action||':'||outcome||'='||count(*) AS k FROM audit GROUP BY action,outcome ORDER BY action,outcome)")
		if string(b) != want {
			t.Errorf("outcomes %s", b)
		}
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
}
