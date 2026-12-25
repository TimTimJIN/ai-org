package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

type remoteFixture struct {
	*factorFixture
	server *Remote
}

func newRemote(t *testing.T) remoteFixture {
	t.Helper()
	x := newFactor(t)
	h, err := NewRemote(x.Approvals, x.card, func(_ context.Context, token string) (Principal, bool) {
		return map[string]Principal{"good": x.owner, "stranger": {"one", "other", baseScopes}}[token], token == "good" || token == "stranger"
	})
	if err != nil {
		t.Fatal(err)
	}
	return remoteFixture{x, h}
}

func (f remoteFixture) send(method, path, body string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:8766"+path, strings.NewReader(body))
	r.Header = http.Header{"Authorization": {"Bearer good"}, "Content-Type": {"application/json"}, "Accept": {"application/json, text/event-stream"}}
	for i := 0; i+1 < len(header); i += 2 {
		if r.Header.Del(header[i]); header[i+1] != "" {
			r.Header.Set(header[i], header[i+1])
		}
		if header[i] == "Host" {
			r.Host = header[i+1]
		}
	}
	w := httptest.NewRecorder()
	f.server.ServeHTTP(w, r)
	return w
}

type toolReply struct {
	Error   bool `json:"isError"`
	Content []struct{ Type, Text string }
	Meta    struct{ Review string } `json:"_meta"`
}

