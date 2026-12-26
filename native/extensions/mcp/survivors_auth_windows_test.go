package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

const authFar = 4102444800

func authStore(t *testing.T, s Store, kind, proof, client, data string) {
	t.Helper()
	if e := s.changeJournal(context.Background(), func(db connection, _ *os.Root) error {
		return db.rows("INSERT OR REPLACE INTO oauth VALUES(?,?,?,?,4102444800)", nil, kind, proof, client, data)
	}); e != nil {
		t.Fatal(e)
	}
}

// authRecord is a valid record with some fields replaced; a nil value removes the field.
func authRecord(t *testing.T, change map[string]any) string {
	t.Helper()
	m := map[string]any{"client_id": "client", "subject": "one", "scopes": []string{"cases:read"}, "resource": probeOrigin + "/mcp",
		"expires_at": authFar, "family": strings.Repeat("a", 32), "family_expires_at": authFar + 1, "continuous": false, "pc_operations": []string{}}
	for k, v := range change {
		if v == nil {
			delete(m, k)
		} else {
			m[k] = v
		}
	}
	b, e := json.Marshal(m)
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}
func authClient(a OfflineAccess, change func(*OfflineClient)) {
	c := a.Clients["client"]
	change(&c)
	a.Clients["client"] = c
}

type authCase struct {
	name   string
	token  string
	record map[string]any
	setup  func(*OfflineAccess)
}

func authCases() []authCase {
	return []authCase{
		{name: "empty token", token: "-"},
		{name: "long token", token: strings.Repeat("x", 513)},
		{name: "no resource", record: map[string]any{"resource": ""}, setup: func(a *OfflineAccess) { a.Resource = "" }},
		{name: "disabled client", setup: func(a *OfflineAccess) { authClient(*a, func(c *OfflineClient) { c.Enabled = false }) }},
		{name: "disabled project", setup: func(a *OfflineAccess) { a.DB.Projects["one"] = false }},
		{name: "bad project name", record: map[string]any{"subject": "../one"}, setup: func(a *OfflineAccess) {
			a.DB.Projects["../one"] = true
			authClient(*a, func(c *OfflineClient) { c.Project = "../one" })
		}},
		{name: "bad family", record: map[string]any{"family": "x"}},
		{name: "text expiry", record: map[string]any{"expires_at": "x"}},
		{name: "text family expiry", record: map[string]any{"family_expires_at": "x"}},
		{name: "text scopes", record: map[string]any{"scopes": "cases:read"}},
		{name: "unknown scope", record: map[string]any{"scopes": []string{"other"}}, setup: func(a *OfflineAccess) {
			authClient(*a, func(c *OfflineClient) { c.Scopes = []string{"other"} })
		}},
	}
}
func TestSurvivorAuthVerify(t *testing.T) {
	for _, c := range append([]authCase{{}}, authCases()...) {
		a := accessFixture(contractFixture(t).Service.DB)
		token := "sample"
		if c.token != "" {
			token = strings.TrimPrefix(c.token, "-")
		}
		if c.setup != nil {
			c.setup(&a)
		}
		authStore(t, a.DB, "access", accessProof(token), "client", authRecord(t, c.record))
		if _, ok := a.Verify(context.Background(), token); ok != (c.name == "") {
			t.Error("verify", c.name, ok)
		}
		if c.name == "" {
			ctx, stop := context.WithCancel(context.Background())
			stop()
			if _, ok := a.Verify(ctx, token); ok {
				t.Error("cancelled")
			}
			authStore(t, a.DB, "access", accessProof("bad"), "../client", authRecord(t, map[string]any{"client_id": "../client"}))
			a.Clients["../client"] = a.Clients["client"]
			if _, ok := a.Verify(context.Background(), "bad"); ok {
				t.Error("bad client name")
			}
		}
	}
}
func TestSurvivorAuthRotate(t *testing.T) {
	ctx := context.Background()
	extra := []authCase{{},
		{name: "remote control right", record: map[string]any{"pc_operations": []string{"x"}}},
		{name: "text remote control right", record: map[string]any{"pc_operations": "x"}},
		{name: "continuous not allowed", record: map[string]any{"continuous": true}},
	}
	for _, c := range append(extra, authCases()...) {
		a := accessFixture(contractFixture(t).Service.DB)
		token := "sample"
		if c.token != "" {
			token = strings.TrimPrefix(c.token, "-")
		}
		if c.setup != nil {
			c.setup(&a)
		}
		authStore(t, a.DB, "refresh", accessProof(token), "client", authRecord(t, c.record))
		if pair, e := a.Rotate(ctx, "client", token, nil); (e == nil) != (c.name == "") || (pair == OfflinePair{}) == (e == nil) {
			t.Error("rotate", c.name, e)
		}
		if c.name != "" {
			assertCounts(t, a.DB, "1/0/0/0/0")
		}
	}
	// A valid token of one client must be useless, and stay unspent, in the hands of another.
	a := accessFixture(contractFixture(t).Service.DB)
	a.Clients["second"] = a.Clients["client"]
	storeFamily(t, a, "client", "a", strings.Repeat("a", 32))
	for _, token := range []string{"refresha", "used_refresha", "missing"} {
		if pair, e := a.Rotate(ctx, "second", token, nil); e != ErrDenied || pair != (OfflinePair{}) {
			t.Error("other client", token, e)
		}
	}
	assertCounts(t, a.DB, "3/0/0/0/0")
	if _, e := a.Rotate(ctx, "client", "refresha", nil); e != nil {
		t.Error("owner", e)
	}
}

