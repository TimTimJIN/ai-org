package mcp

import (
	"ai-org/native/internal/editing"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type approvalFixture struct {
	Approvals
	t     *testing.T
	owner Principal
	ask   Ask
	m     *editing.Manager
}

func newApproval(t *testing.T) approvalFixture {
	t.Helper()
	q, a, m := researchFixture(t)
	mutateFixture(t, q.Service.DB, "CREATE TABLE IF NOT EXISTS oauth(kind TEXT,proof TEXT,client TEXT,data TEXT,expires REAL,PRIMARY KEY(kind,proof))")
	mutateFixture(t, q.Service.DB, "CREATE TABLE pc_authority(id TEXT PRIMARY KEY,family TEXT NOT NULL)")
	text := strings.NewReplacer(`"project":{`, `"one":{`, `"project":"project"`, `"project":"one"`, `"alpha"`, `"client"`).Replace(configText(`C:\data`))
	c, err := parseConfig([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{filepath.Dir(q.Service.DB.Path), filepath.Dir(q.Service.Cases)} {
		if err := os.WriteFile(filepath.Join(dir, "synthetic.marker"), []byte("temporary-only"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return approvalFixture{NewApprovals(q.Service, c), t, Principal{"one", "client", baseScopes}, Ask{Case: a.Case, Operation: "excel", Key: "first", Task: `[["試験😀"]]`}, m}
}

func (f approvalFixture) propose(a Ask) Proposal {
	f.t.Helper()
	r, err := f.Propose(context.Background(), f.owner, "one", a)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (f approvalFixture) refuse(why string, p Principal, project string, a Ask) {
	f.t.Helper()
	if r, err := f.Propose(context.Background(), p, project, a); err == nil || r != (Proposal{}) {
		f.t.Error("accepted", why)
	}
}

func (f approvalFixture) review(code string) PendingAsk {
	f.t.Helper()
	r, err := f.Review(context.Background(), code)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (f approvalFixture) approve(code string, r PendingAsk) string {
	f.t.Helper()
	job, err := f.Approve(context.Background(), code, r)
	if err != nil || job.Status != "queued" || !jobID.MatchString(job.ID) {
		f.t.Fatal(job, err)
	}
	return job.ID
}

func (f approvalFixture) change(sql string) {
	f.t.Helper()
	mutateFixture(f.t, f.Queue.Service.DB, sql)
}

func (f approvalFixture) holds(why, sql string) {
	f.t.Helper()
	if err := withDB(f.Queue.Service.DB.Path, readOnly, func(db connection) error { _, err := db.one("SELECT 1 WHERE " + sql); return err }); err != nil {
		f.t.Error(why, err)
	}
}

func (f approvalFixture) allowed(id string) bool {
	return withDB(f.Queue.Service.DB.Path, readOnly, func(db connection) error { return f.authorized(db, id) }) == nil
}

func TestApproveOne(t *testing.T) {
	f := newApproval(t)
	ctx := context.Background()
	first := f.propose(f.ask)
	if first.Status != "pending_local_approval" || first.Operation != "excel" || len(first.Code) != 12 || strings.ToUpper(first.Code) != first.Code || first.ExpiresIn != 300 || first.Job != "" || first.Message == "" {
		t.Fatal(first)
	}
	if again := f.propose(f.ask); again.Code != first.Code || again.ExpiresIn < 290 {
		t.Error(again)
	}
	f.holds("nothing queued", "NOT EXISTS(SELECT 1 FROM jobs) AND NOT EXISTS(SELECT 1 FROM requests WHERE key='first')")
	changed := f.ask
	changed.Task = `[["other"]]`
	f.refuse("other task, same key", f.owner, "one", changed)
	r := f.review(first.Code)
	if r != (PendingAsk{"one", f.ask, r.Control, f.Config.Binding}) {
		t.Error(r)
	}
	for _, x := range []PendingAsk{{}, {"one", changed, r.Control, r.Binding}} {
		if _, err := f.Approve(ctx, first.Code, x); err != ErrDenied {
			t.Error("not what was compared", err)
		}
	}
	// A numeric-only hex code is unchanged by ToLower. Keep a real case mismatch.
	if strings.ToLower(first.Code) == first.Code {
		first.Code = "A" + first.Code[1:]
		f.change("UPDATE oauth SET proof='" + first.Code + "' WHERE kind='pc_pending'")
	}
	if _, err := f.Approve(ctx, strings.ToLower(first.Code), r); err == nil {
		t.Error("other code")
	}
	// Two answers at once are one job.
	done := make(chan string, 4)
	for range 4 {
		go func() { job, _ := f.Approve(ctx, first.Code, r); done <- job.ID }()
	}
	id := ""
	for range 4 {
		if x := <-done; x != "" {
			if id != "" {
				t.Error("approved twice")
			}
			id = x
		}
	}
	if !f.allowed(id) {
		t.Fatal("not authorized", id)
	}
	f.holds("one job", "(SELECT count(*) FROM jobs)=1 AND NOT EXISTS(SELECT 1 FROM oauth WHERE kind='pc_pending') AND (SELECT group_concat(actor||' '||action||' '||outcome) FROM (SELECT * FROM audit ORDER BY seq DESC LIMIT 2))='local-operator pc.approve_one ok,client pc:excel queued'")
	if got := f.propose(f.ask); got != (Proposal{Status: "queued", Job: id}) {
		t.Error(got)
	}
	f.refuse("used key", f.owner, "one", changed)
	// The answer is also there while the case is held by the running job.
	token, err := f.m.Acquire("Claude Code synthetic")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.propose(f.ask); got.Job != id {
		t.Error(got)
	}
	changed.Key = "second"
	f.refuse("case held", f.owner, "one", changed)
	if err = f.m.Release(token); err != nil {
		t.Fatal(err)
	}
	// One active job per case.
	r = f.review(f.propose(changed).Code)
	if _, err = f.Approve(ctx, f.propose(changed).Code, r); err == nil {
		t.Error("second active job")
	}
	f.holds("still to approve", "(SELECT count(*) FROM oauth WHERE kind='pc_pending')=1 AND (SELECT count(*) FROM oauth WHERE kind='pc_one')=1 AND (SELECT count(*) FROM pc_authority)=1")
}

func TestApproveAuthority(t *testing.T) {
	f := newApproval(t)
	code := f.propose(f.ask).Code
	id := f.approve(code, f.review(code))
	for why, sql := range map[string]string{
		"task":        "UPDATE jobs SET task='[[\"other\"]]'",
		"operation":   "UPDATE jobs SET profile='pc:browser'",
		"research":    "UPDATE jobs SET profile='claude'",
		"project":     "UPDATE jobs SET project='two'",
		"case":        "UPDATE jobs SET case_id='case-" + strings.Repeat("0", 32) + "'",
		"client":      "UPDATE job_authority SET client='other'",
		"family":      "UPDATE pc_authority SET family='other'",
		"expired":     "UPDATE oauth SET expires=1 WHERE kind='pc_one'",
		"other grant": "UPDATE oauth SET kind='access' WHERE kind='pc_one'",
		"other job":   "UPDATE oauth SET data=json_set(data,'$.job','x') WHERE kind='pc_one'",
		"unreadable":  "UPDATE oauth SET data='x' WHERE kind='pc_one'",
	} {
		for _, table := range []string{"jobs", "job_authority", "pc_authority", "oauth"} {
			f.change("CREATE TABLE keep_" + table + " AS SELECT * FROM " + table)
		}
		f.change(sql)
		if f.allowed(id) {
			t.Error("authorized", why)
		}
		for _, table := range []string{"jobs", "job_authority", "pc_authority", "oauth"} {
			f.change("DELETE FROM " + table)
			f.change("INSERT INTO " + table + " SELECT * FROM keep_" + table)
			f.change("DROP TABLE keep_" + table)
		}
		if !f.allowed(id) {
			t.Fatal("restore", why)
		}
	}
	f.holds("an hour", fmt.Sprintf("(SELECT expires FROM oauth WHERE kind='pc_one') BETWEEN %d AND %d", time.Now().Unix()+3500, time.Now().Unix()+3601))
	c := *f.Config
	for why, set := range map[string]func(){
		"owner":     func() { f.Config.Binding = strings.Repeat("0", 64) },
		"operation": func() { f.Config.Operations = []string{"browser"} },
		"disabled":  func() { f.Config.Clients = map[string]OfflineClient{"client": {Project: "one"}} },
	} {
		set()
		if f.allowed(id) {
			t.Error("authorized", why)
		}
		*f.Config = c
	}
	if err := (OfflineAccess{DB: f.Queue.Service.DB}).RevokeClient(context.Background(), "client"); err != nil {
		t.Fatal(err)
	}
	if f.allowed(id) {
		t.Error("authorized after revoking")
	}
}

func TestApproveRefused(t *testing.T) {
	f := newApproval(t)
	for why, x := range map[string]func(*Principal, *string, *Ask){
		"scope":       func(p *Principal, _ *string, _ *Ask) { p.Scopes = baseScopes[:4] },
		"client":      func(p *Principal, _ *string, _ *Ask) { p.ClientID = "other" },
		"project":     func(_ *Principal, s *string, _ *Ask) { *s = "two" },
		"subject":     func(p *Principal, s *string, _ *Ask) { p.Subject, *s = "two", "two" },
		"case":        func(_ *Principal, _ *string, a *Ask) { a.Case = "case-" + strings.Repeat("0", 32) },
		"case name":   func(_ *Principal, _ *string, a *Ask) { a.Case = "bad" },
		"key":         func(_ *Principal, _ *string, a *Ask) { a.Key = "a b" },
		"operation":   func(_ *Principal, _ *string, a *Ask) { a.Operation, a.Task = "powerpoint", `[["a","b"]]` },
		"shell":       func(_ *Principal, _ *string, a *Ask) { a.Operation = "shell" },
		"task":        func(_ *Principal, _ *string, a *Ask) { a.Task = "text" },
		"long task":   func(_ *Principal, _ *string, a *Ask) { a.Task = `[["a"]` + strings.Repeat(" ", 12000) + "]" },
		"neither":     func(_ *Principal, _ *string, a *Ask) { a.Operation = "" },
		"both":        func(_ *Principal, _ *string, a *Ask) { a.Profile = "claude" },
		"profile":     func(_ *Principal, _ *string, a *Ask) { a.Operation, a.Profile = "", "other" },
		"no research": func(_ *Principal, _ *string, a *Ask) { a.Operation, a.Profile, a.Task = "", "claude", " " },
	} {
		p, project, a := f.owner, "one", f.ask
		x(&p, &project, &a)
		f.refuse(why, p, project, a)
	}
	if _, err := f.m.RequestPause(); err != nil {
		t.Fatal(err)
	}
	f.refuse("stopped case", f.owner, "one", f.ask)
	f.holds("nothing kept", "NOT EXISTS(SELECT 1 FROM oauth WHERE kind='pc_pending') AND NOT EXISTS(SELECT 1 FROM jobs)")
}

func TestApproveChanged(t *testing.T) {
	f := newApproval(t)
	ctx := context.Background()
	code := f.propose(f.ask).Code
	r := f.review(code)
	fails := func(why string) {
		t.Helper()
		if _, err := f.Review(ctx, code); err == nil {
			t.Error("shown", why)
		}
		if _, err := f.Approve(ctx, code, r); err == nil {
			t.Error("approved", why)
		}
	}
	c := *f.Config
	f.Config.Binding = strings.Repeat("0", 64)
	fails("other owner")
	*f.Config = c
	f.Config.Operations = []string{"browser"}
	fails("operation taken back")
	*f.Config = c
	if _, err := f.m.RequestPause(); err != nil {
		t.Fatal(err)
	}
	stop, err := f.m.Status("")
	if err != nil {
		t.Fatal(err)
	}
	fails("stopped")
	if _, err = f.m.Resume(*stop.RequestID, "続けてください"); err != nil {
		t.Fatal(err)
	}
	fails("stopped and resumed since")
	f.change("UPDATE oauth SET data=json_set(data,'$.control','" + *stop.RequestID + "') WHERE kind='pc_pending'")
	r = f.review(code)
	if r.Control != *stop.RequestID {
		t.Fatal(r)
	}
	f.change("UPDATE oauth SET expires=1 WHERE kind='pc_pending'")
	fails("expired")
	if next := f.propose(f.ask); next.Code == code {
		t.Error("expired code again")
	} else {
		code = next.Code
	}
	if err = f.Deny(ctx, code, r); err != nil {
		t.Fatal(err)
	}
	fails("denied")
	f.holds("refusals queue nothing", "NOT EXISTS(SELECT 1 FROM jobs) AND NOT EXISTS(SELECT 1 FROM pc_authority) AND (SELECT outcome FROM audit ORDER BY seq DESC LIMIT 1)='denied'")
	// At most ten wait; an expired one makes room.
	a := f.ask
	for i := range proposalLimit {
		a.Key = fmt.Sprint("many-", i)
		f.propose(a)
	}
	a.Key = "eleventh"
	f.refuse("eleventh", f.owner, "one", a)
	f.change("UPDATE oauth SET expires=1 WHERE proof=(SELECT max(proof) FROM oauth WHERE kind='pc_pending')")
	f.propose(a)
	// The day's limit is the project's own.
	code = f.propose(a).Code
	f.Queue.Daily["one"] = 0
	if _, err = f.Approve(ctx, code, f.review(code)); err == nil {
		t.Error("over the day's limit")
	}
}

func TestApproveResearch(t *testing.T) {
	f := newApproval(t)
	a := Ask{Case: f.ask.Case, Profile: "claude", Key: "study", Task: "調べる"}
	p := f.propose(a)
	if p.Operation != "request_research" {
		t.Error(p)
	}
	f.Config.Authenticator = false
	f.refuse("no authenticator", f.owner, "one", a)
	f.Config.Authenticator = true
	c := *f.Config
	f.Config.Profiles = map[string]ResearchProfile{"claude": {}}
	f.refuse("profile switched off", f.owner, "one", a)
	*f.Config = c
	f.Config.Projects = map[string]ProjectPolicy{"one": {Profiles: []string{"other"}, Daily: 20}}
	f.refuse("profile of another project", f.owner, "one", a)
	*f.Config = c
	f.Config.Clients = map[string]OfflineClient{"client": {Enabled: true, Project: "two"}}
	f.refuse("client of another project", f.owner, "one", a)
	*f.Config = c
	id := f.approve(p.Code, f.review(p.Code))
	if !f.allowed(id) {
		t.Error("not authorized")
	}
	if got := f.propose(a); got.Job != id {
		t.Error(got)
	}
	f.holds("research job", "(SELECT profile FROM jobs)='claude' AND (SELECT expires FROM oauth WHERE kind='pc_one')>CAST(strftime('%s','now') AS REAL)+5300 AND (SELECT action FROM audit WHERE outcome='ok' AND actor='local-operator')='research.approve_one'")
}

func TestApproveNoTrace(t *testing.T) {
	f := newApproval(t)
	code := f.propose(f.ask).Code
	r := f.review(code)
	for _, table := range []string{"jobs", "job_authority", "requests", "pc_authority", "audit", "oauth"} {
		f.change("CREATE TRIGGER fail BEFORE INSERT ON " + table + " BEGIN SELECT RAISE(ABORT,'fail'); END")
		if _, err := f.Approve(context.Background(), code, r); err == nil {
			t.Error("approved without", table)
		}
		if err := withDB(f.Queue.Service.DB.Path, readWrite, func(db connection) error { return db.rows("DROP TRIGGER fail", nil) }); err != nil {
			t.Fatal(err)
		}
		f.holds("undone "+table, "NOT EXISTS(SELECT 1 FROM jobs) AND NOT EXISTS(SELECT 1 FROM job_authority) AND NOT EXISTS(SELECT 1 FROM pc_authority) AND NOT EXISTS(SELECT 1 FROM requests WHERE key='first') AND (SELECT count(*) FROM oauth WHERE kind='pc_pending')=1")
	}
	f.approve(code, r)
	if _, err := os.Stat(f.Queue.Service.DB.Path); err != nil {
		t.Fatal(err)
	}
}

func (f approvalFixture) approved(a Ask) string {
	f.t.Helper()
	code := f.propose(a).Code
	return f.approve(code, f.review(code))
}

func TestApprovedWork(t *testing.T) {
	ctx := context.Background()
	study := func(f approvalFixture) Ask {
		return Ask{Case: f.ask.Case, Profile: "claude", Key: "study", Task: "調べる"}
	}
	for _, kind := range []string{"desktop", "research"} {
		start := func(t *testing.T) (approvalFixture, string, func(FixtureAdapter) (WorkerStep, error)) {
			f := newApproval(t)
			if kind == "research" {
				f.ask = study(f)
			}
			return f, f.approved(f.ask), func(a FixtureAdapter) (WorkerStep, error) { return f.Worker().RunFixture(ctx, a) }
		}
		t.Run(kind+" once", func(t *testing.T) {
			f, id, run := start(t)
			var calls atomic.Int32
			done := make(chan WorkerStep, 6)
			for range 6 {
				go func() {
					step, _ := run(func(_ context.Context, task string, check func() error) error {
						calls.Add(1)
						if task != f.ask.Task {
							t.Error("other task")
						}
						return check()
					})
					done <- step
				}()
			}
			finished := 0
			for range 6 {
				if <-done == (WorkerStep{id, "completed"}) {
					finished++
				}
			}
			if finished != 1 || calls.Load() != 1 {
				t.Error(finished, calls.Load())
			}
			f.holds("done", "(SELECT status||task FROM jobs)='completed'")
			heading, work := "# MCP PC作業状況", "excel"
			if kind == "research" {
				heading, work = "# MCP 調査状況", "request_research:claude"
			}
			f.holds("approved work", "(SELECT json_extract(data,'$.operation') FROM oauth)='"+work+"'")
			text, err := os.ReadFile(filepath.Join(f.Queue.Service.Cases, f.ask.Case, "STATUS.md"))
			if err != nil || !strings.HasPrefix(string(text), heading) {
				t.Error("status", err)
			}
			if f.allowed(id) {
				t.Error("still authorized after the work")
			}
			if step, err := run(func(context.Context, string, func() error) error { t.Error("again"); return nil }); err != ErrUnavailable {
				t.Error(step, err)
			}
			if got := f.propose(f.ask); got.Job != id {
				t.Error("a new job for the same request", got)
			}
		})
		t.Run(kind+" resumed during", func(t *testing.T) {
			f, _, run := start(t)
			step, err := run(func(_ context.Context, _ string, check func() error) error {
				if _, err := f.m.RequestPause(); err != nil {
					t.Fatal(err)
				}
				st, err := f.m.Status("")
				if err != nil {
					t.Fatal(err)
				}
				// Whether or not this is allowed, the work ends.
				_, err = f.m.Resume(*st.RequestID, "続けてください")
				if check() == nil {
					t.Error("went on after a stop", err)
				}
				return nil
			})
			if err != nil || step.Status != "stopped" {
				t.Error(step, err)
			}
			f.holds("not completed", "(SELECT status FROM jobs)='stopped'")
		})
		t.Run(kind+" fails", func(t *testing.T) {
			f, _, run := start(t)
			detail := map[string]string{"desktop": "PC fixture did not complete", "research": "Research did not complete"}[kind]
			if step, err := run(func(context.Context, string, func() error) error { return ErrOperation }); err != nil || step.Status != "failed" {
				t.Error(step, err)
			}
			f.holds("failed", "(SELECT detail FROM jobs)='"+detail+"'")
		})
		t.Run(kind+" after a crash", func(t *testing.T) {
			f, _, run := start(t)
			// The state that a killed worker leaves behind.
			f.change("UPDATE jobs SET status='running'")
			if _, err := run(func(context.Context, string, func() error) error { t.Error("again"); return nil }); err != ErrUnavailable {
				t.Error(err)
			}
		})
		for why, change := range map[string]func(approvalFixture){
			"revoked": func(f approvalFixture) {
				if err := (OfflineAccess{DB: f.Queue.Service.DB}).RevokeClient(ctx, "client"); err != nil {
					t.Fatal(err)
				}
			},
			"stopped": func(f approvalFixture) {
				if _, err := f.m.RequestPause(); err != nil {
					t.Fatal(err)
				}
			},
			"stopped and resumed": func(f approvalFixture) {
				if _, err := f.m.RequestPause(); err != nil {
					t.Fatal(err)
				}
				st, err := f.m.Status("")
				if err == nil {
					_, err = f.m.Resume(*st.RequestID, "続けてください")
				}
				if err != nil {
					t.Fatal(err)
				}
			},
			"other setup": func(f approvalFixture) { f.Config.Binding = strings.Repeat("0", 64) },
			"expired":     func(f approvalFixture) { f.change("UPDATE oauth SET expires=1") },
			"no approval": func(f approvalFixture) { f.change("DELETE FROM pc_authority") },
			"other task":  func(f approvalFixture) { f.change("UPDATE jobs SET task=task||' '") },
		} {
			t.Run(kind+" before "+why, func(t *testing.T) {
				f, _, run := start(t)
				change(f)
				step, err := run(func(context.Context, string, func() error) error { t.Error("ran"); return nil })
				if err != ErrUnavailable && (err != nil || step.Status != "cancelled") {
					t.Error(step, err)
				}
				f.holds("not run", "NOT EXISTS(SELECT 1 FROM jobs WHERE status IN ('queued','running','completed'))")
			})
			if strings.HasSuffix(why, "resumed") {
				continue // Above.
			}
			t.Run(kind+" during "+why, func(t *testing.T) {
				f, _, run := start(t)
				step, err := run(func(_ context.Context, _ string, check func() error) error {
					if err := check(); err != nil {
						t.Error("early", err)
					}
					change(f)
					if check() == nil {
						t.Error("went on")
					}
					return nil // An adapter that does not listen.
				})
				if err != nil || step.Status != "stopped" {
					t.Error(step, err)
				}
			})
		}
	}
	// A worker without the approvals leaves desktop work alone.
	f := newApproval(t)
	f.approved(f.ask)
	w := f.Worker()
	w.Owner = nil
	if _, err := w.ClaimNext(ctx); err != ErrUnavailable {
		t.Error(err)
	}
	// Nor does an approved client run work that nobody approved.
	g := newApproval(t)
	g.Queue.Allowed["one"]["claude"], g.Queue.Enabled["claude"] = true, true
	a := study(g)
	if _, err := g.Queue.Request(ctx, g.owner, "one", ResearchInput{a.Case, a.Profile, a.Key, a.Task}); err != nil {
		t.Fatal(err)
	}
	if step, err := g.Worker().ClaimNext(ctx); err != nil || step.Status != "cancelled" {
		t.Error(step, err)
	}
}

// Desktop work keeps its own kinds of output and the approved files.
func TestApprovedOutput(t *testing.T) {
	ctx := context.Background()
	f := newApproval(t)
	f.change("CREATE TABLE artifacts(id TEXT PRIMARY KEY,project TEXT,case_id TEXT,name TEXT,size INTEGER,sha256 TEXT)")
	f.approved(f.ask)
	book, err := spreadsheet(f.ask.Task)
	if err != nil {
		t.Fatal(err)
	}
	w := f.Worker()
	step, err := w.runFixture(ctx, nil, func(context.Context, string, func() error) ([]byte, error) { return book, nil })
	if err != nil || step.Status != "completed" {
		t.Fatal(step, err)
	}
	f.holds("a workbook", "(SELECT name FROM artifacts)='excel-"+step.ID+".xlsx'")
	f.ask.Key = "other"
	f.approved(f.ask)
	if step, err = w.runFixture(ctx, nil, func(context.Context, string, func() error) ([]byte, error) { return []byte("text"), nil }); err != nil || step.Status != "failed" {
		t.Error("another output than approved", step, err)
	}

	f.Config.Operations = []string{"codex"}
	dir := filepath.Join(f.Queue.Service.Cases, f.ask.Case, "pc-input", "codex")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	memo := filepath.Join(dir, "memo.md")
	write := func(text string) {
		if err := os.WriteFile(memo, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	f.ask = Ask{Case: f.ask.Case, Operation: "codex", Key: "files", Task: `{"instruction":"直す","files":["memo.md"]}`}
	code := f.propose(f.ask).Code
	if _, err = f.Approve(ctx, code, f.review(code)); err == nil {
		t.Error("approved without the file")
	}
	write("資料")
	f.approve(code, f.review(code))
	ran := 0
	run := func(_ context.Context, prompt string, check func() error) error {
		ran++
		if !strings.Contains(prompt, "直す") || !strings.Contains(prompt, "資料") {
			t.Error(prompt)
		}
		return check()
	}
	if step, err = w.RunFixture(ctx, run); err != nil || step.Status != "completed" || ran != 1 {
		t.Error(step, err, ran)
	}
	f.ask.Key = "changed"
	f.approved(f.ask)
	write("差し替え")
	if step, err = w.RunFixture(ctx, run); err != nil || step.Status != "failed" || ran != 1 {
		t.Error("file changed after the approval", step, err, ran)
	}
}
