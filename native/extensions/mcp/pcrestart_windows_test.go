package mcp

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPCRestartCrash(t *testing.T) {
	ctx := context.Background()
	if dir := os.Getenv("AI_ORG_PC_CRASH"); dir != "" {
		var pc pcRun
		if json.Unmarshal([]byte(os.Getenv("AI_ORG_PC_INPUT")), &pc) != nil {
			t.Fatal("input")
		}
		cases := os.Getenv("AI_ORG_PC_CASES")
		s := CaseService{DB: Store{Path: filepath.Join(dir, "state.sqlite3"), Projects: map[string]bool{"one": true}}, Cases: cases}
		q := probeQueue(s)
		q.Enabled["pc:codex"] = true
		q.Allowed["one"]["pc:codex"] = true
		w := ResearchWorker{Queue: q, Clients: map[string]Principal{"client": {"one", "client", []string{"research:run", "pc:run"}}}}
		_, e := w.runPCFixture(ctx, pc, func(_ context.Context, _ string, check func() error) error {
			if check() != nil {
				t.Fatal("checkpoint")
			}
			if _, e := s.restartPCFixtures(ctx); e == nil {
				t.Fatal("live restart")
			}
			os.Exit(79)
			return nil
		})
		t.Fatal(e)
	}
	w, pc, _ := developmentCase(t, "codex")
	s := w.Queue.Service
	b, e := json.Marshal(pc)
	if e != nil {
		t.Fatal(e)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestPCRestartCrash$")
	cmd.Env = append(os.Environ(), "AI_ORG_PC_CRASH="+filepath.Dir(s.DB.Path), "AI_ORG_PC_CASES="+s.Cases, "AI_ORG_PC_INPUT="+string(b))
	if e = cmd.Run(); e == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 79 {
		t.Fatal(e)
	}
	if n, e := s.DB.RestartResearch(ctx); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	checkRestartPC(t, w, pc, "interrupted")
	f, e := casestore.Open(s.Cases, pc.Request.Case)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	st, e := editing.New(f).Status("")
	if e != nil || st.Owner == nil || *st.Owner != "MCP PC "+pc.ID {
		t.Fatal("lost claim")
	}
}

func checkRestartPC(t *testing.T, w ResearchWorker, pc pcRun, want string) {
	t.Helper()
	ctx := context.Background()
	s := w.Queue.Service
	if n, e := s.restartPCFixtures(ctx); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	if n, e := s.restartPCFixtures(ctx); e != nil || n != 0 {
		t.Fatal("repeated", n, e)
	}
	if _, e := w.runPCFixture(ctx, pc, func(context.Context, string, func() error) error { t.Error("replayed"); return nil }); e == nil {
		t.Fatal("reclaimed")
	}
	if e := withDB(s.DB.Path, readOnly, func(db connection) error {
		_, e := db.one("SELECT 1 FROM jobs WHERE id=? AND status=? AND task='' AND (SELECT count(*) FROM audit WHERE action='job.restart' AND target=?)=1", pc.ID, want, pc.ID)
		return e
	}); e != nil {
		t.Fatal("terminal", e)
	}
}

func TestPCRestartEvidence(t *testing.T) {
	for _, mode := range []string{"completed", "failed", "changed", "malformed", "audit", "missing"} {
		t.Run(mode, func(t *testing.T) {
			w, pc, path := developmentCase(t, "codex")
			s := w.Queue.Service
			ctx := context.Background()
			mutateFixture(t, s.DB, "CREATE TRIGGER reject BEFORE INSERT ON audit WHEN NEW.action='job.finish' BEGIN SELECT RAISE(ABORT,'fail'); END;")
			if _, e := w.runDevelopmentFixture(ctx, pc, func(context.Context, string, func() error) ([]byte, error) {
				if mode == "failed" {
					return nil, ErrOperation
				}
				return []byte("fixture"), nil
			}); e == nil {
				t.Fatal("false success")
			}
			marker := filepath.Join(filepath.Dir(s.DB.Path), "terminal-"+pc.ID+".json")
			original, e := os.ReadFile(marker)
			if e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "missing":
				mutateFixture(t, s.DB, "DELETE FROM artifacts")
			case "changed":
				stageText(t, filepath.Dir(path), filepath.Base(path), "changed")
			case "malformed":
				stageText(t, filepath.Dir(marker), filepath.Base(marker), "{")
			case "audit":
				mutateFixture(t, s.DB, "CREATE TRIGGER rejectRestart BEFORE INSERT ON audit WHEN NEW.action='job.restart' BEGIN SELECT RAISE(ABORT,'fail'); END;")
			default:
				checkRestartPC(t, w, pc, mode)
				if got, e := os.ReadFile(marker); e != nil || string(got) != string(original) {
					t.Fatal("marker")
				}
				return
			}
			if n, e := s.restartPCFixtures(ctx); e == nil || n != 0 {
				t.Fatal("unsafe restart", n, e)
			}
			if e := withDB(s.DB.Path, readOnly, func(db connection) error {
				_, e := db.one("SELECT 1 FROM jobs WHERE id=? AND status='running'", pc.ID)
				return e
			}); e != nil {
				t.Fatal("partial", e)
			}
		})
	}
}