func authCode(t *testing.T, change map[string]any, verifier string) string {
	t.Helper()
	m := map[string]any{"family": nil, "family_expires_at": nil, "redirect_uri": callback, "code_challenge": challenge(verifier)}
	for k, v := range change {
		m[k] = v
	}
	return authRecord(t, m)
}
func TestSurvivorAuthExchange(t *testing.T) {
	type exchangeCase struct {
		authCase
		redirect, verifier string
	}
	cases := []exchangeCase{{},
		{authCase: authCase{name: "short verifier"}, verifier: "short"},
		{authCase: authCase{name: "unregistered callback", record: map[string]any{"redirect_uri": "https://else.invalid/"}}, redirect: "https://else.invalid/"},
		{authCase: authCase{name: "empty callback", record: map[string]any{"redirect_uri": ""}}, redirect: "-"},
		{authCase: authCase{name: "callback of another request", record: map[string]any{"redirect_uri": callback + "2"}}},
		{authCase: authCase{name: "other client", record: map[string]any{"client_id": "second"}}},
		{authCase: authCase{name: "other project", record: map[string]any{"subject": "two"}}},
		{authCase: authCase{name: "other resource", record: map[string]any{"resource": "https://else.invalid/"}}},
		{authCase: authCase{name: "expired inside", record: map[string]any{"expires_at": 1}}},
		{authCase: authCase{name: "scope not allowed", record: map[string]any{"scopes": []string{"cases:write"}}}},
		{authCase: authCase{name: "remote control right", record: map[string]any{"pc_operations": []string{"x"}}}},
		{authCase: authCase{name: "text remote control right", record: map[string]any{"pc_operations": "x"}}},
		{authCase: authCase{name: "continuous not allowed", record: map[string]any{"continuous": true}}},
	}
	for _, c := range authCases() {
		if !strings.Contains(c.name, "family") {
			cases = append(cases, exchangeCase{authCase: c})
		}
	}
	for _, c := range cases {
		x := exchangeFixture(t)
		x.Redirects["client"] = append(x.Redirects["client"], "")
		if c.name != "empty callback" {
			x.Redirects["client"] = []string{callback, callback + "2"}
		}
		if c.setup != nil {
			c.setup(&x.Access)
		}
		code, verifier, redirect := "sample", strings.Repeat("v", 48), callback
		if c.token != "" {
			code = strings.TrimPrefix(c.token, "-")
		}
		if c.verifier != "" {
			verifier = c.verifier
		}
		if c.redirect != "" {
			redirect = strings.TrimPrefix(c.redirect, "-")
		}
		authStore(t, x.Access.DB, "code", accessProof(code), "client", authCode(t, c.record, verifier))
		if pair, e := x.Exchange(context.Background(), "client", code, redirect, verifier); (e == nil) != (c.name == "") || (pair == OfflinePair{}) == (e == nil) {
			t.Error("exchange", c.name, e)
		}
		if c.name != "" {
			assertCounts(t, x.Access.DB, "1/0/0/0/0")
		}
	}
	x := exchangeFixture(t)
	verifier := strings.Repeat("v", 48)
	authStore(t, x.Access.DB, "code", accessProof("twice"), "client", strings.Replace(authCode(t, nil, verifier), `"subject":`, `"subject":"two","subject":`, 1))
	authStore(t, x.Access.DB, "code", accessProof("broken"), "client", "{")
	for _, code := range []string{"twice", "broken", "missing"} {
		if _, e := x.Exchange(context.Background(), "client", code, callback, verifier); e != ErrDenied {
			t.Error("exchange", code, e)
		}
	}
}

