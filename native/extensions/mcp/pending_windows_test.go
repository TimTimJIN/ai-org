package mcp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPendingReport(t *testing.T) {
	x := exchangeFixture(t)
	ctx := context.Background()
	db := x.Access.DB
	state := "never-emit-this"
	cap, e := x.Begin(ctx, "client", "local", ConsentRequest{callback, true, challenge(strings.Repeat("x", 48)), x.Access.Resource, nil, &state})
	if e != nil {
		t.Fatal(e)
	}
	svc := CaseService{DB: db, Cases: filepath.Join(filepath.Dir(db.Path), "cases")}
	r, e := svc.Register(ctx, streamUser, "one", RegisterInput{"sample", "test", "", "trial"})
	if e != nil {
		t.Fatal(e)
	}
	report, e := db.Pending(ctx)
	if e != nil || len(report.Connections) != 1 || report.Connections[0].Request != accessProof(cap) || report.Connections[0].Status != "pending" {
		t.Fatal("pending", e)
	}
	raw, _ := json.Marshal(report)
	for _, value := range []string{state, cap, "approval_proof", "code_challenge"} {
		if strings.Contains(string(raw), value) {
			t.Fatal("unexpected field")
		}
	}
	if e = x.ApproveLocal(ctx, accessProof(cap), "one", accessProof("approve:" + cap)[:8], nil); e != nil {
		t.Fatal(e)
	}
	if _, e = svc.Confirm(ctx, streamUser, "one", r.ID); e != nil {
		t.Fatal(e)
	}
	report, e = db.Pending(ctx)
	if e != nil || len(report.Connections) != 1 || report.Connections[0].Status != "approved" || len(report.Registrations) != 1 || report.Registrations[0].Receipt != r {
		t.Fatal("snapshot", e)
	}
	mutateFixture(t, db, "UPDATE oauth SET expires=0 WHERE kind='pending'")
	report, e = db.Pending(ctx)
	if e != nil || len(report.Connections) != 0 || len(report.Registrations) != 1 {
		t.Fatal("expiration", e)
	}
	assertSnapshot(t, db, 0, 1, 6)
}
func TestPendingRegistrations(t *testing.T) {
	db := contractFixture(t).Service.DB
	ctx := context.Background()
	mutateFixture(t, db, `INSERT INTO requests VALUES ('one','task','fp','{"job_id":"skip"}'),('one','first','fp','{"draft_id":"0123456789abcdef0123456789abcdef","status":"pending_local_confirmation","message":"sample"}')`)
	report, e := db.Pending(ctx)
	if e != nil || len(report.Registrations) != 1 || report.Registrations[0].Message != "sample" {
		t.Fatal(e)
	}
	mutateFixture(t, db, `INSERT INTO requests VALUES ('one','last','fp','{"draft_id":"invalid"}')`)
	report, e = db.Pending(ctx)
	if e == nil || len(report.Registrations) != 0 {
		t.Fatal("partial report")
	}
	assertCounts(t, db, "0/0/0/0/0")
}
func TestLegacyPending(t *testing.T) {
	legacy, py := os.Getenv("AI_ORG_TEST_LEGACY_MCP"), os.Getenv("AI_ORG_MCP_PYTHON")
	if legacy == "" {
		t.Skip("optional legacy comparison")
	}
	if !filepath.IsAbs(legacy) || !filepath.IsAbs(py) {
		t.Fatal("absolute paths required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	x := exchangeFixture(t)
	dir := filepath.Dir(x.Access.DB.Path)
	verifier := strings.Repeat("x", 48)
	state := "synthetic"
	cap, e := x.Begin(ctx, "client", "local", ConsentRequest{callback, true, challenge(verifier), x.Access.Resource, nil, &state})
	if e != nil {
		t.Fatal(e)
	}
	const setup = `
import sys
sys.path.insert(0,sys.argv[1])
from oauth import OAuth
from storage import State,digest
from urllib.parse import urlsplit,parse_qs
s=State(sys.argv[2])
o=OAuth(s,{"public_url":"https://probe.invalid","clients":{"client":{"enabled":True,"project":"one","scopes":["cases:read"]}}})
`
	const script = setup + `cap=sys.stdin.read()
assert o.connect(cap)[1] is None
o.approve(digest(cap),"one",digest("approve:"+cap)[:8].upper())
_,uri=o.connect(cap)
params=parse_qs(urlsplit(uri).query)
assert params["state"]==["synthetic"]
sys.stdout.write(params["code"][0])
`
	cmd := exec.CommandContext(ctx, py, "-I", "-B", "-c", script, legacy, dir)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(cap)
	code, e := cmd.Output()
	if e != nil {
		t.Fatal("legacy approval", e)
	}
	defer clear(code)
	pair, e := x.Exchange(ctx, "client", string(code), callback, verifier)
	if e != nil {
		t.Fatal(e)
	}
	if _, ok := x.Access.Verify(ctx, pair.access); !ok {
		t.Fatal("verification")
	}
	assertSnapshot(t, x.Access.DB, 0, 0, 4)
	const reverse = setup + `from types import SimpleNamespace
from mcp.server.auth.provider import AuthorizationParams
p=AuthorizationParams(state="synthetic",scopes=["cases:read"],code_challenge=sys.stdin.read(),redirect_uri="https://probe.invalid/return",redirect_uri_provided_explicitly=True,resource=o.resource)
url=OAuth.authorize.__wrapped__(o,SimpleNamespace(client_id="client"),p)
sys.stdout.write(url.rsplit("/",1)[1])
`
	cmd = exec.CommandContext(ctx, py, "-I", "-B", "-c", reverse, legacy, dir)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(challenge(verifier))
	other, e := cmd.Output()
	if e != nil {
		t.Fatal("legacy request", e)
	}
	defer clear(other)
	cap = string(other)
	if e = x.ApproveLocal(ctx, accessProof(cap), "one", accessProof("approve:" + cap)[:8], nil); e != nil {
		t.Fatal("local approval", e)
	}
	issued, back, e := x.Connect(ctx, cap)
	if e != nil || back == nil || *back != state {
		t.Fatal("state", e)
	}
	if _, e = x.Exchange(ctx, "client", issued, callback, verifier); e != nil {
		t.Fatal("exchange", e)
	}
}
