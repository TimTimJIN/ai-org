package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var errUnverified = errors.New("audit content differs from the verified journal")

// verifiedJournal remembers the exact bytes, as SHA-256 digests, that passed the
// full verification in this process. Every append still reads every segment
// file and every current row. Verification is a pure function of those bytes,
// so equal bytes need no second parse. File metadata and time are not used.
// Any difference falls back to the full verification, which decides.
type verifiedJournal struct {
	segments []verifiedSegment
	current  verifiedRows
}

type verifiedSegment struct {
	row           string // The audit_segments row, including the file digest.
	before, after AuditSummary
}

type verifiedRows struct {
	count         int64
	digest        [sha256.Size]byte
	before, after AuditSummary
}

// history has the same result as the package function history.
func (t *verifiedJournal) history(ctx context.Context, db connection, root *os.Root) (AuditSummary, int64, error) {
	s, n, next, err := t.read(ctx, db, root)
	if errors.Is(err, errUnverified) {
		s, n, next, err = new(verifiedJournal).read(ctx, db, root)
	}
	if err != nil {
		*t = verifiedJournal{}
		return AuditSummary{}, 0, err
	}
	*t = next
	return s, n, nil
}

func (t *verifiedJournal) read(ctx context.Context, db connection, root *os.Root) (AuditSummary, int64, verifiedJournal, error) {
	var next verifiedJournal
	s := AuditSummary{Head: strings.Repeat("0", 64)}
	if err := ctx.Err(); err != nil {
		return s, 0, next, err
	}
	if err := db.rows(archivedSQL, func(b []byte) error {
		v := verifiedSegment{row: string(b), before: s}
		if err := t.segment(ctx, root, b, &s); err != nil {
			return err
		}
		v.after = s
		next.segments = append(next.segments, v)
		return nil
	}); err != nil {
		return s, 0, next, err
	}
	if err := checkAnchor(db, s); err != nil {
		return s, 0, next, err
	}
	rows, err := t.current.read(ctx, db, s)
	next.current = rows
	if err != nil {
		return s, 0, next, err
	}
	return rows.after, rows.count, next, ctx.Err()
}

func (t *verifiedJournal) segment(ctx context.Context, root *os.Root, b []byte, s *AuditSummary) error {
	i := s.Segments
	if i >= len(t.segments) || t.segments[i].row != string(b) || t.segments[i].before != *s {
		return s.segment(ctx, root, b, nil)
	}
	if err := sameSegment(ctx, root, b); err != nil {
		return err
	}
	*s = t.segments[i].after
	return nil
}

// sameSegment reads the whole file. The digest in b belongs to bytes that
// this process already verified from the same starting point.
func sameSegment(ctx context.Context, root *os.Root, b []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var part struct{ Name, Digest string }
	if json.Unmarshal(b, &part) != nil || !segmentName.MatchString(part.Name) {
		return ErrAudit
	}
	name := filepath.Join("audit-archive", part.Name)
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return ErrAudit
	}
	f, err := root.Open(name)
	if err != nil {
		return ErrAudit
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil || hex.EncodeToString(h.Sum(nil)) != part.Digest {
		return ErrAudit
	}
	return nil
}

// read hashes every current row. Rows after the verified prefix are parsed
// and chained only once the digest of that prefix has matched.
func (v verifiedRows) read(ctx context.Context, db connection, s AuditSummary) (verifiedRows, error) {
	next := verifiedRows{before: s}
	if v.before != s {
		v = verifiedRows{}
	}
	h := sha256.New()
	var size [8]byte
	err := db.rows(currentSQL, func(b []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		binary.LittleEndian.PutUint64(size[:], uint64(len(b)))
		h.Write(size[:])
		h.Write(b)
		next.count++
		if next.count > v.count {
			return s.consume(ctx, b, nil)
		}
		if next.count == v.count {
			if [sha256.Size]byte(h.Sum(nil)) != v.digest {
				return errUnverified
			}
			s = v.after
		}
		return nil
	})
	if err == nil && next.count < v.count {
		err = errUnverified
	}
	next.after = s
	h.Sum(next.digest[:0])
	return next, err
}
