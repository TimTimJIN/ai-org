package mcp

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func accessFixture(db Store) OfflineAccess {
	return OfflineAccess{db, probeOrigin + "/mcp", map[string]OfflineClient{"client": {Enabled: true, Project: "one", Scopes: []string{"cases:read"}}}}
}

const fixtureRecord = `{"client_id":"client","subject":"one","scopes":["cases:read"],"resource":"https://probe.invalid/mcp","expires_at":2000,"family":"0123456789abcdef0123456789abcdef","family_expires_at":3000,"continuous":false,"pc_operations":[]}`

func TestOfflineAccess(t *testing.T) {
	ctx := context.Background()
	q := contractFixture(t)
	a := accessFixture(q.Service.DB)
	now := int64(1999)
	clock := func() time.Time { return time.Unix(now, 0) }
	set := func(record string) {
		t.Helper()
		if e := a.DB.changeJournal(ctx, func(db connection, _ *os.Root) error {
			return db.rows("INSERT OR REPLACE INTO oauth VALUES('access',?,'client',?,2000)", nil, accessProof("sample"), record)
		}); e != nil {
			t.Fatal(e)
		}
	}
	reject := func(token string) {
		t.Helper()
		if p, ok := a.verifyAt(ctx, token, clock); ok || p.Subject != "" || len(p.Scopes) != 0 {
			t.Fatal("unexpected access")
		}
	}
	set(fixtureRecord)
	p, ok := a.verifyAt(ctx, "sample", clock)
	if !ok || p.Subject != "one" || p.ClientID != "client" || len(p.Scopes) != 1 || p.Scopes[0] != "cases:read" {
		t.Fatal("valid record")
	}
	reject("other")
	reject(strings.Repeat("x", 513))
	now = 2000
	reject("sample")
	now--
	c := a.Clients["client"]
	a.Clients["client"] = OfflineClient{}
	reject("sample")
	a.Clients["client"] = c
	for _, pair := range [][2]string{
		{"one", "two"}, {"cases:read", "cases:write"}, {"probe.invalid", "different.invalid"}, {"2000", "2001"}, {"3000", "1999"},
		{`"client"`, `"other"`}, {`"subject":`, `"subject":"two","subject":`}, {`"one"`, `"\ud800"`}, {`"cases:read"`, ""}, {`"family"`, `"Family"`},
	} {
		set(strings.Replace(fixtureRecord, pair[0], pair[1], 1))
		reject("sample")
	}
	assertSnapshot(t, a.DB, 0, 0, 0)
}

func TestLegacyAccessFixture(t *testing.T) {
	py, legacy := os.Getenv("AI_ORG_MCP_PYTHON"), os.Getenv("AI_ORG_TEST_LEGACY_MCP")
	if legacy == "" {
		t.Skip("optional installed-version comparison")
	}
	if !filepath.IsAbs(py) || !filepath.IsAbs(legacy) {
		t.Fatal("absolute comparison paths required")
	}
	q := contractFixture(t)
	a := accessFixture(q.Service.DB)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const setup = `
import sys
sys.path.insert(0,sys.argv[1])
from oauth import OAuth
from storage import State
s=State(sys.argv[2])
o=OAuth(s,{"public_url":"https://probe.invalid","clients":{"client":{"enabled":True,"project":"one","scopes":["cases:read"]}}})
`
	const script = setup + `with s.connect() as db:
    sample=o.issue(db,"client","one",["cases:read"],"0123456789abcdef0123456789abcdef")
assert o.load("access",sample.access_token)["subject"]=="one"
sys.stdout.write(sample.access_token+"\n"+sample.refresh_token)
`
	cmd := exec.CommandContext(ctx, py, "-I", "-B", "-c", script, legacy, filepath.Dir(a.DB.Path))
	cmd.Dir = filepath.Dir(a.DB.Path)
	sample, err := cmd.Output()
	if err != nil {
		t.Fatal("legacy fixture failed", err)
	}
	defer clear(sample)
	old, refresh, found := bytes.Cut(sample, []byte{10})
	if !found {
		t.Fatal("incomplete pair")
	}
	old = bytes.TrimSuffix(old, []byte{13})
	sample = old
	h, e := q.OfflineHTTP(probeOrigin, a.Verify)
	if e != nil {
		t.Fatal(e)
	}
	req := probeRequest(t, probeOrigin, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_cases","arguments":{"project_id":"one"}}}`)
	req.Header.Set("Authorization", "Bearer "+string(sample))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"structuredContent"`) {
		t.Fatal("compatibility", w.Code)
	}
	assertSnapshot(t, a.DB, 0, 0, 3)
	pair, e := a.Rotate(ctx, "client", string(refresh), nil)
	if e != nil {
		t.Fatal("rotation", e)
	}
	if _, ok := a.Verify(ctx, string(old)); ok {
		t.Fatal("previous access")
	}
	compare := exec.CommandContext(ctx, py, "-I", "-B", "-c", setup+
		"source=sys.stdin.read().splitlines()\nassert o.load('access',source[0])['subject']=='one'\nassert o.load('refresh',source[1])['scopes']==['cases:read']", legacy, filepath.Dir(a.DB.Path))
	compare.Dir = cmd.Dir
	compare.Stdin = strings.NewReader(pair.access + "\n" + pair.refresh)
	if e := compare.Run(); e != nil {
		t.Fatal("legacy rotation", e)
	}
	sample = []byte(pair.access)
	defer clear(sample)
	if e := a.RevokeFamily(ctx, "client", string(sample)); e != nil {
		t.Fatal(e)
	}
	if _, ok := a.Verify(ctx, string(sample)); ok {
		t.Fatal("still active")
	}
	check := exec.CommandContext(ctx, py, "-I", "-B", "-c", setup+
		"assert o.load('access',sys.stdin.read()) is None\nwith s.connect() as db:\n    assert db.execute('SELECT count(*) FROM oauth').fetchone()[0]==0", legacy, filepath.Dir(a.DB.Path))
	check.Dir = cmd.Dir
	check.Stdin = bytes.NewReader(sample)
	if e := check.Run(); e != nil {
		t.Fatal("legacy reopen", e)
	}
	assertSnapshot(t, a.DB, 0, 0, 5)
}
func TestSyntheticJSONRecord(t *testing.T) {
	for _, raw := range []string{`{"title":"試験"}`, `{"title":"\ud83d\ude00"}`, `{"note":"\\ud800"}`} {
		if !validRecord([]byte(raw)) {
			t.Fatal("valid JSON rejected")
		}
	}
	for _, raw := range []string{`{"name":"\udfff"}`, `{"name":"\ud800"}`, `{"a":1}{}`, `{"name":`, string([]byte{34, 255, 34})} {
		if validRecord([]byte(raw)) {
			t.Fatal("invalid JSON accepted")
		}
	}
}
