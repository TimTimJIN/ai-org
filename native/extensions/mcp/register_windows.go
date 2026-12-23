package mcp

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/catalog"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

type RegisterInput struct {
	Title      string `json:"title"`
	Objective  string `json:"objective"`
	Acceptance string `json:"acceptance"`
	Key        string `json:"request_key"`
}
type Receipt struct {
	ID      string `json:"draft_id"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

// The installed service hashes spaced, sorted ASCII JSON before trimming.
func legacyString(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	var ascii strings.Builder
	for _, r := range strings.TrimSuffix(buf.String(), "\n") {
		if r < 127 {
			ascii.WriteRune(r)
			continue
		}
		for _, u := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&ascii, "\\u%04x", u)
		}
	}
	return ascii.String()
}
func (a RegisterInput) receipt(project string) (Receipt, string) {
	raw := fmt.Sprintf(`["register_case", {"acceptance": %s, "objective": %s, "request_key": %s, "title": %s}]`, legacyString(a.Acceptance), legacyString(a.Objective), legacyString(a.Key), legacyString(a.Title))
	fp := fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(project+"\x00"+a.Key+"\x00"+fp)))[:32]
	return Receipt{id, "pending_local_confirmation", "Registered in ai-org inbox. The local operator confirms the case before execution."}, fp
}
func (a RegisterInput) draft() (map[string]string, error) {
	if !projectID.MatchString(a.Key) || !utf8.ValidString(a.Title) || !utf8.ValidString(a.Objective) || !utf8.ValidString(a.Acceptance) {
		return nil, ErrOperation
	}
	b, _ := json.Marshal(map[string]string{"title": a.Title, "objective": a.Objective, "acceptance": a.Acceptance})
	return catalog.ParseDraft(b)
}

func stageDraft(cases, id string, fields map[string]string) error {
	if !filepath.IsAbs(cases) {
		return ErrOperation
	}
	if _, err := os.Lstat(filepath.Join(cases, "case-"+id)); !errors.Is(err, os.ErrNotExist) {
		return ErrOperation
	}
	b, err := casestore.ReadDraft(cases, id)
	if errors.Is(err, os.ErrNotExist) {
		raw, _ := json.Marshal(fields)
		return casestore.PublishDraft(cases, id, raw)
	}
	if err != nil {
		return err
	}
	if _, err = catalog.ParseDraft(b); err != nil {
		return err
	}
	var old map[string]string
	if json.Unmarshal(b, &old) != nil || !maps.Equal(old, fields) {
		return ErrOperation
	}
	return nil
}
func checkReceipt(db connection, project, key, fp string, want Receipt) error {
	b, err := db.one("SELECT json_object('fp',fingerprint,'receipt',json(result)) FROM requests WHERE project=? AND key=?", project, key)
	if err != nil {
		return err
	}
	var old struct {
		FP      string
		Receipt Receipt
	}
	if json.Unmarshal(b, &old) != nil || old.FP != fp || old.Receipt != want {
		return ErrOperation
	}
	return nil
}

func (s CaseService) registerOnce(db connection, project string, a RegisterInput) (Receipt, error) {
	fields, err := a.draft()
	if err != nil {
		return Receipt{}, err
	}
	r, fp := a.receipt(project)
	if err = checkReceipt(db, project, a.Key, fp, r); err != ErrUnavailable {
		return r, err
	}
	ok, err := db.one("SELECT CAST(count(*)<1000 AS TEXT) FROM requests WHERE project=? AND json_extract(result,'$.draft_id') IS NOT NULL", project)
	if err != nil || string(ok) != "1" {
		return Receipt{}, ErrOperation
	}
	if err = stageDraft(s.Cases, r.ID, fields); err != nil {
		return Receipt{}, err
	}
	b, _ := json.Marshal(r)
	if err = db.rows("INSERT INTO requests(project,key,fingerprint,result) VALUES(?,?,?,?)", nil, project, a.Key, fp, string(b)); err != nil {
		return Receipt{}, err
	}
	return r, checkReceipt(db, project, a.Key, fp, r)
}

// Register stages an inbox entry only. A retry after a DB rollback can reuse
// the identical immutable file. Never return a receipt before audit commit.
func (s CaseService) Register(ctx context.Context, p Principal, project string, a RegisterInput) (Receipt, error) {
	return intake(ctx, s, p, project, "register_case", "", func(db connection) (Receipt, error) { return s.registerOnce(db, project, a) })
}
func intake[T any](ctx context.Context, s CaseService, p Principal, project, action, target string, fn func(connection) (T, error)) (T, error) {
	return intakeJournal(ctx, s, p, project, action, target, func(db connection, _ *os.Root) (T, error) { return fn(db) })
}
func intakeJournal[T any](ctx context.Context, s CaseService, p Principal, project, action, target string, fn func(connection, *os.Root) (T, error)) (T, error) {
	var zero T
	if err := s.DB.recordLookup(ctx, p, project, action, target, "attempt"); err != nil {
		return zero, ErrOperation
	}
	if !s.DB.actionAllowed(p, project, action) {
		return zero, ErrDenied
	}
	var r T
	err := s.DB.changeJournal(ctx, func(db connection, root *os.Root) error {
		record := func() error {
			now := time.Now()
			return appendEvent(ctx, db, root, auditEvent{Actor: p.ClientID, Project: project, Action: action, Target: target, Outcome: "ok", At: float64(now.Unix()) + float64(now.Nanosecond())/1e9})
		}
		// Stage the success event before lifting a stop. SQLite rolls it back
		// if the case lock, ownership check or transition fails.
		if action == "resume_case" {
			if err := record(); err != nil {
				return err
			}
		}
		var e error
		r, e = fn(db, root)
		if e != nil || action == "resume_case" {
			return e
		}
		return record()
	})
	if err != nil {
		_ = s.DB.recordLookup(ctx, p, project, action, target, "failed")
		return zero, ErrOperation
	}
	return r, nil
}