func (f remoteFixture) rpc(method string, params any, into any) int {
	f.t.Helper()
	w := f.send("POST", remotePath, encode(map[string]any{"jsonrpc": "2.0", "id": 7, "method": method, "params": params}))
	var r struct {
		ID     int
		Result json.RawMessage
		Error  struct{ Code int }
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.ID != 7 || r.Error.Code == 0 && json.Unmarshal(r.Result, into) != nil {
		f.t.Fatal(method, w.Code, w.Body)
	}
	return r.Error.Code
}

func (f remoteFixture) tool(name string, arguments any) toolReply {
	f.t.Helper()
	var r toolReply
	if code := f.rpc("tools/call", map[string]any{"name": name, "arguments": arguments, "_meta": map[string]any{"progressToken": 1}}, &r); code != 0 || len(r.Content) != 1 || r.Content[0].Type != "text" {
		f.t.Fatal(name, code, r)
	}
	return r
}

func TestRemoteApproval(t *testing.T) {
	f := newRemote(t)
	a := map[string]any{"project_id": "one", "case_id": f.ask.Case, "operation": "excel", "task": f.ask.Task, "request_key": "first"}
	r := f.tool("request_pc_task", a)
	var p Proposal
	if r.Error || json.Unmarshal([]byte(r.Content[0].Text), &p) != nil || p.Status != "pending_approval" || !strings.Contains(r.Meta.Review, p.Code) {
		t.Fatal(r)
	}
	f.holds("nothing queued", "NOT EXISTS(SELECT 1 FROM jobs)")
	sealed := f.seal(f.proof(r.Meta.Review))
	if r = f.tool(sealedTool, map[string]any{"sealed": sealed}); r.Error || !strings.Contains(r.Content[0].Text, `"queued"`) {
		t.Fatal(r)
	}
	if r = f.tool("request_pc_task", a); r.Error || !strings.Contains(r.Content[0].Text, "job_id") || r.Meta.Review != "" {
		t.Error(r)
	}
	f.change("UPDATE jobs SET status='completed'")
	// Research never goes past the owner either.
	r = f.tool("request_research", map[string]any{"project_id": "one", "case_id": f.ask.Case, "task": "調べる", "request_key": "study"})
	if r.Error || !strings.Contains(r.Content[0].Text, "pending_approval") || !strings.Contains(r.Meta.Review, "• claude") {
		t.Error(r)
	}
	f.holds("one job", "(SELECT count(*) FROM jobs)=1")
	if r = f.tool("list_cases", map[string]any{"project_id": "one"}); r.Error || !strings.Contains(r.Content[0].Text, f.ask.Case) {
		t.Error(r)
	}
	if r = f.tool("list_cases", map[string]any{"project_id": "two"}); !r.Error || !strings.HasSuffix(r.Content[0].Text, "Access denied") {
		t.Error(r)
	}
	delete(a, "operation")
	for name, arguments := range map[string]any{"nope": a, "request_pc_task": a, sealedTool: map[string]any{}, "request_research": map[string]any{"project_id": "one", "extra": "x"}, "get_job": []int{}} {
		if r = f.tool(name, arguments); !r.Error || !strings.Contains(r.Content[0].Text, "Invalid arguments") {
			t.Error(name, r)
		}
	}
	a["operation"] = ""
	if r = f.tool("request_pc_task", a); !r.Error {
		t.Error(r)
	}
	a["operation"], a["request_key"], a["task"] = "excel", "other", "private words"
	if r = f.tool("request_pc_task", a); !r.Error || strings.Contains(r.Content[0].Text, "private") || r.Meta.Review != "" {
		t.Error(r)
	}
}

func TestRemoteProtocol(t *testing.T) {
	f := newRemote(t)
	for asked, want := range map[string]string{"2024-11-05": "2024-11-05", "2025-11-25": "2025-11-25", "2031-01-01": "2025-11-25"} {
		var r struct {
			ProtocolVersion, Instructions string
			ServerInfo                    struct{ Name string }
		}
		if code := f.rpc("initialize", map[string]any{"protocolVersion": asked, "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "x", "version": "1"}, "later": 1}, &r); code != 0 || r.ProtocolVersion != want || r.ServerInfo.Name != "ai-org Remote" || !strings.HasPrefix(r.Instructions, "Use project_id=one. For pending requests show the approval widget.") {
			t.Error(asked, r)
		}
	}
	var list struct{ Tools []struct{ Name string } }
	f.rpc("tools/list", map[string]any{"cursor": "x"}, &list)
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	want := []string{sealedTool, "request_pc_task"}
	for _, tool := range ToolContracts() {
		want = append(want, tool.Name)
	}
	slices.Sort(names)
	slices.Sort(want)
	if !slices.Equal(names, want) || strings.Contains(encode(f.server.tools), "__CARD__") || !strings.Contains(encode(f.server.tools), f.card.URI) {
		t.Error(names)
	}
	var page struct {
		Contents []struct{ URI, MimeType, Text string }
	}
	if code := f.rpc("resources/read", map[string]any{"uri": f.card.URI}, &page); code != 0 || page.Contents[0].Text != f.card.Card() || page.Contents[0].MimeType != "text/html;profile=mcp-app" {
		t.Error(code)
	}
	var got map[string]any
	for method, code := range map[string]int{"ping": 0, "resources/list": 0, "resources/templates/list": 0, "prompts/list": 0, "foo/bar": -32601, "resources/read": -32602, "initialize": -32602} {
		if c := f.rpc(method, map[string]any{}, &got); c != code {
			t.Error(method, code)
		}
	}
	if c := f.rpc("ping", []int{}, &got); c != -32602 {
		t.Error(got)
	}
	if w := f.send("POST", remotePath, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); w.Code != 202 || w.Body.Len() != 0 {
		t.Error(w.Code, w.Body)
	}
	if w := f.send("POST", remotePath, `{"jsonrpc":"2.0","method":"tools/call","params":{"name":"pause_case","arguments":{"project_id":"one","case_id":"`+f.ask.Case+`"}}}`); w.Code != 202 {
		t.Error(w.Code)
	}
	if st, err := f.m.Status(""); err != nil || st.State != "active" {
		t.Error("a message without an id did something", err)
	}
}

func TestRemoteDoor(t *testing.T) {
	f := newRemote(t)
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	for _, x := range []struct {
		why, method, path, body string
		status                  int
		header                  []string
	}{
		{"fine", "POST", remotePath, ping, 200, nil},
		{"localhost", "POST", remotePath, ping, 200, []string{"Host", "localhost:8766"}},
		{"JSON only", "POST", remotePath, ping, 200, []string{"Accept", "application/json"}},
		{"version", "POST", remotePath, ping, 200, []string{"Mcp-Protocol-Version", "2025-11-25"}},
		{"old version", "POST", remotePath, ping, 400, []string{"Mcp-Protocol-Version", "2020-01-01"}},
		{"other host", "POST", remotePath, ping, 403, []string{"Host", "evil.example"}},
		{"web page", "POST", remotePath, ping, 403, []string{"Origin", "https://evil.example"}},
		{"own page", "POST", remotePath, ping, 403, []string{"Origin", "http://127.0.0.1:8766"}},
		{"no token", "POST", remotePath, ping, 401, []string{"Authorization", ""}},
		{"bad token", "POST", remotePath, ping, 401, []string{"Authorization", "Bearer bad"}},
		{"long token", "POST", remotePath, ping, 401, []string{"Authorization", "Bearer " + strings.Repeat("a", 8192)}},
		{"stream", "GET", remotePath, "", 405, nil},
		{"end", "DELETE", remotePath, "", 405, nil},
		{"text", "POST", remotePath, ping, 415, []string{"Content-Type", "text/plain"}},
		{"accept", "POST", remotePath, ping, 406, []string{"Accept", "text/plain"}},
		{"large", "POST", remotePath, strings.Repeat(" ", 65537), 413, nil},
		{"not JSON", "POST", remotePath, "{", 200, nil},
		{"other issuer", "POST", "/mcp", ping, 404, nil},
		{"sign in", "GET", "/authorize", "", 404, nil},
		{"slash", "POST", remotePath + "/", ping, 404, nil},
		{"encoded", "POST", "/mobile%2Fmcp", ping, 404, nil},
		{"dots", "POST", "/x/../mobile/mcp", ping, 404, nil},
		{"health", "GET", "/health", "", 200, []string{"Authorization", ""}},
		{"health head", "HEAD", "/health", "", 200, nil},
		{"health post", "POST", "/health", "", 405, nil},
		{"metadata", "GET", metadataPath, "", 200, []string{"Authorization", ""}},
	} {
		w := f.send(x.method, x.path, x.body, x.header...)
		if w.Code != x.status || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Error(x.why, w.Code, w.Header())
		}
		if x.status == 401 && !strings.HasSuffix(w.Header().Get("WWW-Authenticate"), `resource_metadata="http://127.0.0.1:8766/.well-known/oauth-protected-resource/mobile/mcp"`) {
			t.Error(x.why, w.Header())
		}
		if x.why == "metadata" && w.Body.String() != `{"authorization_servers":["https://test.invalid.auth0.com/"],"bearer_methods_supported":["header"],"resource":"http://127.0.0.1:8766/mobile/mcp","scopes_supported":["cases:read","cases:write","research:run","artifacts:read","cases:control"]}` {
			t.Error(w.Body)
		}
	}
	// A valid token of somebody else opens nothing.
	w := f.send("POST", remotePath, encode(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "request_pc_task",
		"arguments": map[string]any{"project_id": "one", "case_id": f.ask.Case, "operation": "excel", "task": f.ask.Task, "request_key": "k"}}}), "Authorization", "Bearer stranger")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"isError":true`) {
		t.Error(w.Code, w.Body)
	}
	f.holds("no request", "NOT EXISTS(SELECT 1 FROM oauth WHERE kind='pc_pending')")
	// Callers without a token use up their own quota, not the owner's.
	last := 0
	for range 70 {
		last = f.send("POST", remotePath, ping, "Authorization", "").Code
	}
	if last != 429 || f.send("POST", remotePath, ping).Code != 200 {
		t.Error("quota", last)
	}
	for range cap(f.server.busy) {
		f.server.busy <- struct{}{}
	}
	if w = f.send("POST", remotePath, ping); w.Code != 503 {
		t.Error("all places taken", w.Code)
	}
}

func TestRemoteLocalOnly(t *testing.T) {
	f := newRemote(t)
	verify := func(context.Context, string) (Principal, bool) { return f.owner, true }
	for _, x := range []struct {
		factor *Factor
		verify OfflineVerifier
	}{{nil, verify}, {f.card, nil}} {
		if _, err := NewRemote(f.Approvals, x.factor, x.verify); err == nil {
			t.Error("incomplete")
		}
	}
	f.Config.Authenticator = false
	h, err := NewRemote(f.Approvals, nil, verify)
	if err != nil {
		t.Fatal(err)
	}
	f.server = h
	if text := encode(h.tools); strings.Contains(text, sealedTool) || strings.Contains(text, `"request_research"`) || strings.Contains(text, "_meta") || !strings.Contains(text, "request_pc_task") {
		t.Error(text)
	}
	a := map[string]any{"project_id": "one", "case_id": f.ask.Case, "task": f.ask.Task, "request_key": "k"}
	if r := f.tool("request_research", a); !r.Error {
		t.Error(r)
	}
	if r := f.tool(sealedTool, map[string]any{"sealed": "x"}); !r.Error {
		t.Error(r)
	}
	a["operation"] = "excel"
	if r := f.tool("request_pc_task", a); r.Error || !strings.Contains(r.Content[0].Text, "pending_local_approval") || r.Meta.Review != "" {
		t.Error(r)
	}
	if !strings.Contains(h.instructions(), "Never approve or send codes elsewhere.") {
		t.Error(h.instructions())
	}
	var got map[string]any
	if f.rpc("resources/read", map[string]any{"uri": ""}, &got) != -32602 || f.rpc("resources/list", nil, &got) != 0 || len(got["resources"].([]any)) != 0 {
		t.Error(got)
	}
}

func TestRemoteServe(t *testing.T) {
	f := newRemote(t)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f.server.hosts[0] = l.Addr().String()
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.server.Serve(ctx, l) }()
	client := http.Client{Timeout: 10 * time.Second}
	r, err := client.Get("http://" + l.Addr().String() + "/health")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if string(body) != `{"status":"ok"}` {
		t.Error(string(body))
	}
	if second, err := f.server.Listen(); err == nil {
		second.Close()
		t.Error("two servers on one port")
	}
	stop()
	if err = <-done; err != nil {
		t.Error(err)
	}
	if _, err = client.Get("http://" + l.Addr().String() + "/health"); err == nil {
		t.Error("still answers")
	}
}

// The real check of the token stands behind the door, not a stand-in.
func TestRemoteOwner(t *testing.T) {
	f := newRemote(t)
	verify, err := f.Config.Verifier()
	if err != nil {
		t.Fatal(err)
	}
	if f.server, err = NewRemote(f.Approvals, f.card, verify.Verify); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"good", "a.b.c"} {
		if w := f.send("POST", remotePath, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, "Authorization", "Bearer "+token); w.Code != 401 {
			t.Error(token, w.Code)
		}
	}
}

func TestRemoteQuotas(t *testing.T) {
	f := newRemote(t)
	now := time.Unix(1_800_000_000, 0)
	f.server.guard.now = func() time.Time { return now }
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	served := func(method, path, body, token string) int {
		n := 0
		for range 130 {
			if f.send(method, path, body, "Authorization", token).Code != 429 {
				n++
			}
		}
		return n
	}
	// Each of the three has its own count, whatever the others used up.
	for _, x := range []struct {
		method, path, body, token string
		want                      int
	}{{"POST", remotePath, ping, "Bearer bad", 60}, {"GET", metadataPath, "", "", 60}, {"POST", remotePath, ping, "Bearer good", 120}} {
		if n := served(x.method, x.path, x.body, x.token); n != x.want {
			t.Error(x.path, x.token, n)
		}
	}
	now = now.Add(2 * time.Minute)
	if w := f.send("POST", remotePath, ping); w.Code != 200 {
		t.Error("a minute later", w.Code)
	}
}

func TestRemoteDetails(t *testing.T) {
	f := newRemote(t)
	if _, err := NewRemote(Approvals{Queue: f.Queue}, f.card, f.server.guard.verify); err == nil {
		t.Error("no setup")
	}
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	for _, x := range []struct {
		name   string
		values []string
		status int
	}{
		{"Mcp-Protocol-Version", []string{"2025-06-18", "2025-11-25"}, 400},
		{"Content-Encoding", []string{"gzip"}, 415},
		{"Content-Type", []string{"application/json", "text/plain"}, 415},
		{"Content-Type", []string{"application/json; charset"}, 415},
		{"Authorization", []string{"Bearer good", "Bearer good"}, 401},
	} {
		r := httptest.NewRequest("POST", "http://127.0.0.1:8766"+remotePath, strings.NewReader(ping))
		r.Header = http.Header{"Authorization": {"Bearer good"}, "Content-Type": {"application/json"}, "Accept": {"application/json"}}
		r.Header[x.name] = x.values
		w := httptest.NewRecorder()
		if f.server.ServeHTTP(w, r); w.Code != x.status || (w.Header().Get("WWW-Authenticate") != "") != (x.status == 401) || w.Header().Get("Connection") != "close" {
			t.Error(x.name, x.values, w.Code, w.Header())
		}
	}
	if w := f.send("POST", remotePath, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`); !strings.Contains(w.Body.String(), sealedTool) {
		t.Error(w.Body)
	}
	var got map[string]any
	if f.rpc("resources/list", nil, &got); strings.Contains(encode(got), "<html") || !strings.Contains(encode(got), "approval_card") {
		t.Error("the list carries the page")
	}
	for _, body := range []string{`{"name":"list_cases"}`, `{"name":"list_cases","arguments":null}`} {
		if r := f.send("POST", remotePath, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":`+body+`}`); !strings.Contains(r.Body.String(), "Error executing tool list_cases: Invalid arguments") {
			t.Error(r.Body)
		}
	}
	if r := f.tool("<b>secret</b>", map[string]any{}); !strings.HasPrefix(r.Content[0].Text, "Error executing tool call: ") {
		t.Error(r)
	}
	// Without an operation this would otherwise become research.
	r := f.tool("request_pc_task", map[string]any{"project_id": "one", "case_id": f.ask.Case, "operation": "", "task": "調べる", "request_key": "fresh"})
	if !r.Error || !strings.Contains(r.Content[0].Text, "Invalid arguments") {
		t.Error(r)
	}
	w := f.send("POST", remotePath, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_cases","arguments":{"project_id":"one"}}}`)
	if strings.Contains(w.Body.String(), "_meta") {
		t.Error(w.Body)
	}
	// Without a journal nothing is refused quietly.
	f.server.guard.queue.Service.DB.Path += ".missing"
	f.server.guard.rejections.last = nil
	if w = f.send("POST", remotePath, ping, "Authorization", ""); w.Code != 503 {
		t.Error(w.Code)
	}
}