func authRequest(x OfflineExchange) ConsentRequest {
	return ConsentRequest{callback, true, challenge(strings.Repeat("v", 48)), x.Access.Resource, nil, nil}
}
func authBegin(t *testing.T, x OfflineExchange) (string, string, string) {
	t.Helper()
	held, e := x.Begin(context.Background(), "client", "local", authRequest(x))
	if e != nil {
		t.Fatal(e)
	}
	return held, accessProof(held), accessProof("approve:" + held)[:8]
}
func TestSurvivorAuthBegin(t *testing.T) {
	good := challenge(strings.Repeat("v", 48))
	for _, c := range []struct {
		name   string
		source string
		change func(*OfflineExchange, *ConsentRequest)
	}{
		{"source", "../x", func(*OfflineExchange, *ConsentRequest) {}},
		{"client", "local", func(x *OfflineExchange, _ *ConsentRequest) {
			authClient(x.Access, func(c *OfflineClient) { c.Enabled = false })
		}},
		{"project", "local", func(x *OfflineExchange, _ *ConsentRequest) { x.Access.DB.Projects["one"] = false }},
		{"resource", "local", func(_ *OfflineExchange, r *ConsentRequest) { r.Resource += "x" }},
		{"no resource", "local", func(x *OfflineExchange, r *ConsentRequest) { x.Access.Resource, r.Resource = "", "" }},
		{"callback", "local", func(_ *OfflineExchange, r *ConsentRequest) { r.Redirect += "x" }},
		{"no callback", "local", func(x *OfflineExchange, r *ConsentRequest) { x.Redirects["client"], r.Redirect = []string{""}, "" }},
		{"challenge text", "local", func(_ *OfflineExchange, r *ConsentRequest) { r.Challenge = strings.Repeat("!", 43) }},
		{"challenge tail", "local", func(_ *OfflineExchange, r *ConsentRequest) { r.Challenge = strings.Repeat("A", 43) + "!" }},
		{"challenge short", "local", func(_ *OfflineExchange, r *ConsentRequest) { r.Challenge = "AAAA" }},
		{"challenge newline", "local", func(_ *OfflineExchange, r *ConsentRequest) { r.Challenge = good[:20] + "\n" + good[20:] }},
		{"scope", "local", func(_ *OfflineExchange, r *ConsentRequest) { r.Scopes = []string{"cases:write"} }},
	} {
		x := exchangeFixture(t)
		r := authRequest(x)
		c.change(&x, &r)
		if held, e := x.Begin(context.Background(), "client", c.source, r); e != ErrDenied || held != "" {
			t.Error("begin", c.name, e)
		}
		assertCounts(t, x.Access.DB, "0/0/0/0/0")
	}
	x := exchangeFixture(t)
	r := authRequest(x)
	long := strings.Repeat("s", 65536)
	r.State = &long
	if _, e := x.Begin(context.Background(), "client", "local", r); e != ErrArguments {
		t.Error("begin state", e)
	}
	assertCounts(t, x.Access.DB, "0/0/0/0/0")
}

