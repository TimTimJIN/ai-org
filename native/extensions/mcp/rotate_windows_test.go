package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const journalSchema = `CREATE TABLE audit(seq INTEGER PRIMARY KEY, at REAL, actor TEXT, project TEXT, action TEXT, target TEXT, outcome TEXT, previous TEXT, hash TEXT);
CREATE TABLE audit_segments(name TEXT PRIMARY KEY,sha256 TEXT,last_seq INTEGER);
CREATE TABLE audit_anchor(id INTEGER PRIMARY KEY,seq INTEGER,hash TEXT);
INSERT INTO audit_anchor VALUES(1,0,printf('%064d',0));
CREATE TABLE requests(project TEXT,result TEXT);
CREATE TABLE cases(project TEXT,case_id TEXT);
INSERT INTO requests VALUES('one',json_object('draft_id',printf('%032d',0)));` + preventDelete + ";"

func testJournal(t *testing.T, extra string) Store {
	return Store{Path: seed(t, journalSchema+extra), Projects: map[string]bool{"one": true}}
}
func TestConcurrentAudit(t *testing.T) {
	ctx := context.Background()
	s := testJournal(t, "")
	const workers = 12
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			p := Principal{"one", fmt.Sprintf("worker%d", i), []string{"cases:read"}}
			id := strings.Repeat("0", 32)
			r, e := s.AuditedRegistration(ctx, p, "one", id)
			if e != nil || r.DraftID != id {
				t.Errorf("lookup %d: %v", i, e)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	a, e := s.VerifyAudit(ctx)
	if e != nil || a.Events != workers*2 {
		t.Fatal(a, e)
	}
	err := withDB(s.Path, readOnly, func(db connection) error {
		b, e := db.one("SELECT count(*) FROM (SELECT actor FROM audit WHERE action='get_registration' GROUP BY actor HAVING count(*)=2 AND sum(outcome='attempt')=1 AND sum(outcome='ok')=1)")
		if e != nil || string(b) != "12" {
			return ErrAudit
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
func TestRejectUnrecordedResult(t *testing.T) {
	for _, body := range []string{"SELECT RAISE(IGNORE);", "SELECT RAISE(ABORT,'abort');"} {
		s := testJournal(t, "CREATE TRIGGER fail BEFORE INSERT ON audit WHEN NEW.outcome='ok' BEGIN "+body+" END;")
		ctx := context.Background()
		r, e := s.AuditedRegistration(ctx, Principal{"one", "client", []string{"cases:read"}}, "one", strings.Repeat("0", 32))
		if e == nil || r != (Registration{}) {
			t.Fatal("unrecorded result escaped")
		}
		a, e := s.VerifyAudit(ctx)
		if e != nil || a.Events != 1 {
			t.Fatal(a, e)
		}
	}
}
func TestRollbackRotation(t *testing.T) {
	ctx := context.Background()
	failure := errors.New("cancel before commit")
	s := testJournal(t, "")
	if e := s.recordLookup(ctx, Principal{}, "", "", "", "attempt"); e == nil {
		t.Fatal("unknown event")
	}
	if e := s.recordLookup(ctx, Principal{}, "", "get_job", "", "attempt"); e != nil {
		t.Fatal(e)
	}
	a, e := s.VerifyAudit(ctx)
	if e != nil || a.Events != 1 {
		t.Fatal(a, e)
	}
	root, e := os.OpenRoot(filepath.Dir(s.Path))
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	e = withDB(s.Path, readWrite, func(db connection) error {
		return db.transaction(true, func() error {
			if err := rotate(ctx, db, root, a); err != nil {
				return err
			}
			return failure
		})
	})
	if !errors.Is(e, failure) {
		t.Fatal(e)
	}
	if got, e := s.VerifyAudit(ctx); e != nil || got != a {
		t.Fatal(got, e)
	}
	if err := withDB(s.Path, readWrite, func(db connection) error { return db.rows("DELETE FROM audit", nil) }); err == nil {
		t.Fatal("lost delete guard")
	}
}

// Exit without defers after the file and replacement anchor have been written,
// but before SQLite commits. Only the parent creates the synthetic database.
func TestCrashRotation(t *testing.T) {
	ctx := context.Background()
	if dir := os.Getenv("AI_ORG_ROTATION_CRASH_TEST"); dir != "" {
		if marker, err := os.ReadFile(filepath.Join(dir, "synthetic.marker")); err != nil || string(marker) != "crash-only" {
			t.Fatal("fixture")
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		err = withDB(filepath.Join(dir, "state.sqlite3"), readWrite, func(db connection) error {
			return db.transaction(true, func() error {
				a, n, err := history(ctx, db, root)
				if err != nil || n != 1 || a.Events != 1 {
					return ErrAudit
				}
				if err = rotate(ctx, db, root, a); err != nil {
					return err
				}
				os.Exit(76)
				return nil
			})
		})
		t.Fatal(err)
	}
	s := testJournal(t, "")
	dir := filepath.Dir(s.Path)
	if err := os.WriteFile(filepath.Join(dir, "synthetic.marker"), []byte("crash-only"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.recordLookup(ctx, Principal{}, "", "get_job", "", "attempt"); err != nil {
		t.Fatal(err)
	}
	a, err := s.VerifyAudit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashRotation$")
	cmd.Env = append(os.Environ(), "AI_ORG_ROTATION_CRASH_TEST="+dir)
	var exit *exec.ExitError
	if err = cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 76 {
		t.Fatal("injection failed", err)
	}
	if got, err := s.VerifyAudit(ctx); err != nil || got != a {
		t.Fatal(got, err)
	}
	names, err := s.UnreferencedSegments(ctx)
	if err != nil || len(names) != 1 {
		t.Fatal(names, err)
	}
	if _, err = os.Stat(filepath.Join(dir, "audit-archive", names[0])); err != nil {
		t.Fatal(err)
	}
	if err := s.recordLookup(ctx, Principal{}, "", "get_job", "", "attempt"); err != nil {
		t.Fatal(err)
	}
	got, err := s.VerifyAudit(ctx)
	if err != nil || got.Events != 2 || got.Segments != 0 {
		t.Fatal(got, err)
	}
}

func TestArchiveInventory(t *testing.T) {
	ctx := context.Background()
	s := testJournal(t, "")
	if files, e := s.UnreferencedSegments(ctx); e != nil || len(files) != 0 {
		t.Fatal(files, e)
	}
	dir := filepath.Join(filepath.Dir(s.Path), "audit-archive")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	a, b := strings.Repeat("a", 32)+".jsonl", strings.Repeat("b", 32)+".jsonl"
	for _, name := range []string{b, "other.jsonl", a} {
		if e := os.WriteFile(filepath.Join(dir, name), []byte("partial"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	files, e := s.UnreferencedSegments(ctx)
	if e != nil || len(files) != 2 || files[0] != a || files[1] != b {
		t.Fatal(files, e)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e := s.UnreferencedSegments(cancelled); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if e := os.Mkdir(filepath.Join(dir, strings.Repeat("c", 32)+".jsonl"), 0700); e != nil {
		t.Fatal(e)
	}
	if files, e := s.UnreferencedSegments(ctx); e == nil || len(files) != 0 {
		t.Fatal(files, e)
	}
}

func TestRaceAtRotationBoundary(t *testing.T) {
	s := testJournal(t, "")
	ctx := context.Background()
	err := withDB(s.Path, readWrite, func(db connection) error {
		return db.transaction(true, func() error {
			last := strings.Repeat("0", 64)
			for i := 1; i <= rotateAfter; i++ {
				e := auditEvent{At: 1, Actor: "client", Project: "one", Action: "fixture", Target: "seed", Outcome: "ok", Previous: last}
				next := e.proof()
				if err := db.rows(insertSQL, nil, strconv.Itoa(i), "1", e.Actor, e.Project, e.Action, e.Target, e.Outcome, last, next); err != nil {
					return err
				}
				last = next
			}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	done := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-gate
			done <- s.recordLookup(ctx, Principal{}, "", "get_job", "", "attempt")
		}()
	}
	close(gate)
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	a, err := s.VerifyAudit(ctx)
	if err != nil || a.Events != rotateAfter+2 || a.Segments != 1 {
		t.Fatal(a, err)
	}
}
