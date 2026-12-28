package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// bothHistories runs the remembered and the full verification on one snapshot.
func bothHistories(t *testing.T, s Store, v *verifiedJournal) (AuditSummary, error) {
	t.Helper()
	root, e := os.OpenRoot(filepath.Dir(s.Path))
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	var full AuditSummary
	var fullErr error
	if e := withDB(s.Path, readWrite, func(db connection) error {
		var n int64
		full, n, fullErr = history(context.Background(), db, root)
		for range 2 {
			got, m, e := v.history(context.Background(), db, root)
			if got != full || m != n || (e == nil) != (fullErr == nil) {
				t.Errorf("remembered %v %d %v, full %v %d %v", got, m, e, full, n, fullErr)
			}
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	return full, fullErr
}

// rechain rewrites the hashes from the first current row, so a changed journal
// passes the unkeyed verification again.
func rechain(t *testing.T, s Store) {
	t.Helper()
	root, e := os.OpenRoot(filepath.Dir(s.Path))
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	if e := withDB(s.Path, readWrite, func(db connection) error {
		previous, e := db.one("SELECT hash FROM audit_anchor")
		if e != nil {
			return e
		}
		head := string(previous)
		for seq := int64(5); seq <= 9; seq++ {
			b, e := db.one(fmt.Sprintf("SELECT json_object('seq',seq,'at',json(printf('%%!.17g',at)),'actor',actor,'project',project,'action',action,'target',target,'outcome',outcome,'previous',previous,'hash',hash) FROM audit WHERE seq=%d", seq))
			if e != nil {
				return e
			}
			var v auditEvent
			if e := json.Unmarshal(b, &v); e != nil {
				return e
			}
			v.Previous = head
			head = v.proof()
			if e := db.rows(fmt.Sprintf("UPDATE audit SET previous='%s', hash='%s' WHERE seq=%d", v.Previous, head, seq), nil); e != nil {
				return e
			}
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

func TestVerifiedJournalMatchesFullVerification(t *testing.T) {
	const allowUpdate, allowDelete = "DROP TRIGGER audit_no_update", "DROP TRIGGER audit_no_delete"
	type scenario struct {
		valid  bool
		change func(*testing.T, Store)
	}
	cases := map[string]scenario{
		"unchanged": {true, func(*testing.T, Store) {}},
		"appended": {true, func(t *testing.T, s Store) {
			if e := lookupOnce(s); e != nil {
				t.Fatal(e)
			}
		}},
		"archived": {true, func(t *testing.T, s Store) {
			if _, e := s.ArchiveAudit(context.Background()); e != nil {
				t.Fatal(e)
			}
		}},
		"last row missing": {true, func(t *testing.T, s Store) {
			editJournal(t, s, allowDelete, "DELETE FROM audit WHERE seq=9")
		}},
		"rewritten chain": {true, func(t *testing.T, s Store) {
			editJournal(t, s, allowUpdate, "UPDATE audit SET actor='other' WHERE seq=6")
			rechain(t, s)
		}},
		"segment and digest changed": {false, func(t *testing.T, s Store) {
			path := onlySegment(t, s)
			patchFile(t, path, `"ok"`, `"OK"`)
			b, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			editJournal(t, s, "DROP TRIGGER IF EXISTS audit_segments_no_update", fmt.Sprintf("UPDATE audit_segments SET sha256='%x'", sha256.Sum256(b)))
		}},
		"segment bytes": {false, func(t *testing.T, s Store) { patchFile(t, onlySegment(t, s), `"ok"`, `"OK"`) }},
		"segment record": {false, func(t *testing.T, s Store) {
			editJournal(t, s, "DELETE FROM audit_segments")
		}},
		"anchor": {false, func(t *testing.T, s Store) { editJournal(t, s, "UPDATE audit_anchor SET seq=3") }},
		"damaged row after the prefix": {false, func(t *testing.T, s Store) {
			if e := lookupOnce(s); e != nil {
				t.Fatal(e)
			}
			editJournal(t, s, allowUpdate, "UPDATE audit SET actor='other' WHERE seq=11")
		}},
	}
	for seq := 5; seq <= 9; seq++ {
		for _, set := range []string{"at=at+1", "at=CAST(at AS BLOB)", "actor='x'", "project='x'", "action='x'", "target='x'", "outcome='x'", "previous=hash", "hash=previous", "seq=seq+100"} {
			cases[fmt.Sprintf("row %d %s", seq, set)] = scenario{false, func(t *testing.T, s Store) {
				editJournal(t, s, allowUpdate, fmt.Sprintf("UPDATE audit SET %s WHERE seq=%d", set, seq))
			}}
		}
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := trustedJournal(t)
			var v verifiedJournal
			if a, e := bothHistories(t, s, &v); e != nil || a.Events != 9 || v.current.count != 5 || len(v.segments) != 1 {
				t.Fatal(a, e, v)
			}
			c.change(t, s)
			if _, e := bothHistories(t, s, &v); (e == nil) != c.valid {
				t.Fatal("full verification", e)
			}
		})
	}
}

// The remembered results are used only for equal content. Marked results show
// which parts were not parsed again.
func TestVerifiedJournalReusesEqualContent(t *testing.T) {
	s := trustedJournal(t)
	v := &journalOf(s.Path).verified
	if len(v.segments) != 1 || v.current.count != 4 {
		t.Fatal(len(v.segments), v.current.count)
	}
	root, e := os.OpenRoot(filepath.Dir(s.Path))
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	read := func() (a AuditSummary, e error) {
		e = withDB(s.Path, readWrite, func(db connection) error {
			var e error
			a, _, e = v.history(context.Background(), db, root)
			return e
		})
		return a, e
	}
	if a, e := read(); e != nil || a.Events != 9 || v.current.count != 5 {
		t.Fatal(a, e, v.current.count)
	}
	// Equal rows after another starting point are parsed again.
	v.current.before.Segments, v.current.after.Head = 7, "marked"
	if a, e := read(); e != nil || a.Head == "marked" {
		t.Fatal("rows of another starting point were reused", a, e)
	}
	v.segments[0].before.Head, v.segments[0].after.Events = "other", 99
	if a, e := read(); e != nil || a.Events != 9 {
		t.Fatal("a segment of another starting point was reused", a, e)
	}
	v.current.after.Head = "marked"
	if a, e := read(); e != nil || a.Head != "marked" {
		t.Fatal("current rows were parsed again", a, e)
	}
	v.segments[0].after.Events = 99
	if _, e := read(); e == nil {
		t.Fatal("the segment was parsed again")
	}
	if len(v.segments) != 0 || v.current.count != 0 {
		t.Fatal("a failed verification is still remembered")
	}
}
