package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// Match rc.11's empty storage contract. These statements only run on a
// freshly created, exclusive database. There is no migration of existing data.
var fixtureSchema = []string{
	"CREATE TABLE oauth(kind TEXT, proof TEXT, client TEXT, data TEXT, expires REAL, PRIMARY KEY(kind,proof))",
	"CREATE TABLE cases(case_id TEXT PRIMARY KEY, project TEXT NOT NULL)",
	"CREATE TABLE requests(project TEXT, key TEXT, fingerprint TEXT, result TEXT, PRIMARY KEY(project,key))",
	"CREATE INDEX request_draft ON requests(project,json_extract(result,'$.draft_id'))",
	"CREATE TABLE jobs(id TEXT PRIMARY KEY, project TEXT, case_id TEXT, profile TEXT, task TEXT, status TEXT, detail TEXT, created REAL, updated REAL)",
	"CREATE TABLE job_authority(id TEXT PRIMARY KEY, client TEXT, control_id TEXT)",
	"CREATE TABLE pc_authority(id TEXT PRIMARY KEY, family TEXT NOT NULL)",
	"CREATE TABLE remote_pauses(case_id TEXT PRIMARY KEY, project TEXT, request_id TEXT)",
	"CREATE TABLE artifacts(id TEXT PRIMARY KEY, project TEXT, case_id TEXT, name TEXT, size INTEGER, sha256 TEXT)",
	"CREATE TABLE audit(seq INTEGER PRIMARY KEY, at REAL, actor TEXT, project TEXT, action TEXT, target TEXT, outcome TEXT, previous TEXT, hash TEXT)",
	"CREATE TABLE audit_anchor(id INTEGER PRIMARY KEY CHECK(id=1), seq INTEGER, hash TEXT)",
	"CREATE TABLE audit_segments(name TEXT PRIMARY KEY, sha256 TEXT, last_seq INTEGER)",
	"CREATE TABLE audit_samples(key TEXT PRIMARY KEY, at REAL)",
	"CREATE TRIGGER audit_no_update BEFORE UPDATE ON audit BEGIN SELECT RAISE(ABORT, 'append only'); END",
	preventDelete,
}

// NewFixture creates a private, random directory under the OS temporary
// directory. Never accept a caller-selected path or open a live installation.
func NewFixture(ctx context.Context) (string, error) {
	if e := ctx.Err(); e != nil {
		return "", e
	}
	temp, e := filepath.EvalSymlinks(os.TempDir())
	if e != nil || !filepath.IsAbs(temp) {
		return "", ErrStorage
	}
	dir, e := os.MkdirTemp(temp, "ai-org-mcp-fixture-")
	if e != nil {
		return "", ErrStorage
	}
	if e = initEmpty(ctx, dir); e != nil {
		return "", e
	}
	return dir, nil
}

func initEmpty(ctx context.Context, dir string) error {
	path := filepath.Join(dir, "state.sqlite3")
	if e := os.Mkdir(filepath.Join(dir, "cases"), 0700); e != nil {
		return ErrStorage
	}
	if e := exclusiveFile(path, nil); e != nil {
		return e
	}
	if e := withDB(path, readWrite, func(db connection) error {
		return db.transaction(true, func() error {
			for _, stmt := range fixtureSchema {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if e := db.rows(stmt, nil); e != nil {
					return e
				}
			}
			return db.rows("INSERT INTO audit_anchor VALUES(1,0,?)", nil, strings.Repeat("0", 64))
		})
	}); e != nil {
		return e
	}
	// Verify on an independent connection. The marker is the final publication.
	summary, e := (Store{Path: path}).VerifyAudit(ctx)
	if e != nil || summary.Events != 0 || summary.Segments != 0 {
		return ErrStorage
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return exclusiveFile(filepath.Join(dir, "synthetic.marker"), []byte("temporary-only"))
}
func exclusiveFile(path string, b []byte) error {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return ErrStorage
	}
	if len(b) != 0 {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil || closeErr != nil {
		return ErrStorage
	}
	return nil
}
