package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func successFixture(context.Context, string, func() error) error { return nil }
func TestEvidenceRecovery(t *testing.T) {
	w, a, id, _ := runFixture(t)
	db := w.Queue.Service.DB
	ctx := context.Background()
	mutateFixture(t, db, "CREATE TRIGGER fail BEFORE UPDATE ON jobs WHEN NEW.status='completed' BEGIN SELECT RAISE(ABORT,'fail'); END;")
	if r, e := w.RunFixture(ctx, successFixture); e == nil || e == errEvidence || r != (WorkerStep{}) {
		t.Fatal("response", e)
	}
	marker := filepath.Join(filepath.Dir(db.Path), "terminal-"+id+".json")
	before, e := os.ReadFile(marker)
	if e != nil {
		t.Fatal(e)
	}
	record, e := decodeTerminal(before, id)
	if e != nil || record.Status != "completed" || strings.Contains(string(before), a.Task) {
		t.Fatal("marker")
	}
	mutateFixture(t, db, "DROP TRIGGER fail")
	for i := range 2 {
		n, e := db.RestartResearch(ctx)
		if e != nil || n != 1-i {
			t.Fatal("recovery", n, e)
		}
	}
	if _, e = w.ClaimNext(ctx); e != ErrUnavailable {
		t.Fatal("replay")
	}
	after, e := os.ReadFile(marker)
	if e != nil || string(before) != string(after) {
		t.Fatal("lost evidence")
	}
	j, e := db.GetJob(ctx, Principal{"one", "client", []string{"cases:read"}}, "one", id)
	if e != nil || j.Status != "completed" || j.Detail == nil || *j.Detail != record.Detail {
		t.Fatal("result")
	}
}
func TestEvidenceCollision(t *testing.T) {
	w, _, id, _ := runFixture(t)
	db := w.Queue.Service.DB
	ctx := context.Background()
	path := filepath.Join(filepath.Dir(db.Path), "terminal-"+id+".json")
	mutateFixture(t, db, "CREATE TRIGGER fail BEFORE INSERT ON audit WHEN NEW.action='job.finish' BEGIN SELECT RAISE(ABORT,'fail'); END;")
	_, e := w.RunFixture(ctx, func(context.Context, string, func() error) error { return os.WriteFile(path, []byte("prior"), 0600) })
	if e != errEvidence {
		t.Fatal("collision", e)
	}
	if b, e := os.ReadFile(path); e != nil || string(b) != "prior" {
		t.Fatal("overwritten")
	}
	if _, e = db.RestartResearch(ctx); e == nil {
		t.Fatal("invalid evidence")
	}
}
func TestEvidenceNoReplay(t *testing.T) {
	w, _, id, _ := runFixture(t)
	path := filepath.Join(filepath.Dir(w.Queue.Service.DB.Path), "terminal-"+id+".json")
	if e := os.WriteFile(path, []byte("prior"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := w.RunFixture(context.Background(), func(context.Context, string, func() error) error { t.Error("replayed"); return nil }); e == nil {
		t.Fatal("accepted")
	}
}
func TestEvidenceStatus(t *testing.T) {
	w, a, _, _ := runFixture(t)
	ctx := context.Background()
	path := filepath.Join(w.Queue.Service.Cases, a.Case, "STATUS.md")
	original := "## 手動記録\r\n大切な内容😀\r\n"
	if e := os.WriteFile(path, []byte(original), 0600); e != nil {
		t.Fatal(e)
	}
	for i := range 2 {
		if i > 0 {
			a.Key = "second"
			if _, e := w.Queue.Request(ctx, researcher, "one", a); e != nil {
				t.Fatal(e)
			}
		}
		r, e := w.RunFixture(ctx, successFixture)
		if e != nil || r.Status != "completed" {
			t.Fatal(r, e)
		}
	}
	b, e := os.ReadFile(path)
	if e != nil || strings.Count(string(b), statusMarker) != 1 || !strings.HasSuffix(string(b), strings.ReplaceAll(original, "\r\n", "\n")) || strings.Contains(string(b), a.Task) {
		t.Fatal("status")
	}
}
func TestEvidenceStatusReject(t *testing.T) {
	w, a, _, m := runFixture(t)
	path := filepath.Join(w.Queue.Service.Cases, a.Case, "STATUS.md")
	bad := "# MCP 調査状況\n" + statusMarker + "\nmissing separator"
	if e := os.WriteFile(path, []byte(bad), 0600); e != nil {
		t.Fatal(e)
	}
	r, e := w.RunFixture(context.Background(), successFixture)
	if e != nil || r.Status != "completed_cleanup_required" {
		t.Fatal(r, e)
	}
	if b, e := os.ReadFile(path); e != nil || string(b) != bad {
		t.Fatal("overwritten")
	}
	if st, e := m.Status(""); e != nil || st.Owner != nil {
		t.Fatal("held")
	}
}
func TestLegacyEvidence(t *testing.T) {
	root := os.Getenv("AI_ORG_EVIDENCE_FIXTURE")
	if root == "" {
		t.Skip("generated fixture only")
	}
	if !fixtureRoot(root) {
		t.Fatal("marker")
	}
	s := CaseService{DB: Store{Path: filepath.Join(root, "state.sqlite3"), Projects: map[string]bool{"one": true}}, Cases: filepath.Join(root, "cases")}
	w := ResearchWorker{Queue: probeQueue(s), Clients: map[string]Principal{"client": researcher}}
	if r, e := w.RunFixture(context.Background(), successFixture); e == nil || e == errEvidence || r != (WorkerStep{}) {
		t.Fatal("failure expected")
	}
}
