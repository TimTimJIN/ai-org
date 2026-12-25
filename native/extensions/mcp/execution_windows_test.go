package mcp

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func runFixture(t *testing.T) (ResearchWorker, ResearchInput, string, *editing.Manager) {
	t.Helper()
	w, a, id := workerFixture(t)
	s := w.Queue.Service
	for _, dir := range []string{filepath.Dir(s.DB.Path), filepath.Dir(s.Cases)} {
		if e := os.WriteFile(filepath.Join(dir, "synthetic.marker"), []byte("temporary-only"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	f, e := casestore.Open(s.Cases, a.Case)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { f.Close() })
	return w, a, id, editing.New(f)
}
func TestExecuteExclusive(t *testing.T) {
	w, a, id, m := runFixture(t)
	db := w.Queue.Service.DB
	called := 0
	result, e := w.RunFixture(context.Background(), func(ctx context.Context, task string, check func() error) error {
		called++
		if task != a.Task || check() != nil {
			t.Error("task or ownership")
		}
		if _, err := m.Acquire("second"); err == nil {
			t.Error("claim")
		}
		if _, err := db.RestartResearch(ctx); err == nil {
			t.Error("restart")
		}
		if _, err := db.ArchiveWhileStopped(ctx); err == nil {
			t.Error("archive")
		}
		if _, err := w.ClaimNext(ctx); err == nil {
			t.Error("second worker")
		}
		return nil
	})
	if e != nil || result != (WorkerStep{id, "completed"}) || called != 1 {
		t.Fatal(result, e)
	}
	if st, e := m.Status(""); e != nil || st.Owner != nil {
		t.Fatal("owner")
	}
	if e := withDB(db.Path, readOnly, func(db connection) error {
		_, e := db.one("SELECT 1 FROM jobs WHERE id=? AND task='' AND status='completed'", id)
		return e
	}); e != nil {
		t.Fatal(e)
	}
	if h, e := db.VerifyAudit(context.Background()); e != nil || h.Events != 8 {
		t.Fatal(h, e)
	}
}
func TestExecuteStop(t *testing.T) {
	for _, mode := range []string{"pause", "cancel", "revoke", "generation", "failure", "panic"} {
		t.Run(mode, func(t *testing.T) {
			w, a, id, m := runFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			expected := "stopped"
			result, e := w.RunFixture(ctx, func(ctx context.Context, task string, check func() error) error {
				if check() != nil {
					t.Error("initial check")
				}
				switch mode {
				case "pause":
					r, e := w.Queue.Service.Pause(ctx, controller, "one", a.Case)
					if e != nil || r.Phase != "pending" {
						t.Error("pending", e)
					}
				case "cancel":
					cancel()
				case "revoke":
					delete(w.Clients, "client")
				case "generation":
					mutateFixture(t, w.Queue.Service.DB, "UPDATE job_authority SET control_id='other'")
				case "failure":
					expected = "failed"
					return errors.New("PRIVATE")
				case "panic":
					expected = "failed"
					panic("PRIVATE")
				}
				if check() == nil {
					t.Error("missed stop")
				}
				return nil
			})
			if e != nil || result != (WorkerStep{id, expected}) {
				t.Fatal(result, e)
			}
			st, e := m.Status("")
			if e != nil || st.Owner != nil {
				t.Fatal("claim retained")
			}
			if mode == "pause" && (st.State != "paused" || st.Phase == "pending") {
				t.Fatal("missing stop acknowledgement")
			}
			job, e := w.Queue.Service.DB.GetJob(context.Background(), Principal{"one", "client", []string{"cases:read"}}, "one", id)
			if e != nil || job.Detail == nil || *job.Detail == "PRIVATE" || job.Status != expected {
				t.Fatal("job")
			}
		})
	}
}
func TestExecuteMarker(t *testing.T) {
	w, _, _ := workerFixture(t)
	if _, e := w.RunFixture(context.Background(), func(context.Context, string, func() error) error { t.Error("adapter"); return nil }); e == nil {
		t.Fatal("unmarked fixture")
	}
}
func TestExecuteRollback(t *testing.T) {
	w, _, _, m := runFixture(t)
	db := w.Queue.Service.DB
	ctx := context.Background()
	mutateFixture(t, db, "CREATE TRIGGER reject BEFORE INSERT ON audit WHEN NEW.action='job.finish' BEGIN SELECT RAISE(ABORT,'fail'); END;")
	if r, e := w.RunFixture(ctx, func(context.Context, string, func() error) error { return nil }); e == nil || r != (WorkerStep{}) {
		t.Fatal("false completion")
	}
	if st, e := m.Status(""); e != nil || st.Owner != nil {
		t.Fatal("claim retained")
	}
	if n, e := db.RestartResearch(ctx); n != 1 || e != nil {
		t.Fatal("restart", e)
	}
}
func TestExecuteProcessExit(t *testing.T) {
	ctx := context.Background()
	if dir := os.Getenv("AI_ORG_EXEC_CRASH"); dir != "" {
		cases := os.Getenv("AI_ORG_EXEC_CASES")
		if !fixtureRoot(dir) || !fixtureRoot(filepath.Dir(cases)) {
			t.Fatal("marker")
		}
		s := CaseService{DB: Store{Path: filepath.Join(dir, "state.sqlite3"), Projects: map[string]bool{"one": true}}, Cases: cases}
		w := ResearchWorker{Queue: probeQueue(s), Clients: map[string]Principal{"client": researcher}}
		_, e := w.RunFixture(ctx, func(_ context.Context, _ string, check func() error) error {
			if check() != nil {
				t.Fatal("checkpoint")
			}
			os.Exit(78)
			return nil
		})
		t.Fatal(e)
	}
	w, _, id, m := runFixture(t)
	s := w.Queue.Service
	cmd := exec.Command(os.Args[0], "-test.run=^TestExecuteProcessExit$")
	cmd.Env = append(os.Environ(), "AI_ORG_EXEC_CRASH="+filepath.Dir(s.DB.Path), "AI_ORG_EXEC_CASES="+s.Cases)
	if e := cmd.Run(); e == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 78 {
		t.Fatal(e)
	}
	if n, e := s.DB.RestartResearch(ctx); n != 1 || e != nil {
		t.Fatal(n, e)
	}
	st, e := m.Status("")
	if e != nil || st.Owner == nil || *st.Owner != "MCP research "+id {
		t.Fatal("lost evidence")
	}
	if _, e = w.ClaimNext(ctx); e != ErrUnavailable {
		t.Fatal("unexpected replay")
	}
}
func TestExecuteResumed(t *testing.T) {
	q, a, m := researchFixture(t)
	v, e := readControl(m.RequestPause())
	if e != nil {
		t.Fatal(e)
	}
	if _, e = m.Resume(v.RequestID, "private direction"); e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	if _, e = q.Request(ctx, researcher, "one", a); e != nil {
		t.Fatal(e)
	}
	for _, dir := range []string{filepath.Dir(q.Service.DB.Path), filepath.Dir(q.Service.Cases)} {
		if e := os.WriteFile(filepath.Join(dir, "synthetic.marker"), []byte("temporary-only"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	w := ResearchWorker{Queue: q, Clients: map[string]Principal{"client": researcher}}
	r, e := w.RunFixture(ctx, func(_ context.Context, task string, check func() error) error {
		if task != a.Task {
			t.Error("task")
		}
		return check()
	})
	if e != nil || r.Status != "completed" {
		t.Fatal(e, r)
	}
}