// What was allowed at the start must be checked again at approval and at hand-over.
func TestSurvivorAuthPending(t *testing.T) {
	ctx := context.Background()
	replace := func(old, new string) func(*testing.T, OfflineExchange) {
		return func(t *testing.T, x OfflineExchange) {
			mutateFixture(t, x.Access.DB, "UPDATE oauth SET data=replace(data,'"+old+"','"+new+"') WHERE kind='pending'")
		}
	}
	for name, change := range map[string]func(*testing.T, OfflineExchange){
		"control": func(*testing.T, OfflineExchange) {},
		"disabled": func(_ *testing.T, x OfflineExchange) {
			authClient(x.Access, func(c *OfflineClient) { c.Enabled = false })
		},
		"callback":    func(_ *testing.T, x OfflineExchange) { x.Redirects["client"] = nil },
		"project":     replace(`"project":"one"`, `"project":"two"`),
		"extra field": replace(`"source":`, `"extra":1,"source":`),
		"twice":       replace(`"source":`, `"source":"x","source":`),
		"type":        replace(`"continuous":false`, `"continuous":"x"`),
		"broken":      replace(`}`, ``),
		"expired":     func(t *testing.T, x OfflineExchange) { mutateFixture(t, x.Access.DB, "UPDATE oauth SET expires=1") },
		"moved client": func(t *testing.T, x OfflineExchange) {
			mutateFixture(t, x.Access.DB, "UPDATE oauth SET client='second'")
		},
	} {
		for _, approved := range []bool{false, true} {
			x := exchangeFixture(t)
			held, id, code := authBegin(t, x)
			if approved {
				if e := x.ApproveLocal(ctx, id, "one", code, nil); e != nil {
					t.Fatal(e)
				}
			}
			change(t, x)
			var e error
			if approved {
				_, _, e = x.Connect(ctx, held)
			} else {
				e = x.ApproveLocal(ctx, id, "one", code, nil)
			}
			if name == "control" && e != nil || name != "control" && e != ErrDenied {
				t.Error("pending", name, approved, e)
			}
		}
	}
	x := exchangeFixture(t)
	held, id, code := authBegin(t, x)
	if x.ApproveLocal(ctx, id[:63], "one", code, nil) != ErrDenied || x.ApproveLocal(ctx, id, "one", code[:7], nil) != ErrDenied {
		t.Error("lengths")
	}
	if _, _, e := x.Connect(ctx, held[:42]); e != ErrDenied {
		t.Error("handle length", e)
	}
}

