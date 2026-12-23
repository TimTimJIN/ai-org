package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	s := Store{filepath.Join(dir, "state.sqlite3"), map[string]bool{"one": true}}
	ctx := context.Background()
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
