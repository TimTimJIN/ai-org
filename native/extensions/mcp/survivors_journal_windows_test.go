package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The digests are what Python's json.dumps(separators=(",", ":")) and hashlib give.
func TestSurvivorProof(t *testing.T) {
	for at, want := range map[float64]string{
		0:       "7680a65f151465949454295fa35998c51a13d9c223bbd10520f71b16ca35e870",
		12:      "89d2d4253853773b05303d97e588808e794a2eef18d4210f780d20ab86e276d8",
		1.5:     "2742b6515bf5d97e87d9117fcd0150c0e6fb61d0d931b73b6f900771794217fd",
		0.0001:  "35f71c0c8af9bd1134aa90b1936e83acc6ba50b10157bcbe50209603faca3eef",
		0.00001: "68231237dde4386b55ff3dc6bd12e2d9af6360c42fb5d854a353ecf3d54cab7e",
		1e16:    "b31c14cfaadc9c23f2b0d9da2c98bcf1a5e1e47901b45461e030faab7370e7b2",
	} {
		e := auditEvent{At: at, Actor: "a\x7f<&>", Project: "一", Action: "😀\"\\", Outcome: "ok", Previous: strings.Repeat("0", 64)}
		if got := e.proof(); got != want {
			t.Error(at, got)
		}
	}
}

func survivorEvent(seq int64, previous string) auditEvent {
	e := auditEvent{Seq: seq, At: 1.5, Actor: "client", Project: "one", Action: "get_job", Outcome: "ok", Previous: previous}
	e.Hash = e.proof()
	return e
}

func (e auditEvent) line(change func(map[string]any)) []byte {
	m := map[string]any{"seq": e.Seq, "at": e.At, "actor": e.Actor, "project": e.Project, "action": e.Action, "target": e.Target, "outcome": e.Outcome, "previous": e.Previous, "hash": e.Hash}
	if change != nil {
		change(m)
	}
	b, _ := json.Marshal(m)
	return b
}

// Every refused event carries a right hash, so that only the check in its name can refuse it.
func TestSurvivorConsumeRefused(t *testing.T) {
	zero := strings.Repeat("0", 64)
	changed := func(change func(*auditEvent)) []byte {
		e := survivorEvent(1, zero)
		change(&e)
		e.Hash = e.proof()
		return e.line(nil)
	}
	noActor := survivorEvent(1, zero)
	noActor.Actor = ""
	noActor.Hash = noActor.proof()
	odd := survivorEvent(1, zero)
	odd.Actor = "\ufffd"
	odd.Hash = odd.proof()
	for name, b := range map[string][]byte{
		"seq":       changed(func(e *auditEvent) { e.Seq = 2 }),
		"previous":  changed(func(e *auditEvent) { e.Previous = strings.Repeat("1", 64) }),
		"time":      changed(func(e *auditEvent) { e.At = -1 }),
		"hash":      survivorEvent(1, zero).line(func(m map[string]any) { m["target"] = "other" }),
		"extra":     survivorEvent(1, zero).line(func(m map[string]any) { m["note"] = "x" }),
		"null":      survivorEvent(1, zero).line(func(m map[string]any) { m["target"] = nil }),
		"absent":    survivorEvent(1, zero).line(func(m map[string]any) { delete(m, "target"); m["note"] = "x" }),
		"type":      noActor.line(func(m map[string]any) { m["actor"] = 1 }),
		"encoding":  []byte(strings.Replace(string(odd.line(nil)), "\ufffd", "\xff", 1)),
		"no object": []byte("[]"),
	} {
		s := AuditSummary{Head: zero}
		if e := s.consume(context.Background(), b, func(auditEvent) { t.Error("visited", name) }); e != ErrAudit || s != (AuditSummary{Head: zero}) {
			t.Error(name, s, e)
		}
	}
	s, seen := AuditSummary{Head: zero}, 0
	ctx, cancel := context.WithCancel(context.Background())
	good := survivorEvent(1, zero)
	if e := s.consume(ctx, good.line(nil), func(auditEvent) { seen++ }); e != nil || seen != 1 || s != (AuditSummary{Events: 1, Head: good.Hash}) {
		t.Error("good", s, e)
	}
	cancel()
	if e := s.consume(ctx, survivorEvent(2, good.Hash).line(nil), nil); e != context.Canceled || s.Events != 1 {
		t.Error("cancelled", e)
	}
}