func TestPCRestartQueued(t *testing.T) {
	w, pc := queuedPC(t)
	s := w.Queue.Service
	if n, e := s.restartPCFixtures(context.Background()); n != 0 || e != nil {
		t.Fatal(n, e)
	}
	if e := withDB(s.DB.Path, readOnly, func(db connection) error {
		_, e := db.one("SELECT 1 FROM jobs WHERE id=? AND status='queued' AND task=?", pc.ID, pc.Request.Task)
		return e
	}); e != nil {
		t.Fatal(e)
	}
	if e := os.Remove(filepath.Join(filepath.Dir(s.DB.Path), "synthetic.marker")); e != nil {
		t.Fatal(e)
	}
	if _, e := s.restartPCFixtures(context.Background()); e == nil {
		t.Fatal("unmarked")
	}
}
func TestPCRestartBatch(t *testing.T) {
	w, pc := queuedPC(t)
	s := w.Queue.Service
	ctx := context.Background()
	if e := s.DB.whileStopped(func() error {
		_, e := pc.claim(ctx, w, new(workerJob))
		return e
	}); e != nil {
		t.Fatal(e)
	}
	mutateFixture(t, s.DB, "INSERT INTO jobs SELECT 'ffffffffffffffffffffffffffffffff',project,case_id,profile,task,status,detail,created,updated FROM jobs")
	stageText(t, filepath.Dir(s.DB.Path), "terminal-ffffffffffffffffffffffffffffffff.json", "{}")
	if n, e := s.restartPCFixtures(ctx); e == nil || n != 0 {
		t.Fatal("corrupt terminal marker", n, e)
	}
	if e := withDB(s.DB.Path, readOnly, func(db connection) error {
		_, e := db.one("SELECT 1 WHERE (SELECT count(*) FROM jobs WHERE status='running' AND task!='')=2 AND NOT EXISTS(SELECT 1 FROM audit WHERE action='job.restart')")
		return e
	}); e != nil {
		t.Fatal("partial rollback", e)
	}
}
func TestPCRestartRace(t *testing.T) {
	w, pc := queuedPC(t)
	s := w.Queue.Service
	ctx := context.Background()
	if e := s.DB.whileStopped(func() error {
		_, e := pc.claim(ctx, w, new(workerJob))
		return e
	}); e != nil {
		t.Fatal(e)
	}
	results := make(chan int, 8)
	for range 8 {
		go func() {
			n, e := s.restartPCFixtures(ctx)
			if e != nil && e != ErrStorage {
				t.Error(e)
			}
			results <- n
		}()
	}
	total := 0
	for range 8 {
		total += <-results
	}
	if total != 1 {
		t.Fatal("recovered", total)
	}
	if e := withDB(s.DB.Path, readOnly, func(db connection) error {
		_, e := db.one("SELECT 1 WHERE (SELECT count(*) FROM audit WHERE action='job.restart')=1")
		return e
	}); e != nil {
		t.Fatal(e)
	}
}
