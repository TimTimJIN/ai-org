package mcp

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func inspectFixture(t *testing.T, w ResearchWorker, id string, want ...string) {
	t.Helper()
	db := w.Queue.Service.DB
	ctx := context.Background()
	for range 2 {
		report, e := db.InspectJobs(ctx)
		if e != nil || report.Checked != 1 || len(report.Issues) != len(want) {
			t.Fatal(report, e, want)
		}
		for i, reason := range want {
			if report.Issues[i] != (JobIssue{id, reason}) {
				t.Fatal(report, want)
			}
		}
	}
}
func inspectionWorker(t *testing.T) (ResearchWorker, ResearchInput, string) {
	t.Helper()
	s, a, id := reportFixture(t)
	// Use the same relative directory layout as the installed service.
	dir := filepath.Dir(s.Queue.Service.DB.Path)
	path := filepath.Join(dir, "cases")
	src := filepath.Join(s.Queue.Service.Cases, a.Case)
	dest := filepath.Join(path, a.Case)
	if e := os.MkdirAll(filepath.Join(dest, "outputs"), 0700); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"TASK.json", "STATUS.md", "ROLES.json"} {
		b, e := os.ReadFile(filepath.Join(src, name))
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(dest, name), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	s.Queue.Service.Cases = path
	return s, a, id
}
func TestInspectArchived(t *testing.T) {
	w, a, id := inspectionWorker(t)
	s := w.Queue.Service
	ctx := context.Background()
	inspectFixture(t, w, id)
	if r, e := w.RunReportFixture(ctx, syntheticReport); e != nil || r.Status != "completed" {
		t.Fatal(r, e)
	}
	inspectFixture(t, w, id)
	if _, e := s.DB.ArchiveWhileStopped(ctx); e != nil {
		t.Fatal(e)
	}
	inspectFixture(t, w, id)
	path := filepath.Join(s.Cases, a.Case, "outputs", "research-"+id+".md")
	if e := os.WriteFile(path, []byte("altered"), 0600); e != nil {
		t.Fatal(e)
	}
	inspectFixture(t, w, id, "artifact_mismatch")
	mutateFixture(t, s.DB, "UPDATE jobs SET status='failed'")
	inspectFixture(t, w, id, "audit_conflict", "artifact_mismatch", "publication_conflict")
	mutateFixture(t, s.DB, "UPDATE audit_segments SET sha256='bad'")
	if report, e := s.DB.InspectJobs(ctx); e == nil || report.Issues != nil {
		t.Fatal("partial results")
	}
}
func TestInspectEvidence(t *testing.T) {
	w, _, id := inspectionWorker(t)
	db := w.Queue.Service.DB
	ctx := context.Background()
	mutateFixture(t, db, "CREATE TRIGGER reject BEFORE INSERT ON audit WHEN NEW.action='job.finish' BEGIN SELECT RAISE(ABORT,'fail'); END;")
	if _, e := w.RunFixture(ctx, successFixture); e == nil {
		t.Fatal("expected rollback")
	}
	inspectFixture(t, w, id, "inspect_claim", "pending_recovery")
	if n, e := db.RestartResearch(ctx); n != 1 || e != nil {
		t.Fatal(e)
	}
	inspectFixture(t, w, id, "missing_finish")
	if _, e := db.ArchiveWhileStopped(ctx); e != nil {
		t.Fatal(e)
	}
	inspectFixture(t, w, id, "missing_finish")
	mutateFixture(t, db, "UPDATE jobs SET detail='other'")
	inspectFixture(t, w, id, "missing_finish", "evidence_conflict")
	if e := os.WriteFile(filepath.Join(filepath.Dir(db.Path), "terminal-"+id+".json"), []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	inspectFixture(t, w, id, "missing_finish", "invalid_evidence")
}
func TestInspectLocalOnly(t *testing.T) {
	w, _, id := inspectionWorker(t)
	mutateFixture(t, w.Queue.Service.DB, "CREATE TRIGGER reject BEFORE INSERT ON audit WHEN NEW.action='artifact.publish' BEGIN SELECT RAISE(ABORT,'fail'); END;")
	if r, e := w.RunReportFixture(context.Background(), syntheticReport); e != nil || r.Status != "failed" {
		t.Fatal(r, e)
	}
	inspectFixture(t, w, id, "unregistered_output")
}
