package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func queuedPC(t *testing.T) (ResearchWorker, pcRun) {
	t.Helper()
	q, p, a, approval := pcQueueFixture(t)
	r, e := q.requestPCFixture(context.Background(), p, "one", a, approval)
	if e != nil {
		t.Fatal(e)
	}
	return ResearchWorker{Queue: q, Clients: map[string]Principal{p.ClientID: p}}, pcRun{r.ID, a, approval}
}

func TestPCRunRace(t *testing.T) {
	w, pc := queuedPC(t)
	var calls atomic.Int32
	results := make(chan WorkerStep, 8)
	adapter := func(_ context.Context, task string, check func() error) error {
		calls.Add(1)
		if task != pc.Request.Task {
			t.Error("task")
		}
		return check()
	}
	for range 8 {
		go func() { step, _ := w.runPCFixture(context.Background(), pc, adapter); results <- step }()
	}
	hits := 0
	for range 8 {
		if <-results == (WorkerStep{pc.ID, "completed"}) {
			hits++
		}
	}
	if hits != 1 || calls.Load() != 1 {
		t.Fatal(hits, calls.Load())
	}
	b, e := os.ReadFile(filepath.Join(w.Queue.Service.Cases, pc.Request.Case, "STATUS.md"))
	if e != nil || !strings.HasPrefix(string(b), "# MCP PC作業状況") || strings.Contains(string(b), pc.Request.Task) {
		t.Fatal("status")
	}
	if e = withDB(w.Queue.Service.DB.Path, readOnly, func(db connection) error {
		_, e := db.one("SELECT 1 FROM jobs WHERE id=? AND status='completed' AND task=''", pc.ID)
		return e
	}); e != nil {
		t.Fatal(e)
	}
	if _, e := w.runPCFixture(context.Background(), pc, adapter); e == nil || calls.Load() != 1 {
		t.Fatal("replayed")
	}
}

func TestPCRunRevocation(t *testing.T) {
	for _, mode := range []string{"expired", "changed", "disabled", "revoked", "during"} {
		t.Run(mode, func(t *testing.T) {
			w, pc := queuedPC(t)
			db := w.Queue.Service.DB
			switch mode {
			case "expired":
				pc.Approval.Expires = time.Now()
			case "changed":
				mutateFixture(t, db, "UPDATE jobs SET task='other'")
			case "disabled":
				delete(w.Clients, "client")
			case "revoked":
				mutateFixture(t, db, "DELETE FROM pc_authority")
			}
			calls := 0
			step, e := w.runPCFixture(context.Background(), pc, func(_ context.Context, _ string, check func() error) error {
				calls++
				mutateFixture(t, db, "DELETE FROM pc_authority")
				if check() == nil {
					t.Error("revoked")
				}
				return nil
			})
			if mode == "during" {
				if e != nil || calls != 1 || step.Status != "stopped" {
					t.Fatal(e, calls, step)
				}
			} else if e == nil || calls != 0 {
				t.Fatal(e, calls)
			}
		})
	}
}

func TestPCRunPause(t *testing.T) {
	w, pc := queuedPC(t)
	ctx := context.Background()
	q := w.Queue
	var rid string
	step, e := w.runPCFixture(ctx, pc, func(_ context.Context, _ string, check func() error) error {
		pause, err := q.Service.Pause(ctx, controller, "one", pc.Request.Case)
		if err != nil {
			t.Error(err)
			return err
		}
		rid = pause.RequestID
		if check() == nil {
			t.Error("pause missed")
		}
		return nil
	})
	if e != nil || step.Status != "stopped" {
		t.Fatal(e, step)
	}
	if _, e = q.Service.Resume(ctx, controller, "one", pc.Request.Case, rid, "continue"); e != nil {
		t.Fatal(e)
	}
	adapter := func(_ context.Context, _ string, check func() error) error { return check() }
	if _, e = w.runPCFixture(ctx, pc, adapter); e == nil {
		t.Fatal("replayed")
	}
	pc.Request.Key = "fresh"
	pc.Approval.Fingerprint = pc.Request.fingerprint()
	p := w.Clients["client"]
	if _, e = q.requestPCFixture(ctx, p, "one", pc.Request, pc.Approval); e == nil {
		t.Fatal("stale control")
	}
	pc.Approval.Control = rid
	job, e := q.requestPCFixture(ctx, p, "one", pc.Request, pc.Approval)
	if e != nil {
		t.Fatal(e)
	}
	pc.ID = job.ID
	step, e = w.runPCFixture(ctx, pc, adapter)
	if e != nil || step.Status != "completed" {
		t.Fatal(e, step)
	}
}
