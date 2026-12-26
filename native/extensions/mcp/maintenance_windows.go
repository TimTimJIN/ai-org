package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"ai-org/native/internal/auditmark"
)

type ArchiveResult struct {
	Archived int64  `json:"archived"`
	File     string `json:"file,omitempty"`
	Head     string `json:"head,omitempty"`
}

// Journal mutations share a single SQLite write reservation from first read
// until commit. Only for offline migration copies. Writers in this process
// queue in order before they compete for the reservation.
func (s Store) changeJournal(ctx context.Context, fn func(connection, *os.Root) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	release, err := auditmark.GateFor(s.Path).Acquire(ctx)
	if err != nil {
		return err
	}
	defer release()
	mark := &journalMark{state: journalOf(s.Path)}
	committed := false
	defer func() {
		if !committed {
			mark.state.memory.Forget()
		}
	}()
	root, err := os.OpenRoot(filepath.Dir(s.Path))
	if err != nil {
		return ErrStorage
	}
	defer root.Close()
	err = withDB(s.Path, readWrite, func(db connection) error {
		db.mark = mark
		return db.transaction(true, func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			mark.begin(db, root, s.Path)
			if err := fn(db, root); err != nil {
				return err
			}
			mark.settle(db)
			return ctx.Err()
		})
	})
	if err != nil {
		return err
	}
	committed = true
	mark.remember(root, s.Path)
	return nil
}

// ArchiveAudit publishes the current segment, if any. Physical compaction
// is intentionally separate from this logical operation.
func (s Store) ArchiveAudit(ctx context.Context) (ArchiveResult, error) {
	var report ArchiveResult
	err := s.changeJournal(ctx, func(db connection, root *os.Root) error {
		a, n, e := history(ctx, db, root)
		if e != nil || n == 0 {
			return e
		}
		if e = rotate(ctx, db, root, a); e != nil {
			return e
		}
		name, e := db.one("SELECT name FROM audit_segments WHERE last_seq=?", strconv.FormatInt(a.Events, 10))
		if e != nil || !segmentName.Match(name) {
			return ErrRotation
		}
		report = ArchiveResult{n, string(name), a.Head}
		return nil
	})
	if err != nil {
		return ArchiveResult{}, err
	}
	return report, nil
}

// The legacy sampler uses a spaced JSON array. Both identifiers use a
// restricted ASCII alphabet, so no user-controlled JSON syntax can enter it.
func (s Store) SamplePending(ctx context.Context, actor, project string) (bool, error) {
	return s.samplePending(ctx, actor, project, time.Now)
}
func (s Store) samplePending(ctx context.Context, actor, project string, clock func() time.Time) (bool, error) {
	if !projectID.MatchString(actor) || !projectID.MatchString(project) || !s.Projects[project] {
		return false, ErrUnavailable
	}
	added := false
	err := s.changeJournal(ctx, func(db connection, root *os.Root) error {
		return sampleWithin(ctx, db, root, actor, project, clock, &added)
	})
	return added && err == nil, err
}
func sampleWithin(ctx context.Context, db connection, root *os.Root, actor, project string, clock func() time.Time, added *bool) error {
	const action = "oauth.request"
	key := "[\"" + actor + "\", \"" + project + "\", \"" + action + "\", \"pending\"]"
	now := clock()
	at := float64(now.Unix()) + float64(now.Nanosecond())/1e9
	stamp := strconv.FormatFloat(at, 'f', -1, 64)
	last, e := db.one("SELECT CASE WHEN typeof(at)='real' THEN printf('%!.17g',at) END FROM audit_samples WHERE key=?", key)
	if e != nil && e != ErrUnavailable {
		return e
	}
	if e == nil {
		prev, err := strconv.ParseFloat(string(last), 64)
		if err != nil || prev < 0 || prev > at {
			return ErrAudit
		}
		if at-prev < 60 {
			return nil
		}
	}
	event := auditEvent{Actor: actor, Project: project, Action: action, Outcome: "pending", At: at}
	if e := appendEvent(ctx, db, root, event); e != nil {
		return e
	}
	if e := db.rows("INSERT OR REPLACE INTO audit_samples(key,at) VALUES(?,CAST(? AS REAL))", nil, key, stamp); e != nil {
		return e
	}
	b, e := db.one("SELECT 1 FROM audit_samples WHERE key=? AND at=CAST(? AS REAL)", key, stamp)
	if e != nil || string(b) != "1" {
		return ErrAudit
	}
	*added = true
	return nil
}
