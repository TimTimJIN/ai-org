package mcp

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FixtureAdapter receives only the synthetic task and a cooperative checkpoint.
// Never provide a remote adapter or a real database to this offline probe.
type FixtureAdapter func(context.Context, string, func() error) error

type execution struct {
	pc     *pcRun
	worker ResearchWorker
	job    workerJob
	edit   *editing.Manager
	token  string
}

func (w ResearchWorker) RunFixture(ctx context.Context, adapter FixtureAdapter) (WorkerStep, error) {
	return singleStep(w.runFixture(ctx, adapter, nil))
}
func (w ResearchWorker) runFixture(ctx context.Context, adapter FixtureAdapter, report FixtureReport) (WorkerStep, error) {
	return w.runBound(ctx, adapter, report, nil)
}
func (w ResearchWorker) runBound(ctx context.Context, adapter FixtureAdapter, report FixtureReport, pc *pcRun) (WorkerStep, error) {
	s := w.Queue.Service.DB
	dir := filepath.Dir(s.Path)
	fixture := fixtureRoot(dir) && fixtureRoot(filepath.Dir(w.Queue.Service.Cases))
	// Real cases are only for the running server, which asks for every approval.
	live := w.engines != nil && w.Owner != nil && s.Held
	if adapter == nil && report == nil && !live || !fixture && !live {
		return WorkerStep{}, ErrStorage
	}
	var step WorkerStep
	e := s.whileStopped(func() error {
		var j workerJob
		var err error
		if pc == nil {
			step, err = w.claimLocked(ctx, &j)
		} else {
			step, err = pc.claim(ctx, w, &j)
		}
		if err != nil || step.Status != "running" {
			return err
		}
		run := execution{worker: w, job: j, pc: pc}
		if w.Owner != nil && j.desktop() {
			// Without it the execution ends before the start.
			run.pc = w.Owner.desktop(j)
		}
		if live {
			adapter, report = nil, w.engines.report(j, w.Owner.Config)
		}
		status, detail := run.execute(ctx, adapter, report)
		step.Status = status
		// Stop requests cancel work, not the bounded terminal bookkeeping.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		return s.finishFixture(cleanup, j, status, detail)
	})
	if e != nil {
		return WorkerStep{}, e
	}
	return step, nil
}

func fixtureRoot(dir string) bool {
	actual, e := filepath.EvalSymlinks(dir)
	if e != nil || !strings.EqualFold(actual, dir) {
		return false
	}
	temp, e := filepath.EvalSymlinks(os.TempDir())
	if e != nil {
		return false
	}
	rel, e := filepath.Rel(temp, dir)
	if e != nil || rel == "." || !filepath.IsLocal(rel) {
		return false
	}
	path := filepath.Join(dir, "synthetic.marker")
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() != 14 {
		return false
	}
	b, e := os.ReadFile(path)
	return e == nil && string(b) == "temporary-only"
}

func (r *execution) execute(ctx context.Context, adapter FixtureAdapter, report FixtureReport) (status, detail string) {
	f, e := casestore.Open(r.worker.Queue.Service.Cases, r.job.Case)
	if e != nil {
		return "failed", "Case unavailable"
	}
	defer f.Close()
	r.edit = editing.New(f)
	r.token, e = r.edit.Acquire(r.actor() + " " + r.job.ID)
	if e != nil {
		return "cancelled", "Case paused or busy"
	}
	defer func() {
		if recover() != nil {
			status, detail = "failed", r.failureDetail()
		}
		var statusErr error
		if ctx.Err() == nil && status != "stopped" && status != "cancelled" {
			statusErr = r.writeStatus(f, status, detail)
		}
		stopped, err := r.release()
		status, detail = cleanupOutcome(status, detail, report != nil, stopped || ctx.Err() != nil, err, statusErr)
	}()
	if !r.ready() {
		return "cancelled", "Authority or stop generation changed before start"
	}
	task, e := r.task(ctx)
	if e != nil {
		return "cancelled", "Authority or stop generation changed before start"
	}
	check := func() error {
		current, e := r.task(ctx)
		if e != nil || current != task {
			return ErrOperation
		}
		return nil
	}
	var body []byte
	var err error
	if report != nil {
		err = r.invoke(ctx, f, task, check, func(c context.Context, prompt string, verify func() error) error {
			var e error
			body, e = report(c, prompt, verify)
			return e
		})
	} else {
		err = r.invoke(ctx, f, task, check, adapter)
	}
	if check() != nil {
		return "stopped", "Stopped without automatic retry"
	}
	if err != nil {
		return "failed", r.failureDetail()
	}
	if report != nil {
		if err = r.publishReport(ctx, f, task, body); err != nil {
			return "failed", "Artifact publication did not complete"
		}
		return "completed", "Approved artifact available"
	}
	return "completed", "Synthetic adapter completed"
}

