package mcp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strconv"
)

const rotateAfter = 5000
const preventUpdate = "CREATE TRIGGER audit_no_update BEFORE UPDATE ON audit BEGIN SELECT RAISE(ABORT, 'append only'); END"
const preventDelete = "CREATE TRIGGER audit_no_delete BEFORE DELETE ON audit BEGIN SELECT RAISE(ABORT, 'append only'); END"

// Write and flush before publishing metadata. An aborted transaction can leave
// an unreferenced file. Never remove it on an ambiguous SQLite commit result.
func exportAudit(ctx context.Context, db connection, root *os.Root) (string, string, error) {
	const dir = "audit-archive"
	if err := root.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return "", "", ErrRotation
	}
	info, err := root.Lstat(dir)
	if err != nil || !info.IsDir() {
		return "", "", ErrRotation
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	name := hex.EncodeToString(nonce[:]) + ".jsonl"
	f, err := root.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", "", ErrRotation
	}
	h := sha256.New()
	w := io.MultiWriter(f, h)
	err = db.rows(currentSQL, func(row []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err := w.Write(append(row, '\n'))
		return err
	})
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return "", "", ErrRotation
	}
	return name, hex.EncodeToString(h.Sum(nil)), nil
}

// The caller owns a BEGIN IMMEDIATE transaction. Verify the newly referenced
// file against the previous chain before allowing any append to commit.
func rotate(ctx context.Context, db connection, root *os.Root, before AuditSummary) error {
	db.mark.drop()
	name, digest, err := exportAudit(ctx, db, root)
	if err != nil {
		return err
	}
	last := strconv.FormatInt(before.Events, 10)
	if db.rows("INSERT INTO audit_segments(name,sha256,last_seq) VALUES(?,?,?)", nil, name, digest, last) != nil ||
		db.rows("UPDATE audit_anchor SET seq=?,hash=? WHERE id=1", nil, last, before.Head) != nil {
		return ErrRotation
	}
	for _, stmt := range []string{"DROP TRIGGER audit_no_delete", "DELETE FROM audit", preventDelete} {
		if db.rows(stmt, nil) != nil {
			return ErrRotation
		}
	}
	after, n, err := history(ctx, db, root)
	before.Segments++
	if err != nil || n != 0 || after != before {
		return ErrRotation
	}
	return ctx.Err()
}