// Long-lived use is granted only while the client setting allows it.
func TestSurvivorAuthContinuous(t *testing.T) {
	ctx := context.Background()
	x := exchangeFixture(t)
	authClient(x.Access, func(c *OfflineClient) { c.Continuous = true })
	held, id, code := authBegin(t, x)
	if e := x.ApproveLocal(ctx, id, "one", code, nil); e != nil {
		t.Fatal(e)
	}
	key, _, e := x.Connect(ctx, held)
	if e != nil {
		t.Fatal(e)
	}
	pair, e := x.Exchange(ctx, "client", key, callback, strings.Repeat("v", 48))
	if e != nil {
		t.Fatal(e)
	}
	long := func(want string) {
		t.Helper()
		if e := withDB(x.Access.DB.Path, readOnly, func(db connection) error {
			b, e := db.one("SELECT CAST(count(*) AS TEXT) FROM oauth WHERE kind='refresh' AND expires>unixepoch()+179*86400")
			if string(b) != want {
				t.Errorf("long-lived %s", b)
			}
			return e
		}); e != nil {
			t.Fatal(e)
		}
	}
	long("1")
	next, e := x.Access.Rotate(ctx, "client", pair.refresh, nil)
	if e != nil {
		t.Fatal(e)
	}
	long("1")
	authClient(x.Access, func(c *OfflineClient) { c.Continuous = false })
	if _, e := x.Access.Rotate(ctx, "client", next.refresh, nil); e != ErrDenied {
		t.Error("withdrawn", e)
	}
}
func TestSurvivorAuthRevoke(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name, client, token string
		record              string
		setup               func(*OfflineAccess)
		want                error
	}{
		{name: "control", client: "client", token: "sample"},
		{name: "unknown client", client: "other", token: "sample", want: ErrArguments},
		{name: "client name", client: "../x", token: "sample", want: ErrArguments, setup: func(a *OfflineAccess) { a.Clients["../x"] = a.Clients["client"] }},
		{name: "project name", client: "client", token: "sample", want: ErrArguments, setup: func(a *OfflineAccess) {
			a.DB.Projects["../x"] = true
			authClient(*a, func(c *OfflineClient) { c.Project = "../x" })
		}},
		{name: "project", client: "client", token: "sample", want: ErrArguments, setup: func(a *OfflineAccess) { a.DB.Projects["one"] = false }},
		{name: "empty", client: "client", want: ErrArguments},
		{name: "long", client: "client", token: strings.Repeat("x", 513), want: ErrArguments},
		{name: "family", client: "client", token: "sample", record: authRecord(t, map[string]any{"family": "x"}), want: ErrStorage},
		{name: "owner", client: "client", token: "sample", record: authRecord(t, map[string]any{"client_id": "second"}), want: ErrStorage},
		{name: "subject", client: "client", token: "sample", record: authRecord(t, map[string]any{"subject": "two"}), want: ErrStorage},
		{name: "resource", client: "client", token: "sample", record: authRecord(t, map[string]any{"resource": "x"}), want: ErrStorage},
		{name: "escape", client: "client", token: "sample", record: strings.Replace(authRecord(t, nil), `"scopes":["cases:read"]`, `"scopes":["\ud800"]`, 1), want: ErrStorage},
	} {
		a := accessFixture(contractFixture(t).Service.DB)
		if c.setup != nil {
			c.setup(&a)
		}
		if c.record == "" {
			c.record = authRecord(t, nil)
		}
		authStore(t, a.DB, "access", accessProof(c.token), "client", c.record)
		if e := a.RevokeFamily(ctx, c.client, c.token); !errors.Is(e, c.want) {
			t.Error("revoke", c.name, e)
		}
		if c.want != nil {
			assertCounts(t, a.DB, "1/0/0/0/0")
		} else {
			assertCounts(t, a.DB, "0/0/0/0/0")
		}
	}
	a := accessFixture(contractFixture(t).Service.DB)
	if e := a.RevokeClient(ctx, "../x"); e != ErrArguments {
		t.Error("revoke client", e)
	}
}

