package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

type JobIssue struct {
	ID     string `json:"job_id"`
	Reason string `json:"reason"`
}
type JobInspection struct {
	Scope   string     `json:"scope"`
	Checked int        `json:"checked"`
	Issues  []JobIssue `json:"issues"`
}
type inspectedJob struct {
	ID, Project, Case, Status, Detail string
	Artifact                          *published
	started, finished                 int64
	outcome                           string
	conflict                          bool
}

const inspectSQL = `SELECT json_object('id',j.id,'project',j.project,'case',j.case_id,'status',j.status,'detail',j.detail,
 'artifact',json(CASE WHEN a.id IS NOT NULL THEN json_object('case_id',a.case_id,'name',a.name,'size',a.size,'sha256',a.sha256) END))
 FROM jobs j LEFT JOIN artifacts a ON a.project=j.project AND a.case_id=j.case_id
 AND a.name='research-'||j.id||'.md'
 WHERE substr(j.profile,1,3)<>'pc:' ORDER BY j.id LIMIT 10001`

// InspectJobs is read-only. Files must be from the same stopped snapshot as
// the database. Never return task text, paths or details to the CLI.
func (s Store) InspectJobs(ctx context.Context) (JobInspection, error) {
	root, e := os.OpenRoot(filepath.Dir(s.Path))
	if e != nil {
		return JobInspection{}, ErrStorage
	}
	defer root.Close()
	var result JobInspection
	e = withDB(s.Path, readOnly, func(db connection) error {
		return db.transaction(false, func() error {
			var err error
			result, err = inspectJobs(ctx, db, root)
			return err
		})
	})
	if e != nil {
		return JobInspection{}, e
	}
	return result, nil
}

func inspectJobs(ctx context.Context, db connection, root *os.Root) (JobInspection, error) {
	byID := map[string]*inspectedJob{}
	var rows []*inspectedJob
	e := db.rows(inspectSQL, func(b []byte) error {
		var j inspectedJob
		if json.Unmarshal(b, &j) != nil || !jobID.MatchString(j.ID) || !validCase.MatchString(j.Case) || !projectID.MatchString(j.Project) || byID[j.ID] != nil || len(rows) >= 10000 {
			return ErrStorage
		}
		byID[j.ID] = &j
		rows = append(rows, &j)
		return ctx.Err()
	})
	if e != nil {
		return JobInspection{}, e
	}
	_, _, e = visitHistory(ctx, db, root, func(ev auditEvent) {
		if j := byID[ev.Target]; j != nil && ev.Actor == "worker" {
			j.observe(ev)
		}
	})
	if e != nil {
		return JobInspection{}, e
	}
	report := JobInspection{Scope: "offline_registered_research_jobs_and_job_id_reports_only", Checked: len(rows), Issues: []JobIssue{}}
	for _, j := range rows {
		if ctx.Err() != nil {
			return JobInspection{}, ctx.Err()
		}
		j.inspect(root, func(reason string) { report.Issues = append(report.Issues, JobIssue{j.ID, reason}) })
	}
	return report, nil
}
func (j *inspectedJob) observe(ev auditEvent) {
	switch ev.Action {
	case "job.start":
		j.conflict = j.conflict || j.started != 0 || ev.Project != j.Project || ev.Outcome != "ok"
		j.started = ev.Seq
	case "job.finish":
		j.conflict = j.conflict || j.finished != 0 || ev.Project != j.Project
		j.finished, j.outcome = ev.Seq, ev.Outcome
	}
}
func (j *inspectedJob) invalidOrder() bool {
	return j.conflict || j.finished != 0 && (j.started == 0 || j.started >= j.finished || j.outcome != j.Status)
}
func (j *inspectedJob) inspect(root *os.Root, issue func(string)) {
	if j.invalidOrder() {
		issue("audit_conflict")
	}
	if j.started == 0 && j.finished == 0 && j.Status != "queued" && j.Status != "cancelled" {
		issue("missing_history")
	}
	if j.started != 0 && j.finished == 0 && j.Status != "running" {
		issue("missing_finish")
	}
	if j.Status == "running" || j.Status == "interrupted" || j.Status == "completed_cleanup_required" {
		issue("inspect_claim")
	}
	j.inspectEvidence(root, issue)
	j.inspectOutput(root, issue)
}
func (j *inspectedJob) inspectEvidence(root *os.Root, issue func(string)) {
	if _, err := root.Lstat("terminal-" + j.ID + ".json"); !errors.Is(err, os.ErrNotExist) {
		rec, e := terminalRecord(root, j.ID)
		switch {
		case err != nil || e != nil:
			issue("invalid_evidence")
		case j.Status == "running":
			issue("pending_recovery")
		case rec.Status != j.Status || rec.Detail != j.Detail:
			issue("evidence_conflict")

		}
	}
}

func (j *inspectedJob) inspectOutput(root *os.Root, issue func(string)) {
	if j.Artifact == nil {
		name := filepath.Join("cases", j.Case, "outputs", "research-"+j.ID+".md")
		if _, e := root.Lstat(name); e == nil {
			issue("unregistered_output")
		} else if !errors.Is(e, os.ErrNotExist) {
			issue("unreadable_output")
		}
		return
	}
	s := CaseService{Cases: filepath.Join(root.Name(), "cases")}
	if _, e := s.loadOutput(*j.Artifact); e != nil {
		issue("artifact_mismatch")
	}
	if j.Status != "completed" && j.Status != "completed_cleanup_required" {
		issue("publication_conflict")
	}
}
