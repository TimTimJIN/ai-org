package mcp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

var ErrAudit = errors.New("invalid audit history")
var ErrRotation = errors.New("audit rotation failed")
var segmentName = regexp.MustCompile("^[a-f0-9]{32}[.]jsonl$")

type AuditSummary struct {
	Events   int64  `json:"events"`
	Head     string `json:"head"`
	Segments int    `json:"segments"`
}
type auditEvent struct {
	Seq                                                     int64
	At                                                      float64
	Actor, Project, Action, Target, Outcome, Previous, Hash string
}

// The legacy digest covers a compact ASCII JSON array. Unix timestamps use
// Python float repr (whole seconds keep .0); strings use UTF-16 escape pairs.
func (e auditEvent) proof() string {
	stamp := strconv.FormatFloat(e.At, 'f', -1, 64)
	if e.At >= 1e16 || (e.At > 0 && e.At < 1e-4) {
		stamp = strconv.FormatFloat(e.At, 'e', -1, 64)
	} else if !strings.Contains(stamp, ".") {
		stamp += ".0"
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode([]string{e.Actor, e.Project, e.Action, e.Target, e.Outcome, e.Previous})
	var ascii strings.Builder
	ascii.WriteString("[" + stamp + ",")
	for _, r := range strings.TrimSpace(buf.String())[1:] {
		if r < 127 {
			ascii.WriteRune(r)
			continue
		}
		for _, v := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&ascii, "\\u%04x", v)
		}
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(ascii.String())))
}
func (s *AuditSummary) consume(ctx context.Context, b []byte, visit func(auditEvent)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateEventFields(b); err != nil {
		return err
	}
	var e auditEvent
	if json.Unmarshal(b, &e) != nil || e.Seq != s.Events+1 || e.Previous != s.Head || e.At < 0 || math.IsInf(e.At, 0) || e.Hash != e.proof() {
		return ErrAudit
	}
	s.Events = e.Seq
	s.Head = e.Hash
	if visit != nil {
		visit(e)
	}
	return nil
}

func (s *AuditSummary) segment(ctx context.Context, root *os.Root, b []byte, visit func(auditEvent)) error {
	var part struct {
		Name, Digest string
		Last         int64
	}
	if json.Unmarshal(b, &part) != nil || !segmentName.MatchString(part.Name) || part.Last <= s.Events {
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
	scan := bufio.NewScanner(io.TeeReader(f, h))
	scan.Buffer(make([]byte, 4096), 1<<20)
	for scan.Scan() {
		if err := s.consume(ctx, scan.Bytes(), visit); err != nil {
			return err
		}
	}
	if scan.Err() != nil || hex.EncodeToString(h.Sum(nil)) != part.Digest || s.Events != part.Last {
		return ErrAudit
	}
	s.Segments++
	return nil
}

const archivedSQL = "SELECT json_object('name',name,'digest',sha256,'last',last_seq) FROM audit_segments ORDER BY last_seq"
const anchorSQL = "SELECT json_object('seq',seq,'hash',hash) FROM audit_anchor WHERE id=1"

// Explicit printf avoids SQLite JSON's shorter default decimal rendering.
const currentSQL = `SELECT json_object('seq',seq,'at',CASE WHEN typeof(at)='real' THEN json(printf('%!.17g',at)) END,
 'actor',actor,'project',project,'action',action,'target',target,
 'outcome',outcome,'previous',previous,'hash',hash)
 FROM audit ORDER BY seq`

func history(ctx context.Context, db connection, root *os.Root) (AuditSummary, int64, error) {
	return visitHistory(ctx, db, root, nil)
}

// The observer may update private accumulators only. Discard all observed
// results if a later segment checksum, anchor or event fails verification.
func visitHistory(ctx context.Context, db connection, root *os.Root, visit func(auditEvent)) (AuditSummary, int64, error) {
	s := AuditSummary{Head: strings.Repeat("0", 64)}
	if err := ctx.Err(); err != nil {
		return AuditSummary{}, 0, err
	}
	if err := db.rows(archivedSQL, func(b []byte) error { return s.segment(ctx, root, b, visit) }); err != nil {
		return AuditSummary{}, 0, err
	}
	if err := checkAnchor(db, s); err != nil {
		return AuditSummary{}, 0, err
	}
	archived := s.Events
	if err := db.rows(currentSQL, func(b []byte) error { return s.consume(ctx, b, visit) }); err != nil {
		return AuditSummary{}, 0, err
	}
	return s, s.Events - archived, ctx.Err()
}

// checkAnchor compares the end of the archived part with the stored anchor.
func checkAnchor(db connection, s AuditSummary) error {
	b, err := db.one(anchorSQL)
	var a struct {
		Seq  *int64
		Hash string
	}
	if err != nil || json.Unmarshal(b, &a) != nil || a.Seq == nil || *a.Seq != s.Events || a.Hash != s.Head {
		return ErrAudit
	}
	return nil
}

func (s Store) VerifyAudit(ctx context.Context) (AuditSummary, error) {
	root, err := os.OpenRoot(filepath.Dir(s.Path))
	if err != nil {
		return AuditSummary{}, ErrStorage
	}
	defer root.Close()
	var result AuditSummary
	err = withDB(s.Path, readOnly, func(db connection) error {
		return db.transaction(false, func() error {
			var e error
			result, _, e = history(ctx, db, root)
			return e
		})
	})
	if err != nil {
		return AuditSummary{}, err
	}
	return result, nil
}

func validateEventFields(b []byte) error {
	if !utf8.Valid(b) {
		return ErrAudit
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(b, &fields) != nil || len(fields) != 9 {
		return ErrAudit
	}
	for _, k := range []string{"seq", "at", "actor", "project", "action", "target", "outcome", "previous", "hash"} {
		if len(fields[k]) == 0 || string(fields[k]) == "null" {
			return ErrAudit
		}
	}
	return nil
}