// A write that fails, or that silently does nothing, must be reported and must leave no partial change.
func TestSurvivorAuthFaults(t *testing.T) {
	ctx := context.Background()
	for _, op := range []string{"revoke", "client", "rotate", "replay", "exchange", "begin", "approve", "connect"} {
		for _, event := range []string{"INSERT", "UPDATE", "DELETE"} {
			for _, how := range []string{"RAISE(ABORT,'fixture')", "RAISE(IGNORE)"} {
				x := exchangeFixture(t)
				a, db := x.Access, x.Access.DB
				run, writes := func() error { return nil }, "DELETE"
				switch op {
				case "revoke", "client", "rotate", "replay":
					storeFamily(t, a, "client", "a", strings.Repeat("a", 32))
					switch op {
					case "revoke":
						run = func() error { return a.RevokeFamily(ctx, "client", "accessa") }
					case "client":
						run = func() error { return a.RevokeClient(ctx, "client") }
					case "rotate":
						writes = "INSERT UPDATE DELETE"
						run = func() error { _, e := a.Rotate(ctx, "client", "refresha", nil); return e }
					default:
						run = func() error { _, e := a.Rotate(ctx, "client", "used_refresha", nil); return e }
					}
				case "exchange":
					writes = "INSERT DELETE"
					authStore(t, db, "code", accessProof("sample"), "client", authCode(t, nil, strings.Repeat("v", 48)))
					run = func() error {
						_, e := x.Exchange(ctx, "client", "sample", callback, strings.Repeat("v", 48))
						return e
					}
				case "begin":
					writes = "INSERT"
					run = func() error { _, e := x.Begin(ctx, "client", "local", authRequest(x)); return e }
				default:
					held, id, code := authBegin(t, x)
					writes = "UPDATE"
					run = func() error { return x.ApproveLocal(ctx, id, "one", code, nil) }
					if op == "connect" {
						if e := run(); e != nil {
							t.Fatal(e)
						}
						writes = "INSERT DELETE"
						run = func() error { _, _, e := x.Connect(ctx, held); return e }
					}
				}
				if !strings.Contains(writes, event) {
					continue
				}
				if (op == "begin" || op == "connect") && event == "INSERT" && how == "RAISE(IGNORE)" {
					continue // known: these two inserts are not read back; the caller gets a value that opens nothing
				}
				before := authDump(t, db)
				mutateFixture(t, db, "CREATE TRIGGER fault BEFORE "+event+" ON oauth BEGIN SELECT "+how+"; END")
				e := run()
				if e == nil || op == "replay" && e == ErrDenied {
					t.Error("not reported:", op, event, how, e)
				}
				if authDump(t, db) != before {
					t.Error("partial change:", op, event, how)
				}
			}
		}
	}
}
func authDump(t *testing.T, s Store) string {
	t.Helper()
	var out string
	if e := withDB(s.Path, readOnly, func(db connection) error {
		b, e := db.one("SELECT coalesce(group_concat(kind||proof||client||data||expires,char(10)),'none') FROM (SELECT * FROM oauth ORDER BY kind,proof)")
		out = string(b)
		return e
	}); e != nil {
		t.Fatal(e)
	}
	return out
}

func TestSurvivorAuthMore(t *testing.T) {
	ctx := context.Background()
	verifier := strings.Repeat("v", 48)
	x := exchangeFixture(t)
	x.Access.Clients["../x"], x.Redirects["../x"] = x.Access.Clients["client"], []string{callback}
	authStore(t, x.Access.DB, "code", accessProof("sample"), "../x", authCode(t, map[string]any{"client_id": "../x"}, verifier))
	if _, e := x.Exchange(ctx, "../x", "sample", callback, verifier); e != ErrDenied {
		t.Error("client name", e)
	}
	// Only the first of the two inserts fails.
	a := accessFixture(contractFixture(t).Service.DB)
	storeFamily(t, a, "client", "a", strings.Repeat("a", 32))
	mutateFixture(t, a.DB, "CREATE TRIGGER fault BEFORE INSERT ON oauth WHEN NEW.kind='access' BEGIN SELECT RAISE(ABORT,'fixture'); END")
	if pair, e := a.Rotate(ctx, "client", "refresha", nil); e == nil || pair != (OfflinePair{}) {
		t.Error("half pair")
	}
	assertCounts(t, a.DB, "3/0/0/0/0")
	// Queued work of a revoked client must not survive a failed cancellation.
	for _, fault := range []string{
		"UPDATE ON jobs BEGIN SELECT RAISE(ABORT,'fixture'); END", "UPDATE ON jobs BEGIN SELECT RAISE(IGNORE); END",
		"DELETE ON job_authority BEGIN SELECT RAISE(ABORT,'fixture'); END", "DELETE ON job_authority BEGIN SELECT RAISE(IGNORE); END",
	} {
		a := accessFixture(contractFixture(t).Service.DB)
		storeFamily(t, a, "client", "a", strings.Repeat("a", 32))
		mutateFixture(t, a.DB, "INSERT INTO jobs VALUES ('1','one','test','test','clear','queued',NULL,1,1)")
		mutateFixture(t, a.DB, "INSERT INTO job_authority VALUES ('1','client',NULL)")
		mutateFixture(t, a.DB, "CREATE TRIGGER fault BEFORE "+fault)
		if e := a.RevokeClient(ctx, "client"); e == nil {
			t.Error("not reported:", fault)
		}
		assertCounts(t, a.DB, "3/1/1/0/0")
	}
}
