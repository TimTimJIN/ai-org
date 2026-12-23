package mcp

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// pcApproval represents an independent local decision in a synthetic test.
// Never deserialize it from a caller or register this probe as an RPC tool.
type pcApproval struct {
	Material                                      string
	Project, Client, Family, Control, Fingerprint string
	Expires                                       time.Time
}

type pcRequest struct{ Case, Operation, Key, Task string }

func (a pcRequest) fingerprint() string {
	raw := fmt.Sprintf(`["request_pc_task", {"case_id": %s, "operation": %s, "request_key": %s, "task": %s}]`, legacyString(a.Case), legacyString(a.Operation), legacyString(a.Key), legacyString(a.Task))
	return fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
}

func (q ResearchQueue) requestPCFixture(ctx context.Context, p Principal, project string, a pcRequest, approval pcApproval) (QueuedJob, error) {
	if !fixtureRoot(filepath.Dir(q.Service.DB.Path)) || !fixtureRoot(filepath.Dir(q.Service.Cases)) {
		return QueuedJob{}, ErrStorage
	}
	return intakeJournal(ctx, q.Service, p, project, "request_pc_task", a.Case, func(db connection, root *os.Root) (QueuedJob, error) {
		if !validCase.MatchString(a.Case) || !projectID.MatchString(a.Key) {
			return QueuedJob{}, ErrArguments
		}
		if _, e := parsePC(a.Operation, a.Task); e != nil {
			return QueuedJob{}, e
		}
		fp := a.fingerprint()
		job := ResearchInput{a.Case, "pc:" + a.Operation, a.Key, a.Task}
		if !q.Enabled[job.Profile] || !q.Allowed[project][job.Profile] || !approval.matches(project, p.ClientID, fp) {
			return QueuedJob{}, ErrDenied
		}
		return q.queueApprovedPC(ctx, db, root, job, approval)
	})
}

func (q ResearchQueue) queueApprovedPC(ctx context.Context, db connection, root *os.Root, job ResearchInput, approval pcApproval) (QueuedJob, error) {
	project, fp := approval.Project, approval.Fingerprint
	old, e := researchReceipt(db, project, job, fp)
	if e == nil {
		return old, approval.verify(db, old.ID)
	}
	if e != ErrUnavailable {
		return QueuedJob{}, e
	}
	r, e := q.enqueue(ctx, db, approval.Client, project, job, fp)
	if e != nil {
		return QueuedJob{}, e
	}
	if e = db.rows("INSERT INTO pc_authority(id,family) VALUES(?,?)", nil, r.ID, approval.Family); e != nil {
		return QueuedJob{}, e
	}
	if e = approval.verify(db, r.ID); e != nil {
		return QueuedJob{}, e
	}
	return r, appendEvent(ctx, db, root, auditEvent{At: float64(time.Now().UnixMicro()) / 1e6, Actor: approval.Client, Project: project, Action: job.Profile, Target: r.ID, Outcome: "queued"})
}

func (a pcApproval) matches(project, client, fp string) bool {
	return a.Project == project && a.Client == client && a.Fingerprint == fp && jobID.MatchString(a.Family) && time.Now().Before(a.Expires)
}

func (a pcApproval) verify(db connection, id string) error {
	if !time.Now().Before(a.Expires) {
		return ErrDenied
	}
	_, e := db.one(`SELECT 1 FROM pc_authority p JOIN job_authority j ON j.id=p.id
 JOIN jobs b ON b.id=p.id WHERE p.id=? AND p.family=? AND j.client=? AND j.control_id=? AND b.project=?`, id, a.Family, a.Client, a.Control, a.Project)
	return e
}