func TestSurvivorSegmentRefused(t *testing.T) {
	zero := strings.Repeat("0", 64)
	a := survivorEvent(1, zero)
	b := survivorEvent(2, a.Hash)
	both := string(a.line(nil)) + "\n" + string(b.line(nil)) + "\n"
	bad := string(a.line(nil)) + "\n" + string(a.line(nil)) + "\n"
	name := strings.Repeat("a", 32) + ".jsonl"
	dir := t.TempDir()
	if e := os.Mkdir(filepath.Join(dir, "audit-archive"), 0700); e != nil {
		t.Fatal(e)
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	for _, c := range []struct {
		why, name, text, digest string
		last                    int64
		ok                      bool
	}{
		{"good", name, both, "", 2, true},
		{"last", name, both, "", 3, false},
		{"digest", name, both, zero, 2, false},
		{"empty", name, "", "", 0, false},
		{"name", "other.jsonl", both, "", 2, false},
		{"event", name, bad, "", 1, false},
		{"absent", strings.Repeat("b", 32) + ".jsonl", "", "", 2, false},
	} {
		if c.why != "absent" {
			if e := os.WriteFile(filepath.Join(dir, "audit-archive", c.name), []byte(c.text), 0600); e != nil {
				t.Fatal(e)
			}
		}
		if c.digest == "" {
			c.digest = fmt.Sprintf("%x", sha256.Sum256([]byte(c.text)))
		}
		row, _ := json.Marshal(map[string]any{"name": c.name, "digest": c.digest, "last": c.last})
		s := AuditSummary{Head: zero}
		e := s.segment(context.Background(), root, row, nil)
		if c.ok && (e != nil || s != (AuditSummary{2, b.Hash, 1})) || !c.ok && (e != ErrAudit || s.Segments != 0) {
			t.Error(c.why, s, e)
		}
	}
}

func TestSurvivorAnchorRefused(t *testing.T) {
	for name, sql := range map[string]string{
		"hash":    "UPDATE audit_anchor SET hash=printf('%064d',1)",
		"seq":     "UPDATE audit_anchor SET seq=1",
		"no seq":  "UPDATE audit_anchor SET seq=NULL",
		"type":    "UPDATE audit_anchor SET seq='x'",
		"absent":  "DELETE FROM audit_anchor",
		"event":   "INSERT INTO audit VALUES(1,NULL,'a','one','a','','ok',printf('%064d',0),'')",
		"segment": "INSERT INTO audit_segments VALUES('" + strings.Repeat("a", 32) + ".jsonl','',1)",
	} {
		s := testJournal(t, sql+";")
		if a, e := s.VerifyAudit(context.Background()); e == nil || a != (AuditSummary{}) {
			t.Error(name, a, e)
		}
		if e := s.recordLookup(context.Background(), Principal{"one", "client", []string{"cases:read"}}, "one", "get_job", "", "attempt"); e == nil {
			t.Error("appended after", name)
		}
	}
	s := testJournal(t, "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := s.VerifyAudit(ctx); !errors.Is(e, context.Canceled) {
		t.Error("cancelled", e)
	}
	s.Path = filepath.Join(t.TempDir(), "absent", "state.sqlite3")
	if _, e := s.VerifyAudit(context.Background()); e != ErrStorage {
		t.Error("absent", e)
	}
}

func survivorRows(t *testing.T, s Store) string {
	t.Helper()
	var b []byte
	if e := withDB(s.Path, readOnly, func(db connection) (e error) {
		b, e = db.one("SELECT coalesce(group_concat(actor||'|'||project||'|'||action||'|'||target||'|'||outcome,' '),'none') FROM (SELECT * FROM audit ORDER BY seq)")
		return e
	}); e != nil {
		t.Fatal(e)
	}
	return string(b)
}

// What a caller sent as an identifier is not written down unless it has the form of one.
func TestSurvivorRecordTarget(t *testing.T) {
	ctx := context.Background()
	p := Principal{"one", "client", []string{"cases:read", "cases:control"}}
	job := strings.Repeat("1", 32)
	for _, c := range []struct{ action, id, outcome, want string }{
		{"get_job", "secret", "attempt", "client|one|get_job||attempt"},
		{"get_job", job, "failed", "client|one|get_job|" + job + "|failed"},
		{"pause_case", "secret", "ok", "client|one|pause_case||ok"},
		{"pause_case", fixtureCase, "ok", "client|one|pause_case|" + fixtureCase + "|ok"},
		{"list_cases", fixtureCase, "ok", "client|one|list_cases||ok"},
		{"register_case", job, "ok", "unauthorized||acl||denied"},
	} {
		s := testJournal(t, "")
		if e := s.recordLookup(ctx, p, "one", c.action, c.id, c.outcome); e != nil || survivorRows(t, s) != c.want {
			t.Error(c, survivorRows(t, s), e)
		}
	}
	// A well-formed ID survives format validation but must not survive denial.
	denied := testJournal(t, "")
	if err := denied.recordLookup(ctx, Principal{"one", "client", nil}, "one", "get_job", job, "attempt"); err != nil || survivorRows(t, denied) != "unauthorized||acl||denied" {
		t.Fatal("denied lookup", survivorRows(t, denied), err)
	}
	s := testJournal(t, "")
	if e := s.recordLookup(ctx, p, "one", "get_job", job, "secret"); e != ErrUnavailable || survivorRows(t, s) != "none" {
		t.Error("outcome", survivorRows(t, s), e)
	}
}

func TestSurvivorAuditedMissing(t *testing.T) {
	ctx := context.Background()
	p := Principal{"one", "client", []string{"cases:read"}}
	missing := strings.Repeat("2", 32)
	for id, target := range map[string]string{missing: missing, "secret": ""} {
		s := testJournal(t, "")
		r, e := s.AuditedRegistration(ctx, p, "one", id)
		want := "client|one|get_registration|" + target + "|attempt client|one|get_registration|" + target + "|failed"
		if e != ErrUnavailable || r != (Registration{}) || survivorRows(t, s) != want {
			t.Error(id, r, e, survivorRows(t, s))
		}
	}
	// A read that fails after it filled in a result does not hand that result out.
	s := testJournal(t, "")
	n, e := auditedRead(ctx, s, p, "one", missing, "get_job", func(connection) (int, error) { return 7, ErrStorage })
	if e != ErrStorage || n != 0 {
		t.Error("partial", n, e)
	}
	// Nothing is looked up without a stored attempt.
	s = testJournal(t, "CREATE TRIGGER fail BEFORE INSERT ON audit WHEN NEW.outcome='attempt' BEGIN SELECT RAISE(ABORT,'fail'); END;")
	calls := 0
	if _, e = auditedRead(ctx, s, p, "one", missing, "get_job", func(connection) (int, error) { calls++; return 7, nil }); e == nil || calls != 0 {
		t.Error("no attempt", e, calls)
	}
}

func TestSurvivorAppendReadback(t *testing.T) {
	p := Principal{"one", "client", []string{"cases:read"}}
	for name, sql := range map[string]string{
		"ignored": "CREATE TRIGGER fail BEFORE INSERT ON audit BEGIN SELECT RAISE(IGNORE); END;",
		"changed": "CREATE TRIGGER fail AFTER INSERT ON audit BEGIN UPDATE audit SET actor='other' WHERE seq=NEW.seq; END;",
		"type":    "CREATE TRIGGER fail AFTER INSERT ON audit BEGIN UPDATE audit SET at=NULL WHERE seq=NEW.seq; END;",
	} {
		s := testJournal(t, sql)
		if e := s.recordLookup(context.Background(), p, "one", "get_job", "", "attempt"); e != ErrAudit {
			t.Error(name, e)
		}
		if rows := survivorRows(t, s); rows != "none" {
			t.Error(name, rows)
		}
	}
}
