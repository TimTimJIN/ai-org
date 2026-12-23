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

const callback = "https://probe.invalid/return"

func exchangeFixture(t *testing.T) OfflineExchange {
	return OfflineExchange{accessFixture(contractFixture(t).Service.DB), map[string][]string{"client": {callback}}}
}
func TestCodeExchange(t *testing.T) {
	x := exchangeFixture(t)
	db := x.Access.DB
	ctx := context.Background()
	verifier := strings.Repeat("A", 48)
	b, _ := json.Marshal(map[string]any{"client_id": "client", "subject": "one", "resource": x.Access.Resource, "scopes": []string{"cases:read"}, "expires_at": 4102444800, "redirect_uri": callback, "code_challenge": challenge(verifier)})
	if e := db.changeJournal(ctx, func(c connection, _ *os.Root) error {
		return c.rows("INSERT INTO oauth VALUES('code',?,'client',?,4102444800)", nil, accessProof("fixture"), string(b))
	}); e != nil {
		t.Fatal(e)
	}
	call := func(uri, v string) bool {
		pair, e := x.Exchange(ctx, "client", "fixture", uri, v)
		if e != nil {
			return false
		}
		_, ok := x.Access.Verify(ctx, pair.access)
		return ok
	}
	if call(callback, "bad") || call(callback, strings.Repeat("B", 48)) || call(callback+"/", verifier) {
		t.Fatal("mismatch")
	}
	mutateFixture(t, db, `CREATE TRIGGER stop_issue BEFORE INSERT ON audit BEGIN SELECT RAISE(ABORT,'fixture'); END`)
	if call(callback, verifier) {
		t.Fatal("expected rollback")
	}
	assertCounts(t, db, "1/0/0/0/0")
	mutateFixture(t, db, "DROP TRIGGER stop_issue")
	done := make(chan bool, 2)
	for i := 0; i < 2; i++ {
		go func() { done <- call(callback, verifier) }()
	}
	first, second := <-done, <-done
	if first == second {
		t.Fatal("one use required")
	}
	assertCounts(t, db, "2/0/0/0/0")
	checkOutcomes(t, db, "oauth.issue:ok=1")
}
func TestLegacyCodeExchange(t *testing.T) {
	legacy := os.Getenv("AI_ORG_TEST_LEGACY_MCP")
	if legacy == "" {
		t.Skip("optional installed-version comparison")
	}
	py := os.Getenv("AI_ORG_MCP_PYTHON")
	if !filepath.IsAbs(py) || !filepath.IsAbs(legacy) {
		t.Fatal("absolute comparison paths required")
	}
	x := exchangeFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const setup = `
import sys
sys.path.insert(0,sys.argv[1])
from oauth import OAuth
from storage import State,digest
s=State(sys.argv[2])
o=OAuth(s,{"public_url":"https://probe.invalid","clients":{"client":{"enabled":True,"project":"one","scopes":["cases:read"]}}})
`
	const issue = setup + `
from types import SimpleNamespace
from urllib.parse import urlsplit,parse_qs
from mcp.server.auth.provider import AuthorizationParams
p=AuthorizationParams(state="synthetic",scopes=["cases:read"],code_challenge=sys.stdin.read(),redirect_uri="https://probe.invalid/return",redirect_uri_provided_explicitly=True,resource=o.resource)
url=OAuth.authorize.__wrapped__(o,SimpleNamespace(client_id="client"),p)
cap=url.rsplit("/",1)[1]
assert o.connect(cap)[1] is None
o.approve(digest(cap),"one",digest("approve:"+cap)[:8].upper())
_,uri=o.connect(cap)
sys.stdout.write(parse_qs(urlsplit(uri).query)["code"][0])
`
	dir := filepath.Dir(x.Access.DB.Path)
	cmd := exec.CommandContext(ctx, py, "-I", "-B", "-c", issue, legacy, dir)
	cmd.Dir = dir
	verifier := strings.Repeat("z", 48)
	cmd.Stdin = strings.NewReader(challenge(verifier))
	code, e := cmd.Output()
	if e != nil {
		t.Fatal("legacy handoff", e)
	}
	defer clear(code)
	pair, e := x.Exchange(ctx, "client", string(code), callback, verifier)
	if e != nil {
		t.Fatal("exchange", e)
	}
	check := exec.CommandContext(ctx, py, "-I", "-B", "-c", setup+"assert o.load('access',sys.stdin.read())['subject']=='one'", legacy, dir)
	check.Dir = dir
	check.Stdin = strings.NewReader(pair.access)
	if e := check.Run(); e != nil {
		t.Fatal("reopen", e)
	}
	assertSnapshot(t, x.Access.DB, 0, 0, 4)
}
func TestSingleConsumer(t *testing.T) {
	db := contractFixture(t).Service.DB
	mutateFixture(t, db, "CREATE TABLE delivery(id INTEGER PRIMARY KEY)")
	mutateFixture(t, db, "INSERT INTO delivery VALUES(1)")
	done := make(chan error, 4)
	for i := 0; i < 4; i++ {
		go func() {
			done <- db.changeJournal(context.Background(), func(c connection, _ *os.Root) error {
				if _, e := c.one("SELECT 1 FROM delivery WHERE id=1"); e != nil {
					return e
				}
				return c.rows("DELETE FROM delivery WHERE id=1", nil)
			})
		}()
	}
	successes := 0
	for i := 0; i < 4; i++ {
		if e := <-done; e == nil {
			successes++
		} else if e != ErrUnavailable {
			t.Error(e)
		}
	}
	if successes != 1 {
		t.Fatal(successes)
	}
	if e := withDB(db.Path, readOnly, func(c connection) error { return expectNone(c, "SELECT 1 FROM delivery") }); e != nil {
		t.Fatal(e)
	}
}
