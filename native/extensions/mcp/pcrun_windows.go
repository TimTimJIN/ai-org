package mcp

import (
	"context"
	"os"
)

// pcRun binds a local fixture to one queued receipt. The adapter must be
// synthetic and cooperative. No desktop integration or remote dispatch.
type pcRun struct {
	ID       string
	Request  pcRequest
	Approval pcApproval
}

func (w ResearchWorker) runPCFixture(ctx context.Context, pc pcRun, adapter FixtureAdapter) (WorkerStep, error) {
	if adapter == nil || !jobID.MatchString(pc.ID) {
		return WorkerStep{}, ErrArguments
	}
	if _, err := parsePC(pc.Request.Operation, pc.Request.Task); err != nil {
		return WorkerStep{}, err
	}
	return singleStep(w.runBound(ctx, adapter, nil, &pc))
}

func (pc pcRun) allowed(w ResearchWorker, db connection, j workerJob) bool {
	a := pc.Approval
	q := w.Queue
	p := w.Clients[a.Client]
	return p.ClientID == a.Client && q.Service.DB.actionAllowed(p, a.Project, "request_pc_task") &&
		q.Enabled[j.Profile] && q.Allowed[a.Project][j.Profile] &&
		a.matches(j.Project, *j.Client, pc.Request.fingerprint()) && a.verify(db, j.ID) == nil
}

func (pc pcRun) claim(ctx context.Context, w ResearchWorker, out *workerJob) (WorkerStep, error) {
	a, r := pc.Approval, pc.Request
	j := workerJob{pc.ID, a.Project, r.Case, "pc:" + r.Operation, &a.Client, &a.Control}
	step := WorkerStep{ID: j.ID}
	err := w.Queue.Service.DB.changeJournal(ctx, func(db connection, root *os.Root) error {
		receipt, e := researchReceipt(db, j.Project, ResearchInput{Key: r.Key}, r.fingerprint())
		if e != nil || receipt.ID != j.ID {
			return ErrDenied
		}
		if _, e = db.one(`SELECT 1 FROM jobs WHERE id=? AND project=? AND case_id=? AND profile=? AND status='queued' AND task=?`, j.ID, j.Project, j.Case, j.Profile, r.Task); e != nil {
			return e
		}
		if _, e = root.Lstat("terminal-" + j.ID + ".json"); !os.IsNotExist(e) {
			return ErrStorage
		}
		if !pc.allowed(w, db, j) {
			return ErrDenied
		}
		idle, e := checkIdle(w.Queue.Service.Cases, j.Case, a.Control)
		if e != nil || !idle {
			return ErrDenied
		}
		if e = workerEvent(ctx, db, root, j, "job.start", "ok"); e != nil {
			return e
		}
		*out = j
		step.Status = "running"
		return moveJob(db, j.ID, "queued", "running", "", false)
	})
	return step, err
}

func (r *execution) readTask(db connection) ([]byte, error) {
	if r.pc == nil || r.worker.Owner != nil {
		if !r.worker.permitted(db, r.job) {
			return nil, ErrDenied
		}
		b, e := r.job.runningTask(db)
		if e != nil || r.pc != nil && string(b) != r.pc.Request.Task || r.pc == nil && !(ResearchInput{r.job.Case, r.job.Profile, "fixture", string(b)}).valid() {
			return nil, ErrOperation
		}
		return b, nil
	}
	b, e := r.job.runningTask(db)
	if e != nil || string(b) != r.pc.Request.Task || !r.pc.allowed(r.worker, db, r.job) {
		return nil, ErrDenied
	}
	return b, nil
}

func (r *execution) actor() string {
	if r.pc != nil {
		return "MCP PC"
	}
	return "MCP research"
}

func (r *execution) failureDetail() string {
	if r.pc != nil && r.worker.engines != nil {
		return "PC work did not complete; check the app, its login and usage limit on the PC. Not sent again."
	}
	if r.pc != nil {
		return "PC fixture did not complete"
	}
	return "Research did not complete"
}
