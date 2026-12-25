package mcp

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestNewFixtureFlow(t *testing.T) {
	base := t.TempDir()
	t.Setenv("TMP", base)
	t.Setenv("TEMP", base)
	ctx := context.Background()
	dir, e := NewFixture(ctx)
	if e != nil || filepath.Dir(dir) != base || !fixtureRoot(dir) {
		t.Fatal("initialization", e)
	}
	s := CaseService{DB: Store{Path: filepath.Join(dir, "state.sqlite3"), Projects: map[string]bool{"one": true}}, Cases: filepath.Join(dir, "cases")}
	writer := Principal{"one", "client", []string{"cases:write"}}
	draft, e := s.Register(ctx, writer, "one", RegisterInput{"合成", "試験", "", "draft"})
	if e != nil {
		t.Fatal("register", e)
	}
	confirmed, e := s.Confirm(ctx, writer, "one", draft.ID)
	if e != nil {
		t.Fatal("confirm", e)
	}
	q := probeQueue(s)
	job, e := q.Request(ctx, researcher, "one", ResearchInput{confirmed.CaseID, "probe", "research", "合成"})
	if e != nil {
		t.Fatal("queue", e)
	}
	w := ResearchWorker{Queue: q, Clients: map[string]Principal{"client": researcher}}
	if r, e := w.RunReportFixture(ctx, syntheticReport); e != nil || r != (WorkerStep{job.ID, "completed"}) {
		t.Fatal(r, e)
	}
	if r, e := s.DB.CheckBindings(ctx); e != nil || r.Bound != 1 || len(r.Issues) != 0 {
		t.Fatal(r, e)
	}
	inspectFixture(t, w, job.ID)
	if e = initEmpty(ctx, dir); e == nil {
		t.Fatal("existing fixture")
	}
	if _, e = s.DB.ArchiveWhileStopped(ctx); e != nil {
		t.Fatal(e)
	}
	inspectFixture(t, w, job.ID)
	if h, e := s.DB.VerifyAudit(ctx); e != nil || h.Events != 9 || h.Segments != 1 {
		t.Fatal(h, e)
	}
}
func TestNewFixtureAtomic(t *testing.T) {
	for _, name := range []string{"state.sqlite3", "cases"} {
		dir := t.TempDir()
		path := filepath.Join(dir, name)
		if e := os.WriteFile(path, []byte("original"), 0600); e != nil {
			t.Fatal(e)
		}
		if e := initEmpty(context.Background(), dir); e == nil {
			t.Fatal("collision")
		}
		if b, e := os.ReadFile(path); e != nil || string(b) != "original" {
			t.Fatal("overwritten")
		}
		if _, e := os.Stat(filepath.Join(dir, "synthetic.marker")); !os.IsNotExist(e) {
			t.Fatal("partial fixture")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dir := t.TempDir()
	if e := initEmpty(ctx, dir); e == nil {
		t.Fatal("cancelled")
	}
	if _, e := os.Stat(filepath.Join(dir, "synthetic.marker")); !os.IsNotExist(e) {
		t.Fatal("published")
	}
}
func TestNewFixtureParallel(t *testing.T) {
	base := t.TempDir()
	t.Setenv("TMP", base)
	t.Setenv("TEMP", base)
	dirs := make(chan string, 8)
	for range 8 {
		go func() { dir, _ := NewFixture(context.Background()); dirs <- dir }()
	}
	seen := map[string]bool{}
	for range 8 {
		dir := <-dirs
		if seen[dir] || filepath.Dir(dir) != base || !fixtureRoot(dir) {
			t.Error("creation")
		}
		seen[dir] = true
	}
}
