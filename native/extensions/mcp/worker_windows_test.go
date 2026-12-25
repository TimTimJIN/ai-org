package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func workerFixture(t *testing.T) (ResearchWorker, ResearchInput, string) {
	q, a, _ := researchFixture(t)
	r, e := q.Request(context.Background(), researcher, "one", a)
	if e != nil {
		t.Fatal(e)
	}
	return ResearchWorker{Queue: q, Clients: map[string]Principal{"client": researcher}}, a, r.ID
}
func TestWorkerRace(t *testing.T) {
	w, _, id := workerFixture(t)
	ctx := context.Background()
	done := make(chan WorkerStep, 8)
	for range 8 {
		go func() { r, _ := w.ClaimNext(ctx); done <- r }()
	}
	hits := 0
	for range 8 {
		if (<-done) == (WorkerStep{id, "running"}) {
			hits++
		}
	}
	if hits != 1 {
		t.Fatal(hits)
	}
	db := w.Queue.Service.DB
	if h, e := db.VerifyAudit(ctx); e != nil || h.Events != 7 {
		t.Fatal(h, e)
	}
	if n, e := db.RestartResearch(ctx); n != 1 || e != nil {
		t.Fatal(n, e)
	}
	late, _ := json.Marshal(map[string]string{"id": id, "status": "completed", "detail": "Approved artifact available"})
	if e := os.WriteFile(filepath.Join(filepath.Dir(db.Path), "terminal-"+id+".json"), late, 0600); e != nil {
		t.Fatal(e)
	}
	if n, e := db.RestartResearch(ctx); n != 0 || e != nil {
		t.Fatal(n, e)
	}
	if j, e := db.GetJob(ctx, Principal{"one", "client", []string{"cases:read"}}, "one", id); e != nil || j.Status != "interrupted" {
		t.Fatal(e)
	}
	if _, e := w.ClaimNext(ctx); e != ErrUnavailable {
		t.Fatal("unexpected retry")
	}
}
func TestWorkerRecheck(t *testing.T) {
	for _, reason := range []string{"disabled", "profile", "control", "binding", "authority", "scope"} {
		t.Run(reason, func(t *testing.T) {
			w, _, id := workerFixture(t)
			db := w.Queue.Service.DB
			switch reason {
			case "disabled":
				delete(w.Clients, "client")
			case "profile":
				w.Queue.Enabled["probe"] = false
			case "control":
				mutateFixture(t, db, "UPDATE job_authority SET control_id=printf('%032x',1)")
			case "binding":
				mutateFixture(t, db, "UPDATE cases SET project='two'")
			case "authority":
				mutateFixture(t, db, "DELETE FROM job_authority")
			case "scope":
				w.Clients["client"] = controller
			}
			ctx := context.Background()
			if r, e := w.ClaimNext(ctx); e != nil || r != (WorkerStep{id, "cancelled"}) {
				t.Fatal(r, e)
			}
			if h, e := db.VerifyAudit(ctx); e != nil || h.Events != 8 {
				t.Fatal(h, e)
			}
		})
	}
}
func TestWorkerMarker(t *testing.T) {
	w, _, id := workerFixture(t)
	ctx := context.Background()
	db := w.Queue.Service.DB
	if e := db.whileStopped(func() error {
		if _, e := w.ClaimNext(ctx); e == nil {
			t.Fatal("active server")
		}
		if _, e := db.RestartResearch(ctx); e == nil {
			t.Fatal("active server")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	if _, e := w.ClaimNext(ctx); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(filepath.Dir(db.Path), "terminal-"+id+".json")
	valid := `{"id":"` + id + `","status":"completed","detail":"Approved artifact available"}`
	for _, bad := range []string{"{}", strings.Replace(valid, id, "wrong", 1), strings.Replace(valid, "completed", "queued", 1), strings.Replace(valid, "{", `{"status":"failed",`, 1), valid + valid} {
		if e := os.WriteFile(path, []byte(bad), 0600); e != nil {
			t.Fatal(e)
		}
		if n, e := db.RestartResearch(ctx); e == nil || n != 0 {
			t.Fatal("bad marker")
		}
	}
	if e := os.WriteFile(path, []byte(valid), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Link(path, path+".alias"); e != nil {
		t.Fatal(e)
	}
	if _, e := db.RestartResearch(ctx); e == nil {
		t.Fatal("hardlink")
	}
	if e := os.Remove(path + ".alias"); e != nil {
		t.Fatal(e)
	}
	if n, e := db.RestartResearch(ctx); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	if b, e := os.ReadFile(path); e != nil || string(b) != valid {
		t.Fatal("evidence")
	}
}
func TestLegacyWorker(t *testing.T) {
	root := os.Getenv("AI_ORG_WORKER_FIXTURE")
	if root == "" {
		t.Skip("generated fixture only")
	}
	b, e := os.ReadFile(filepath.Join(root, "synthetic.marker"))
	if e != nil || string(b) != "temporary-only" {
		t.Fatal("marker")
	}
	s := CaseService{DB: Store{Path: filepath.Join(root, "state.sqlite3"), Projects: map[string]bool{"one": true}}, Cases: filepath.Join(root, "cases")}
	w := ResearchWorker{Queue: probeQueue(s), Clients: map[string]Principal{"client": researcher}}
	var queued QueuedJob
	b, e = os.ReadFile(filepath.Join(root, "queued.json"))
	if e != nil || json.Unmarshal(b, &queued) != nil {
		t.Fatal("fixture")
	}
	ctx := context.Background()
	if r, e := w.ClaimNext(ctx); e != nil || r != (WorkerStep{queued.ID, "running"}) {
		t.Fatal(r, e)
	}
	if n, e := s.DB.RestartResearch(ctx); e != nil || n != 2 {
		t.Fatal(n, e)
	}
}
