package mcp

import (
	"ai-org/native/internal/editing"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var researcher = Principal{"one", "client", []string{"research:run"}}

func probeQueue(s CaseService) ResearchQueue {
	return ResearchQueue{Service: s, Enabled: map[string]bool{"probe": true, "pc:test": true}, Allowed: map[string]map[string]bool{"one": {"probe": true, "pc:test": true}}, Daily: map[string]int{}}
}
func researchFixture(t *testing.T) (ResearchQueue, ResearchInput, *editing.Manager) {
	t.Helper()
	s, id, m := controlFixture(t)
	for _, sql := range []string{"DROP TABLE jobs", "CREATE TABLE jobs(id TEXT PRIMARY KEY,project TEXT,case_id TEXT,profile TEXT,task TEXT,status TEXT,detail TEXT,created REAL,updated REAL)", "CREATE TABLE job_authority(id TEXT PRIMARY KEY,client TEXT,control_id TEXT)"} {
		mutateFixture(t, s.DB, sql)
	}
	return probeQueue(s), ResearchInput{id, "probe", "trial", "試験😀"}, m
}
func mutateFixture(t *testing.T, s Store, sql string) {
	t.Helper()
	if e := s.changeJournal(context.Background(), func(db connection, _ *os.Root) error { return db.rows(sql, nil) }); e != nil {
		t.Fatal(e)
	}
}
func TestResearchRace(t *testing.T) {
	q, a, _ := researchFixture(t)
	ctx := context.Background()
	done := make(chan QueuedJob, 8)
	for range 8 {
		go func() { r, _ := q.Request(ctx, researcher, "one", a); done <- r }()
	}
	first := <-done
	if !jobID.MatchString(first.ID) {
		t.Error("missing receipt")
	}
	for range 7 {
		if r := <-done; r != first {
			t.Error("duplicate")
		}
	}
	other := a
	other.Key = "different"
	if _, e := q.Request(ctx, researcher, "one", other); e == nil {
		t.Fatal("busy")
	}
	other = a
	other.Task += " "
	if _, e := q.Request(ctx, researcher, "one", other); e == nil {
		t.Fatal("conflict")
	}
	if _, e := q.Service.Pause(ctx, controller, "one", a.Case); e != nil {
		t.Fatal(e)
	}
	if r, e := q.Request(ctx, researcher, "one", a); e != nil || r != first {
		t.Fatal("receipt changed")
	}
	if e := withDB(q.Service.DB.Path, readOnly, func(db connection) error {
		b, e := db.one("SELECT status FROM jobs")
		if e != nil || string(b) != "cancelled" {
			return ErrStorage
		}
		return nil
	}); e != nil {
		t.Fatal("requeued")
	}
}
func TestResearchGuards(t *testing.T) {
	q, a, m := researchFixture(t)
	ctx := context.Background()
	reject := func(in ResearchInput) {
		t.Helper()
		if r, e := q.Request(ctx, researcher, "one", in); e == nil || r != (QueuedJob{}) {
			t.Fatal("accepted")
		}
	}
	if _, e := q.Request(ctx, controller, "one", a); e != ErrDenied {
		t.Fatal(e)
	}
	for _, task := range []string{" ", "\x00", strings.Repeat("あ", 12001)} {
		b := a
		b.Task = task
		reject(b)
	}
	b := a
	b.Profile = "pc:test"
	reject(b)
	q.Enabled["probe"] = false
	reject(a)
	q.Enabled["probe"] = true
	q.Allowed["one"]["probe"] = false
	reject(a)
	q.Allowed["one"]["probe"] = true
	token, e := m.Acquire("Codex synthetic")
	if e != nil {
		t.Fatal(e)
	}
	reject(a)
	if e = m.Release(token); e != nil {
		t.Fatal(e)
	}
	stop, e := readControl(m.RequestPause())
	if e != nil {
		t.Fatal(e)
	}
	reject(a)
	if _, e = m.Resume(stop.RequestID, "trial"); e != nil {
		t.Fatal(e)
	}
	q.Daily["one"] = 0
	reject(a)
	delete(q.Daily, "one")
	mutateFixture(t, q.Service.DB, "CREATE TRIGGER skip BEFORE INSERT ON job_authority BEGIN SELECT RAISE(IGNORE); END;")
	reject(a)
	mutateFixture(t, q.Service.DB, "DROP TRIGGER skip")
	a.Task = strings.Repeat("あ", 12000)
	if _, e = q.Request(ctx, researcher, "one", a); e != nil {
		t.Fatal(e)
	}
}
func TestResearchLimits(t *testing.T) {
	for _, sql := range []string{
		"INSERT INTO jobs(project,status) SELECT 'two','queued' FROM n WHERE i<=50",
		"INSERT INTO jobs(project,status) SELECT 'one','queued' FROM n WHERE i<=10",
		"INSERT INTO jobs(project,status,created) SELECT 'one','done',strftime('%s','now') FROM n WHERE i<=20",
	} {
		q, a, _ := researchFixture(t)
		mutateFixture(t, q.Service.DB, "WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<50) "+sql)
		if _, e := q.Request(context.Background(), researcher, "one", a); e == nil {
			t.Fatal("quota")
		}
		mutateFixture(t, q.Service.DB, "DELETE FROM jobs WHERE rowid=1")
		if _, e := q.Request(context.Background(), researcher, "one", a); e != nil {
			t.Fatal(e)
		}
	}
}
func TestLegacyResearch(t *testing.T) {
	root := os.Getenv("AI_ORG_RESEARCH_FIXTURE")
	if root == "" {
		t.Skip("generated fixture only")
	}
	b, e := os.ReadFile(filepath.Join(root, "synthetic.marker"))
	if e != nil || string(b) != "temporary-only" {
		t.Fatal("marker")
	}
	s := CaseService{DB: Store{Path: filepath.Join(root, "state.sqlite3"), Projects: map[string]bool{"one": true}}, Cases: filepath.Join(root, "cases")}
	q := probeQueue(s)
	q.Daily["one"] = 100
	var row struct {
		Input    ResearchInput
		Expected QueuedJob
	}
	b, e = os.ReadFile(filepath.Join(root, "research.json"))
	if e != nil || json.Unmarshal(b, &row) != nil {
		t.Fatal("input")
	}
	if r, e := q.Request(context.Background(), researcher, "one", row.Input); e != nil || r != row.Expected {
		t.Fatal("replay", e)
	}
	row.Input.Key = "new-task"
	r, e := q.Request(context.Background(), researcher, "one", row.Input)
	if e != nil || r.ID == row.Expected.ID {
		t.Fatal("request", e)
	}
	b, _ = json.Marshal(r)
	if e = os.WriteFile(filepath.Join(root, "queued.json"), b, 0600); e != nil {
		t.Fatal(e)
	}
}
func TestResearchAgainstPause(t *testing.T) {
	q, a, _ := researchFixture(t)
	ctx := context.Background()
	start := make(chan struct{})
	issued := make(chan error, 1)
	go func() { <-start; _, e := q.Request(ctx, researcher, "one", a); issued <- e }()
	close(start)
	_, e := q.Service.Pause(ctx, controller, "one", a.Case)
	res := <-issued
	if e != nil {
		t.Fatal(e)
	}
	if e = withDB(q.Service.DB.Path, readOnly, func(db connection) error {
		b, e := db.one("SELECT status FROM jobs")
		if res == nil && e == nil && string(b) == "cancelled" {
			return nil
		}
		if res == ErrOperation && e == ErrUnavailable {
			return nil
		}
		return ErrStorage
	}); e != nil {
		t.Fatal("queued after pause")
	}
}
