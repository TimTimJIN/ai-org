package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

type JobStatus struct {
	ID      string  `json:"id"`
	Project string  `json:"project"`
	Status  string  `json:"status"`
	Detail  *string `json:"detail"`
	Updated float64 `json:"updated"`
}
type OfflineStatus struct {
	URL   string       `json:"mcp_url"`
	Jobs  []JobStatus  `json:"jobs"`
	Audit AuditSummary `json:"audit"`
}

const statusRows = `SELECT json_object('id',id,'project',project,'status',status,'detail',detail,
 'updated',json(printf('%!.17g',updated))) FROM jobs ORDER BY created DESC LIMIT 30`

// FixtureStatus is local-only. Never expose this cross-project report to RPC.
func (s Store) FixtureStatus(ctx context.Context) (OfflineStatus, error) {
	report := OfflineStatus{URL: "https://example.invalid/mcp", Jobs: []JobStatus{}}
	root, err := os.OpenRoot(filepath.Dir(s.Path))
	if err != nil {
		return OfflineStatus{}, ErrStorage
	}
	defer root.Close()
	err = withDB(s.Path, readOnly, func(db connection) error {
		return db.transaction(false, func() error {
			a, _, e := history(ctx, db, root)
			if e != nil {
				return e
			}
			report.Audit = a
			return db.rows(statusRows, func(b []byte) error {
				var j JobStatus
				if json.Unmarshal(b, &j) != nil || !jobID.MatchString(j.ID) || !projectID.MatchString(j.Project) || j.Status == "" {
					return ErrStorage
				}
				report.Jobs = append(report.Jobs, j)
				return ctx.Err()
			})
		})
	})
	if err != nil {
		return OfflineStatus{}, err
	}
	return report, nil
}

// Match the legacy server's nonblocking exclusive lock on byte zero.
// Hold it until after commit. Windows releases the lock on handle close.
func (s Store) ArchiveWhileStopped(ctx context.Context) (ArchiveResult, error) {
	var result ArchiveResult
	e := s.whileStopped(func() error {
		var err error
		result, err = s.ArchiveAudit(ctx)
		return err
	})
	return result, e
}
func (s Store) whileStopped(fn func() error) error {
	if s.Held {
		return fn()
	}
	f, err := s.lock()
	if err != nil {
		return err
	}
	defer f.Close()
	return fn()
}

func (s Store) lock() (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(filepath.Dir(s.Path), "server.lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, ErrStorage
	}
	var ov syscall.Overlapped
	ok, _, _ := kernel.NewProc("LockFileEx").Call(f.Fd(), 3, 0, 1, 0, uintptr(unsafe.Pointer(&ov)))
	if ok == 0 {
		f.Close()
		return nil, ErrStorage
	}
	return f, nil
}
