package mcp

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/catalog"
	"ai-org/native/internal/editing"
	"context"
	"encoding/json"
	"os"
	"strings"
	"time"
)

// ResearchWorker exercises queue transitions in an isolated database. Clients
// contains only enabled principals from a trusted snapshot. No adapter runs.
type ResearchWorker struct {
	Queue   ResearchQueue
	Clients map[string]Principal
	Owner   *Approvals // With it, every job needs its own approval, desktop work included.
	engines *Engines   // What a job may use. Tests without it give an adapter instead.
}

type workerJob struct {
	ID, Project, Case, Profile string
	Client, Control            *string
}
type WorkerStep struct{ ID, Status string }

const nextResearch = `SELECT json_object('id',j.id,'project',j.project,'case',j.case_id,'profile',j.profile,
 'client',a.client,'control',a.control_id)
 FROM jobs j LEFT JOIN job_authority a ON j.id=a.id
 WHERE j.status='queued' AND (?='yes' OR substr(j.profile,1,3)<>'pc:')
 ORDER BY j.created,j.id LIMIT 1`

// ClaimNext marks at most one row running. The returned ID is not permission
// to send a request. A future executor must acquire the case and revalidate.
func (w ResearchWorker) ClaimNext(ctx context.Context) (WorkerStep, error) {
	s := w.Queue.Service.DB
	var result WorkerStep
	e := s.whileStopped(func() error {
		var err error
		result, err = singleStep(w.claimLocked(ctx, new(workerJob)))
		return err
	})
	if e != nil {
		return WorkerStep{}, e
	}
	return result, nil
}
func (w ResearchWorker) claimLocked(ctx context.Context, out *workerJob) (WorkerStep, error) {
	var result WorkerStep
	e := w.Queue.Service.DB.changeJournal(ctx, func(db connection, root *os.Root) error {
		desktop := "no"
		if w.Owner != nil {
			desktop = "yes"
		}
		b, e := db.one(nextResearch, desktop)
		if e == ErrUnavailable {
			return errIdle
		}
		if e != nil {
			return e
		}
		var j workerJob
		if json.Unmarshal(b, &j) != nil || !jobID.MatchString(j.ID) || !projectID.MatchString(j.Project) || !validCase.MatchString(j.Case) {
			return ErrStorage
		}
		if _, err := root.Lstat("terminal-" + j.ID + ".json"); !os.IsNotExist(err) {
			return ErrStorage
		}
		if e = workerEvent(ctx, db, root, j, "job.start", "ok"); e != nil {
			return e
		}
		*out = j
		result.ID = j.ID
		allowed, e := w.authorized(db, j)
		if e != nil {
			return e
		}
		if allowed {
			result.Status = "running"
			return moveJob(db, j.ID, "queued", "running", "", false)
		}
		result.Status = "cancelled"
		if e = moveJob(db, j.ID, "queued", "cancelled", "Authority or stop generation changed before start", true); e != nil {
			return e
		}
		return workerEvent(ctx, db, root, j, "job.finish", "cancelled")
	})

	if e != nil {
		return WorkerStep{}, e
	}
	return result, nil
}

func (w ResearchWorker) authorized(db connection, j workerJob) (bool, error) {
	q := w.Queue
	if !w.permitted(db, j) {
		return false, nil
	}
	if _, e := db.one("SELECT 1 FROM cases WHERE project=? AND case_id=?", j.Project, j.Case); e != nil {
		if e != ErrUnavailable {
			return false, e
		}
		return false, nil
	}
	return checkIdle(q.Service.Cases, j.Case, *j.Control)
}
func checkIdle(cases, id, control string) (bool, error) {
	now, idle, e := idleControl(cases, id)
	return idle && now == control, e
}

// idleControl returns the last stop of a case that nobody edits or has stopped.
func idleControl(cases, id string) (string, bool, error) {
	if _, e := (catalog.Catalog{Cases: cases}).Read(id); e != nil {
		return "", false, nil
	}
	f, e := casestore.Open(cases, id)
	if e != nil {
		return "", false, nil
	}
	defer f.Close()
	st, e := editing.New(f).Status("")
	if e != nil {
		return "", false, e
	}
	if st.State != "active" || st.Owner != nil {
		return "", false, nil
	}
	if st.RequestID == nil {
		return "", true, nil
	}
	return *st.RequestID, true, nil
}

func workerEvent(ctx context.Context, db connection, root *os.Root, j workerJob, action, outcome string) error {
	now := time.Now()
	return appendEvent(ctx, db, root, auditEvent{Actor: "worker", Project: j.Project, Action: action, Target: j.ID, Outcome: outcome, At: float64(now.Unix()) + float64(now.Nanosecond())/1e9})
}
func moveJob(db connection, id, from, to, detail string, clear bool) error {
	const update = `UPDATE jobs SET status=?,detail=?,updated=CAST(? AS REAL),task=CASE WHEN ?='yes' THEN '' ELSE task END WHERE id=? AND status=?`
	flag := "no"
	if clear {
		flag = "yes"
	}
	if e := db.rows(update, nil, to, detail, seconds(time.Now()), flag, id, from); e != nil {
		return e
	}
	_, e := db.one("SELECT 1 FROM jobs WHERE changes()=1 AND id=? AND status=? AND detail=? AND (?='no' OR task='')", id, to, detail, flag)
	return e
}

// permitted reports whether a job may run, or go on, at this moment.
func (w ResearchWorker) permitted(db connection, j workerJob) bool {
	if w.Owner != nil && (j.Client == nil || j.Control == nil || w.Owner.authorized(db, j.ID) != nil) {
		return false
	}
	return w.Owner != nil && j.desktop() || w.clientAllowed(j)
}

func (j workerJob) desktop() bool { return strings.HasPrefix(j.Profile, "pc:") }

func (w ResearchWorker) clientAllowed(j workerJob) bool {
	q := w.Queue
	if j.Client == nil || j.Control == nil || !projectID.MatchString(j.Profile) || !q.Enabled[j.Profile] || !q.Allowed[j.Project][j.Profile] {
		return false
	}
	p := w.Clients[*j.Client]
	return p.ClientID == *j.Client && q.Service.DB.actionAllowed(p, j.Project, "request_research")
}
