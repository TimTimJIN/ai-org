package mcp

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"ai-org/native/internal/auditmark"
)

// The legacy server stored the same trigger with a line break.
const legacyUpdateGuard = "CREATE TRIGGER IF NOT EXISTS audit_no_update BEFORE UPDATE ON audit\n    BEGIN SELECT RAISE(ABORT, 'append only'); END;"

var journalReader = Principal{"one", "client", []string{"cases:read"}}

func lookupOnce(s Store) error {
	_, e := s.AuditedRegistration(context.Background(), journalReader, "one", strings.Repeat("0", 32))
	return e
}
func editJournal(t *testing.T, s Store, statements ...string) {
	t.Helper()
	if e := withDB(s.Path, readWrite, func(db connection) error {
		for _, statement := range statements {
			if e := db.rows(statement, nil); e != nil {
				return e
			}
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

// trustedJournal has one archived segment, five current events and a
// remembered tail.
func trustedJournal(t *testing.T) Store {
	t.Helper()
	s := testJournal(t, legacyUpdateGuard)
	for i := range 4 {
		if e := lookupOnce(s); e != nil {
			t.Fatal(e)
		}
		if i == 1 {
			if _, e := s.ArchiveAudit(context.Background()); e != nil {
				t.Fatal(e)
			}
		}
	}
	if e := s.recordLookup(context.Background(), journalReader, "one", "list_cases", "", "ok"); e != nil {
		t.Fatal(e)
	}
	verifiedAt(t, s)
	return s
}
func verifiedAt(t *testing.T, s Store) time.Time {
	t.Helper()
	at, ok := journalOf(s.Path).memory.VerifiedAt()
	if !ok {
		t.Fatal("the journal is not remembered")
	}
	return at
}
func onlySegment(t *testing.T, s Store) string {
	t.Helper()
	found, e := filepath.Glob(filepath.Join(filepath.Dir(s.Path), "audit-archive", "*.jsonl"))
	if e != nil || len(found) != 1 {
		t.Fatal(found, e)
	}
	return found[0]
}

// patchFile keeps the size and restores the modification time.
func patchFile(t *testing.T, path, from, to string) {
	t.Helper()
	info, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(path)
	at := strings.Index(string(b), from)
	if e != nil || at < 0 || len(from) != len(to) {
		t.Fatal("fixture", at, e)
	}
	f, e := os.OpenFile(path, os.O_RDWR, 0)
	if e != nil {
		t.Fatal(e)
	}
	_, e = f.WriteAt([]byte(to), int64(at))
	if e = errors.Join(e, f.Close(), os.Chtimes(path, info.ModTime(), info.ModTime())); e != nil {
		t.Fatal(e)
	}
}

func TestJournalKeepsVerifiedTail(t *testing.T) {
	s := trustedJournal(t)
	first := verifiedAt(t, s)
	for range 3 {
		if e := lookupOnce(s); e != nil {
			t.Fatal(e)
		}
	}
	if !verifiedAt(t, s).Equal(first) {
		t.Fatal("the original observation timestamp changed")
	}
	if a, e := s.VerifyAudit(context.Background()); e != nil || a.Events != 15 || a.Segments != 1 {
		t.Fatal(a, e)
	}
}

func TestJournalFindsTamperingOnNextWrite(t *testing.T) {
	const allowUpdate, allowDelete = "DROP TRIGGER audit_no_update", "DROP TRIGGER audit_no_delete"
	for name, tamper := range map[string]func(*testing.T, Store){
		"current row bytes": func(t *testing.T, s Store) { patchFile(t, s.Path, "list_cases", "list_casex") },
		"current row": func(t *testing.T, s Store) {
			editJournal(t, s, allowUpdate, "UPDATE audit SET outcome='failed' WHERE seq=6", preventUpdate)
		},
		"missing row": func(t *testing.T, s Store) {
			editJournal(t, s, allowDelete, "DELETE FROM audit WHERE seq=6", preventDelete)
		},
		"swapped rows": func(t *testing.T, s Store) {
			editJournal(t, s, allowUpdate, "UPDATE audit SET seq=-6 WHERE seq=6", "UPDATE audit SET seq=6 WHERE seq=7", "UPDATE audit SET seq=7 WHERE seq=-6", preventUpdate)
		},
		"anchor":         func(t *testing.T, s Store) { editJournal(t, s, "UPDATE audit_anchor SET seq=3") },
		"segment record": func(t *testing.T, s Store) { editJournal(t, s, "DELETE FROM audit_segments") },
		"segment bytes":  func(t *testing.T, s Store) { patchFile(t, onlySegment(t, s), `"ok"`, `"OK"`) },
		"segment cut": func(t *testing.T, s Store) {
			path := onlySegment(t, s)
			info, e := os.Stat(path)
			if e = errors.Join(e, os.Truncate(path, info.Size()-1), os.Chtimes(path, info.ModTime(), info.ModTime())); e != nil {
				t.Fatal(e)
			}
		},
		"segment missing": func(t *testing.T, s Store) {
			if e := os.Remove(onlySegment(t, s)); e != nil {
				t.Fatal(e)
			}
		},
		"segment replaced": func(t *testing.T, s Store) {
			path := onlySegment(t, s)
			b, e := os.ReadFile(path)
			other := path + ".new"
			b[len(b)/2] ^= 1
			if e = errors.Join(e, os.WriteFile(other, b, 0600), os.Rename(other, path)); e != nil {
				t.Fatal(e)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := trustedJournal(t)
			tamper(t, s)
			for range 2 {
				if e := lookupOnce(s); e == nil {
					t.Fatal("a write continued a damaged journal")
				}
			}
			if _, ok := journalOf(s.Path).memory.VerifiedAt(); ok {
				t.Fatal("a damaged journal is still remembered")
			}
		})
	}
}

// Model a change that left every stamp intact by remembering the stamps of the
// damaged file. Full verification must find it even inside the observation window.
func TestJournalVerifiesAgainAfterWindow(t *testing.T) {
	s := trustedJournal(t)
	state := journalOf(s.Path)
	verified := verifiedAt(t, s)
	var tail auditmark.Tail
	root, e := os.OpenRoot(filepath.Dir(s.Path))
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	a, e := s.VerifyAudit(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	tail = auditmark.Tail{Events: a.Events, Head: a.Head, Segments: a.Segments, Current: a.Events - 4}
	checkRememberedTail(t, s, root, tail, verified)
	patchFile(t, s.Path, "list_cases", "list_casex")
	after, e := auditmark.ReadStamp(s.Path, true)
	if e != nil {
		t.Fatal(e)
	}
	segments, e := stampSegments(root, s.Path, []string{filepath.Base(onlySegment(t, s))})
	if e != nil {
		t.Fatal(e)
	}
	before := after
	before.Counter--
	if !state.memory.Remember(before, after, segments, tail, verified) {
		t.Fatal("fixture")
	}
	state.now = func() time.Time { return verified.Add(10*time.Minute - time.Nanosecond) }
	if e = lookupOnce(s); e == nil {
		t.Fatal("matching metadata concealed damaged history")
	}
	if _, ok := state.memory.VerifiedAt(); ok {
		t.Fatal("failed write kept stale journal state")
	}
	if !state.memory.Remember(before, after, segments, tail, verified) {
		t.Fatal("expiry fixture")
	}
	state.now = func() time.Time { return verified.Add(10 * time.Minute) }
	if e = lookupOnce(s); e == nil {
		t.Fatal("the window never ends")
	}
}

func TestJournalVerifiesAfterAnotherProcess(t *testing.T) {
	const key = "AI_ORG_JOURNAL_WRITER_TEST"
	if path := os.Getenv(key); path != "" {
		if e := lookupOnce(Store{Path: path, Projects: map[string]bool{"one": true}}); e != nil {
			t.Fatal(e)
		}
		return
	}
	s := trustedJournal(t)
	first := verifiedAt(t, s)
	cmd := exec.Command(os.Args[0], "-test.run=^TestJournalVerifiesAfterAnotherProcess$")
	cmd.Env = append(os.Environ(), key+"="+s.Path)
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatal(e, string(out))
	}
	if e := lookupOnce(s); e != nil {
		t.Fatal(e)
	}
	if verifiedAt(t, s).Equal(first) {
		t.Fatal("a foreign write was not verified")
	}
	if a, e := s.VerifyAudit(context.Background()); e != nil || a.Events != 13 {
		t.Fatal(a, e)
	}
}

func TestJournalForgetsUnsafeState(t *testing.T) {
	ctx := context.Background()
	failure := errors.New("abandon")
	event := auditEvent{At: 1.5, Actor: "client", Project: "one", Action: "list_cases", Outcome: "ok"}
	for name, change := range map[string]func(*testing.T, Store){
		"failure after an append": func(t *testing.T, s Store) {
			if e := s.changeJournal(ctx, func(db connection, root *os.Root) error {
				return errors.Join(appendEvent(ctx, db, root, event), failure)
			}); !errors.Is(e, failure) {
				t.Fatal(e)
			}
		},
		"cancelled during the write": func(t *testing.T, s Store) {
			c, cancel := context.WithCancel(ctx)
			if e := s.changeJournal(c, func(db connection, root *os.Root) error {
				defer cancel()
				return appendEvent(c, db, root, event)
			}); !errors.Is(e, context.Canceled) {
				t.Fatal(e)
			}
		},
		"archive and append together": func(t *testing.T, s Store) {
			if e := s.changeJournal(ctx, func(db connection, root *os.Root) error {
				a, _, e := history(ctx, db, root)
				return errors.Join(e, rotate(ctx, db, root, a), appendEvent(ctx, db, root, event), appendEvent(ctx, db, root, event))
			}); e != nil {
				t.Fatal(e)
			}
		},
		"unknown trigger": func(t *testing.T, s Store) {
			editJournal(t, s, "CREATE TRIGGER other AFTER INSERT ON audit BEGIN DELETE FROM requests WHERE 0; END")
			if e := lookupOnce(s); e != nil {
				t.Fatal(e)
			}
		},
		"missing guard": func(t *testing.T, s Store) {
			editJournal(t, s, "DROP TRIGGER audit_no_update")
			if e := lookupOnce(s); e != nil {
				t.Fatal(e)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := trustedJournal(t)
			change(t, s)
			if _, ok := journalOf(s.Path).memory.VerifiedAt(); ok {
				t.Fatal("still remembered")
			}
			if e := lookupOnce(s); e != nil {
				t.Fatal(e)
			}
			if _, e := s.VerifyAudit(ctx); e != nil {
				t.Fatal(e)
			}
		})
	}
}

func TestJournalQueueHonoursCancellation(t *testing.T) {
	s := trustedJournal(t)
	release, e := auditmark.GateFor(s.Path).Acquire(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if e = s.recordLookup(ctx, journalReader, "one", "list_cases", "", "ok"); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(e)
	}
	verifiedAt(t, s) // Nothing was written, so the tail is still valid.
	release()
	if e = lookupOnce(s); e != nil {
		t.Fatal(e)
	}
}

func TestJournalParallelAcrossRotation(t *testing.T) {
	s := testJournal(t, legacyUpdateGuard)
	fillJournal(t, s, rotateAfter-20)
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			if e := lookupOnce(s); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	if a, e := s.VerifyAudit(context.Background()); e != nil || a.Events != rotateAfter+44 || a.Segments != 1 {
		t.Fatal(a, e)
	}
	verifiedAt(t, s)
}

// fillJournal appends events to an empty journal without verifying each one.
func fillJournal(t *testing.T, s Store, count int) {
	t.Helper()
	last := strings.Repeat("0", 64)
	if e := withDB(s.Path, readWrite, func(db connection) error {
		return db.transaction(true, func() error {
			for i := range count {
				v := auditEvent{Seq: int64(i + 1), At: 1.5, Actor: "client", Project: "one", Action: "list_cases", Outcome: "ok", Previous: last}
				v.Hash = v.proof()
				last = v.Hash
				if e := db.rows(insertSQL, nil, strconv.Itoa(i+1), "1.5", v.Actor, v.Project, v.Action, v.Target, v.Outcome, v.Previous, v.Hash); e != nil {
					return e
				}
			}
			return nil
		})
	}); e != nil {
		t.Fatal(e)
	}
}

func checkRememberedTail(t *testing.T, s Store, root *os.Root, tail auditmark.Tail, verified time.Time) {
	t.Helper()
	state := journalOf(s.Path)
	after, e := auditmark.ReadStamp(s.Path, true)
	if e != nil {
		t.Fatal(e)
	}
	segments, e := stampSegments(root, s.Path, []string{filepath.Base(onlySegment(t, s))})
	if e != nil {
		t.Fatal(e)
	}
	before := after
	before.Counter--
	tail.Events++
	if !state.memory.Remember(before, after, segments, tail, verified) {
		t.Fatal("fixture")
	}
	if e = lookupOnce(s); e == nil {
		t.Fatal("accepted inconsistent remembered event count")
	}
	if _, ok := state.memory.VerifiedAt(); ok {
		t.Fatal("retained inconsistent tail")
	}
}
