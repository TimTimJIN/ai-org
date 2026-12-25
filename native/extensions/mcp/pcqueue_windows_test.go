package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func pcQueueFixture(t *testing.T) (ResearchQueue, Principal, pcRequest, pcApproval) {
	t.Helper()
	q, a, m := researchFixture(t)
	for _, dir := range []string{filepath.Dir(q.Service.DB.Path), filepath.Dir(q.Service.Cases)} {
		if e := os.WriteFile(filepath.Join(dir, "synthetic.marker"), []byte("temporary-only"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	mutateFixture(t, q.Service.DB, "CREATE TABLE pc_authority(id TEXT PRIMARY KEY,family TEXT NOT NULL)")
	q.Enabled["pc:codex"] = true
	q.Allowed["one"]["pc:codex"] = true
	req := pcRequest{a.Case, "codex", a.Key, a.Task}
	principal := Principal{"one", "client", []string{"pc:run", "research:run"}}
	permit := pcApproval{"", "one", "client", strings.Repeat("a", 32), "", req.fingerprint(), time.Now().Add(time.Hour)}
	if e := m.WithIdle(func(control string) error { permit.Control = control; return nil }); e != nil {
		t.Fatal(e)
	}
	return q, principal, req, permit
}

func TestPCQueueRace(t *testing.T) {
	q, p, a, permit := pcQueueFixture(t)
	ctx := context.Background()
	results := make(chan QueuedJob, 8)
	for range 8 {
		go func() { r, _ := q.requestPCFixture(ctx, p, "one", a, permit); results <- r }()
	}
	first := <-results
	if !jobID.MatchString(first.ID) {
		t.Error("missing job")
	}
	for range 7 {
		if <-results != first {
			t.Error("duplicate")
		}
	}
	w := ResearchWorker{Queue: q, Clients: map[string]Principal{"client": p}}
	if _, e := w.ClaimNext(ctx); e != ErrUnavailable {
		t.Fatal("research worker claimed PC task", e)
	}
	if e := withDB(q.Service.DB.Path, readOnly, func(db connection) error {
		_, e := db.one("SELECT 1 WHERE (SELECT count(*) FROM jobs)=1 AND (SELECT count(*) FROM audit WHERE action='pc:codex' AND outcome='queued' AND target=?)=1", first.ID)
		return e
	}); e != nil {
		t.Fatal(e)
	}
	other := a
	other.Task += "!"
	grant := permit
	grant.Fingerprint = other.fingerprint()
	if _, e := q.requestPCFixture(ctx, p, "one", other, grant); e == nil {
		t.Fatal("key conflict")
	}
	other.Key = "another"
	grant.Fingerprint = other.fingerprint()
	if _, e := q.requestPCFixture(ctx, p, "one", other, grant); e == nil {
		t.Fatal("case busy")
	}
	permit.Family = strings.Repeat("b", 32)
	if _, e := q.requestPCFixture(ctx, p, "one", a, permit); e == nil {
		t.Fatal("unrelated approval")
	}
	if _, e := q.Service.Pause(ctx, controller, "one", a.Case); e != nil {
		t.Fatal(e)
	}
	if e := withDB(q.Service.DB.Path, readOnly, func(db connection) error {
		_, e := db.one("SELECT 1 FROM jobs WHERE id=? AND status='cancelled'", first.ID)
		return e
	}); e != nil {
		t.Fatal(e)
	}
}

func TestPCQueueDenied(t *testing.T) {
	q, p, a, permit := pcQueueFixture(t)
	reject := func(user Principal, req pcRequest, grant pcApproval) {
		t.Helper()
		if _, e := q.requestPCFixture(context.Background(), user, "one", req, grant); e == nil {
			t.Fatal("accepted")
		}
	}
	reject(researcher, a, permit)
	reject(Principal{"one", "client", []string{"pc:run"}}, a, permit)
	reject(p, a, pcApproval{})
	bad := permit
	bad.Expires = time.Now()
	reject(p, a, bad)
	bad = permit
	bad.Client = "other"
	reject(p, a, bad)
	changed := a
	changed.Task += "!"
	reject(p, changed, permit)
	bad = permit
	bad.Control = "stale"
	reject(p, a, bad)
	q.Allowed["one"]["pc:codex"] = false
	reject(p, a, permit)
	q.Allowed["one"]["pc:codex"] = true
	mutateFixture(t, q.Service.DB, "DROP TABLE pc_authority")
	reject(p, a, permit)
	if e := withDB(q.Service.DB.Path, readOnly, func(db connection) error {
		_, e := db.one("SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM jobs) AND NOT EXISTS(SELECT 1 FROM job_authority) AND NOT EXISTS(SELECT 1 FROM requests WHERE key=?)", a.Key)
		return e
	}); e != nil {
		t.Fatal("partial write", e)
	}
}
