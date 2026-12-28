package mcp

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ai-org/native/internal/auditmark"
)

// journalState holds what this process verified and committed for one
// database. It is never written to disk.
type journalState struct {
	memory   auditmark.Memory
	verified verifiedJournal // Guarded by the gate of the database.
	now      func() time.Time
}

var journals sync.Map

func journalOf(path string) *journalState {
	v, _ := journals.LoadOrStore(strings.ToLower(filepath.Clean(path)), &journalState{now: time.Now})
	return v.(*journalState)
}

// journalMark follows one write transaction. Every append verifies the full
// history. While the database and every segment look unchanged since the last
// append here, the verified tail must also equal the remembered one. Without
// a usable remembered tail, only the full verification applies.
type journalMark struct {
	state    *journalState
	before   auditmark.Stamp
	segments map[string]auditmark.Stamp
	tail     auditmark.Tail
	verified time.Time
	usable   bool // The stamps were sampled before any verification.
	known    bool // tail is verified up to this point of the transaction.
	appended bool
}

// begin runs under the write reservation, so no cooperating writer can move
// the database between the sample and the commit.
func (m *journalMark) begin(db connection, root *os.Root, path string) {
	var names []string
	if db.rows("SELECT name FROM audit_segments", func(b []byte) error {
		if !segmentName.Match(b) {
			return ErrAudit
		}
		names = append(names, string(b))
		return nil
	}) != nil {
		return
	}
	var err error
	if m.before, err = auditmark.ReadStamp(path, true); err != nil {
		return
	}
	if m.segments, err = stampSegments(root, path, names); err != nil {
		return
	}
	m.usable = true
	if m.tail, m.known = m.state.memory.Recall(m.state.now(), m.before, m.segments); m.known {
		m.verified, m.known = m.state.memory.VerifiedAt()
	}
}

func stampSegments(root *os.Root, path string, names []string) (map[string]auditmark.Stamp, error) {
	const dir = "audit-archive"
	found := make(map[string]auditmark.Stamp, len(names))
	if len(names) == 0 {
		return found, nil
	}
	if info, err := root.Lstat(dir); err != nil || !info.IsDir() {
		return nil, ErrAudit
	}
	for _, name := range names {
		stamp, err := auditmark.ReadStamp(filepath.Join(filepath.Dir(path), dir, name), false)
		if err != nil {
			return nil, err
		}
		found[name] = stamp
	}
	return found, nil
}

// Always read the entire history before appending. A remembered tail is
// secondary evidence only: matching file metadata cannot authorize a write.
func (m *journalMark) history(ctx context.Context, db connection, root *os.Root) (AuditSummary, int64, error) {
	if m == nil {
		return history(ctx, db, root)
	}
	summary, n, err := m.state.verified.history(ctx, db, root)
	if err != nil {
		return summary, n, err
	}
	if m.known && m.tail.Current < rotateAfter {
		observed := auditmark.Tail{Events: summary.Events, Head: summary.Head, Segments: summary.Segments, Current: n}
		if observed != m.tail {
			return AuditSummary{}, 0, ErrAudit
		}
	} else {
		m.known, m.verified = false, m.state.now()
	}
	return summary, n, nil
}

func (m *journalMark) wrote(e auditEvent, segments int, current int64) {
	if m != nil && m.usable {
		m.tail = auditmark.Tail{Events: e.Seq, Head: e.Hash, Segments: segments, Current: current}
		m.known, m.appended = true, true
	}
}

// drop skips the tail comparison for the rest of the transaction and the next one.
func (m *journalMark) drop() {
	if m != nil {
		m.usable, m.known = false, false
	}
}

// settle runs last in the transaction. An extra trigger could rewrite earlier
// events after the append, so a database with one is never remembered.
func (m *journalMark) settle(db connection) {
	if !m.appended || !m.usable {
		return
	}
	seen := map[string]bool{}
	err := db.rows("SELECT sql FROM sqlite_master WHERE type='trigger'", func(b []byte) error {
		seen[strings.Join(strings.Fields(string(b)), " ")] = true
		return nil
	})
	if err != nil || !maps.Equal(seen, map[string]bool{preventUpdate: true, preventDelete: true}) {
		m.drop()
	}
}

// remember runs after the commit and after the connection is closed.
func (m *journalMark) remember(root *os.Root, path string) {
	if m.usable && !m.appended {
		return // A changed database no longer matches the remembered stamp.
	}
	m.state.memory.Forget()
	if !m.usable {
		return
	}
	names := make([]string, 0, len(m.segments))
	for name := range m.segments {
		names = append(names, name)
	}
	after, err := auditmark.ReadStamp(path, true)
	if err != nil {
		return
	}
	segments, err := stampSegments(root, path, names)
	if err != nil || !maps.Equal(segments, m.segments) {
		return
	}
	m.state.memory.Remember(m.before, after, segments, m.tail, m.verified)
}
