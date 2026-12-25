package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLegacyAudit(t *testing.T) {
	dir := os.Getenv("AI_ORG_AUDIT_FIXTURE")
	if dir == "" {
		t.Skip("requires synthetic legacy fixture")
	}
	marker, err := os.ReadFile(filepath.Join(dir, "synthetic.marker"))
	if err != nil || string(marker) != "temporary-only" {
		t.Fatal("missing fixture")
	}
	s := Store{Path: filepath.Join(dir, "state.sqlite3"), Projects: map[string]bool{"one": true}}
	ctx := context.Background()
	switch os.Getenv("AI_ORG_AUDIT_INVALID") {
	case "maintenance":
		if ok, e := s.SamplePending(ctx, "legacy", "one"); ok || e != nil {
			t.Fatal("legacy sample", ok, e)
		}
		if ok, e := s.SamplePending(ctx, "native", "one"); !ok || e != nil {
			t.Fatal("new sample", ok, e)
		}
		before, e := s.VerifyAudit(ctx)
		if e != nil || before.Events != 5010 || before.Segments != 3 {
			t.Fatal(before, e)
		}
		result, e := s.ArchiveAudit(ctx)
		if e != nil || result.Head != before.Head || result.Archived != 4 || !segmentName.MatchString(result.File) {
			t.Fatal(result, e)
		}
		if result, e = s.ArchiveAudit(ctx); e != nil || result != (ArchiveResult{}) {
			t.Fatal(result, e)
		}
		return
	case "reverse":
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		err = withDB(s.Path, readWrite, func(db connection) error {
			return db.transaction(true, func() error {
				a, _, e := history(ctx, db, root)
				if e != nil {
					return e
				}
				if e = rotate(ctx, db, root, a); e != nil {
					return e
				}
				if e = os.WriteFile(filepath.Join(dir, "go-held"), []byte("ready"), 0600); e != nil {
					return e
				}
				deadline := time.Now().Add(10 * time.Second)
				for {
					if _, err := os.Stat(filepath.Join(dir, "legacy-start")); err == nil {
						break
					}
					if time.Now().After(deadline) {
						return context.DeadlineExceeded
					}
					time.Sleep(10 * time.Millisecond)
				}
				time.Sleep(250 * time.Millisecond)
				return nil
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		return
	case "busy", "retry":
		begin := time.Now()
		p := Principal{"one", "retry", []string{"cases:read"}}
		e := s.recordLookup(ctx, p, "one", "get_job", strings.Repeat("2", 32), "attempt")
		if os.Getenv("AI_ORG_AUDIT_INVALID") == "busy" {
			if e != ErrStorage || time.Since(begin) < time.Second {
				t.Fatal("expected busy", e)
			}
		} else if e != nil {
			t.Fatal(e)
		}
		return
	}
	if os.Getenv("AI_ORG_AUDIT_INVALID") == "mixed" {
		if e := os.WriteFile(filepath.Join(dir, "go-start"), []byte("ready"), 0600); e != nil {
			t.Fatal(e)
		}
		begin := time.Now()
		p := Principal{"one", "client", []string{"cases:read"}}
		if e := s.recordLookup(ctx, p, "one", "get_job", strings.Repeat("1", 32), "attempt"); e != nil {
			t.Fatal(e)
		}
		if time.Since(begin) < 100*time.Millisecond {
			t.Fatal("lock overlap not observed")
		}
		a, e := s.VerifyAudit(ctx)
		if e != nil || a.Events != 5006 || a.Segments != 2 {
			t.Fatal(a, e)
		}
		names, e := s.UnreferencedSegments(ctx)
		if e != nil || len(names) != 0 {
			t.Fatal(names, e)
		}
		return
	}
	if os.Getenv("AI_ORG_AUDIT_INVALID") == "rotate" {
		a, e := s.VerifyAudit(ctx)
		if e != nil || a.Events != 5001 || a.Segments != 1 {
			t.Fatal("pre", a, e)
		}
		p := Principal{"one", "client", []string{"cases:read"}}
		r, e := s.AuditedRegistration(ctx, p, "one", strings.Repeat("1", 32))
		if e != nil || r.Status != "confirmed" {
			t.Fatal("rotate", r, e)
		}
		a, e = s.VerifyAudit(ctx)
		if e != nil || a.Events != 5003 || a.Segments != 2 {
			t.Fatal("post", a, e)
		}
		return
	}
	if os.Getenv("AI_ORG_AUDIT_INVALID") == "1" {
		if names, e := s.UnreferencedSegments(ctx); e == nil || len(names) != 0 {
			t.Fatal("unsafe inventory")
		}
		if _, err := s.VerifyAudit(ctx); err == nil {
			t.Fatal("accepted invalid archive")
		}
		if _, err := s.AuditedJob(ctx, Principal{}, "one", "invalid"); err == nil {
			t.Fatal("invalid append")
		}
		return
	}
	a, err := s.VerifyAudit(ctx)
	if err != nil || a.Events != 2 || a.Segments != 1 {
		t.Fatal(a, err)
	}
	p := Principal{"one", "client", []string{"cases:read"}}
	id := strings.Repeat("1", 32)
	if _, err := s.AuditedJob(ctx, p, "one", id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuditedJob(ctx, p, "other", "sensitive"); err == nil {
		t.Fatal("denied")
	}
	if _, err := s.AuditedJob(ctx, p, "one", strings.Repeat("3", 32)); err == nil {
		t.Fatal("missing")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.AuditedJob(cancelled, p, "one", id); err == nil {
		t.Fatal("cancelled")
	}
	a, err = s.VerifyAudit(ctx)
	if err != nil || a.Events != 7 {
		t.Fatal(a, err)
	}
}
