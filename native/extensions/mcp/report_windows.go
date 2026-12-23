package mcp

import (
	"ai-org/native/internal/casestore"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"unicode/utf8"
)

// FixtureReport returns approved synthetic Markdown only. It cannot select
// a local path, an output name or the publishing identity.
type FixtureReport func(context.Context, string, func() error) ([]byte, error)

func (w ResearchWorker) RunReportFixture(ctx context.Context, report FixtureReport) (WorkerStep, error) {
	if report == nil {
		return WorkerStep{}, ErrStorage
	}
	return singleStep(w.runFixture(ctx, nil, report))
}

// Reserve SQLite before taking the case gate (same ordering as Pause). Keep
// both through COMMIT. Uncommitted rows are rolled back on connection close.
func (r *execution) publishReport(ctx context.Context, f *casestore.Store, task string, body []byte) error {
	limit := casestore.MaxBytes
	if r.pc != nil {
		limit = maxArtifact
	}
	if len(body) == 0 || len(body) > limit || !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 {
		return ErrArguments
	}
	s := r.worker.Queue.Service.DB
	root, e := os.OpenRoot(filepath.Dir(s.Path))
	if e != nil {
		return ErrStorage
	}
	defer root.Close()
	return withDB(s.Path, readWrite, func(db connection) error {
		if e := db.rows("BEGIN IMMEDIATE", nil); e != nil {
			return e
		}
		j := r.job
		current, e := r.readTask(db)
		if e != nil || string(current) != task {
			return ErrDenied
		}
		name := "research-" + j.ID + ".md"
		if r.pc != nil {
			name = r.pc.Request.Operation + "-" + j.ID + ".md"
		}
		if _, e := db.one(byFilename, j.Project, j.Case, name); e != ErrUnavailable {
			return ErrStorage
		}
		return r.edit.WithWrite(r.token, func() error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return r.publishLocked(ctx, f, db, root, name, body)
		})
	})
}

func (r *execution) publishLocked(ctx context.Context, f *casestore.Store, db connection, root *os.Root, name string, body []byte) error {
	path := "outputs/" + name
	create := f.Create
	if r.pc != nil {
		create = f.CreatePCOutput
	}
	if e := create(path, body); e != nil {
		return e
	}
	_, file, e := f.OpenSource(path)
	if e != nil {
		return e
	}
	defer file.Close()
	actual, e := io.ReadAll(io.LimitReader(file, int64(len(body))+1))
	if e != nil || !bytes.Equal(body, actual) {
		return ErrStorage
	}
	digest := sha256.Sum256(actual)
	meta := published{r.job.Case, name, int64(len(actual)), hex.EncodeToString(digest[:])}
	if _, e = publish(ctx, db, root, r.job.Project, meta, "worker"); e != nil {
		return e
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return db.rows("COMMIT", nil)
}