func (r *execution) ready() bool {
	st, e := r.edit.Status(r.token)
	if e != nil || !st.Mine || st.State != "active" {
		return false
	}
	if st.RequestID == nil {
		return *r.job.Control == "" && !st.Needs
	}
	if *st.RequestID != *r.job.Control {
		return false
	}
	if st.Needs {
		_, e = r.edit.ConfirmDirection(r.token, *st.RequestID)
	}
	return e == nil
}

func (r *execution) task(ctx context.Context) (string, error) {
	j := r.job
	if ctx.Err() != nil {
		return "", ErrDenied
	}
	var b []byte
	e := withDB(r.worker.Queue.Service.DB.Path, readOnly, func(db connection) error {
		var err error
		b, err = r.readTask(db)
		return err
	})
	if e != nil {
		return "", ErrOperation
	}
	st, e := r.edit.Status(r.token)
	if e != nil || !st.Mine || st.State != "active" || st.Needs || ctx.Err() != nil {
		return "", ErrOperation
	}
	generation := ""
	if st.RequestID != nil {
		generation = *st.RequestID
	}
	if generation != *j.Control {
		return "", ErrOperation
	}
	return string(b), nil
}

func (r *execution) release() (bool, error) {
	stopped := false
	for range 5 {
		st, e := r.edit.Status(r.token)
		if e != nil || !st.Mine {
			return stopped, ErrOperation
		}
		if st.State == "paused" {
			stopped = true
		}
		if st.Phase == "pending" && st.RequestID != nil {
			if _, e = r.edit.AcknowledgePause(r.token, *st.RequestID); e != nil {
				continue
			}
		}
		if r.edit.Release(r.token) == nil {
			return stopped, nil
		}
	}
	return stopped, ErrOperation
}

func (j workerJob) runningTask(db connection) ([]byte, error) {
	const current = `SELECT j.task FROM jobs j JOIN cases c ON j.project=c.project AND j.case_id=c.case_id
 JOIN job_authority a ON j.id=a.id
 WHERE j.id=? AND j.project=? AND j.case_id=? AND j.profile=? AND j.status='running'
 AND a.client=? AND a.control_id=?`
	return db.one(current, j.ID, j.Project, j.Case, j.Profile, *j.Client, *j.Control)
}

func cleanupOutcome(status, detail string, report, stopped bool, releaseErr, statusErr error) (string, string) {
	const inspect = "Local status/claim cleanup needs inspection; no automatic recovery"
	if report && status == "completed" && (releaseErr != nil || stopped || statusErr != nil) {
		return "completed_cleanup_required", "Approved artifact available; inspect local status and claim"
	}
	if releaseErr != nil {
		return "interrupted", inspect
	}
	if stopped {
		return "stopped", "Stopped without automatic retry"
	}
	if statusErr == nil {
		return status, detail
	}
	if status == "completed" {
		return "completed_cleanup_required", inspect
	}
	return "interrupted", inspect
}
