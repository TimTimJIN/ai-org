package mcp

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/catalog"
	"ai-org/native/internal/editing"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// ResearchQueue stages jobs in an isolated migration database. Profiles and
// project allowlists come from trusted local settings. No worker is started.
type ResearchQueue struct {
	Service CaseService
	Enabled map[string]bool
	Allowed map[string]map[string]bool
	Daily   map[string]int
}
type ResearchInput struct {
	Case    string `json:"case_id"`
	Profile string `json:"profile"`
	Key     string `json:"request_key"`
	Task    string `json:"task"`
}
type QueuedJob struct {
	ID     string `json:"job_id"`
	Status string `json:"status"`
}

func (a ResearchInput) fingerprint() string {
	raw := fmt.Sprintf(`["request_research", {"case_id": %s, "profile": %s, "request_key": %s, "task": %s}]`, legacyString(a.Case), legacyString(a.Profile), legacyString(a.Key), legacyString(a.Task))
	return fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
}
func (a ResearchInput) valid() bool {
	task := strings.TrimFunc(a.Task, func(r rune) bool { return unicode.IsSpace(r) || r >= 28 && r <= 31 })
	return validCase.MatchString(a.Case) && projectID.MatchString(a.Key) && projectID.MatchString(a.Profile) &&
		utf8.ValidString(a.Task) && !strings.ContainsRune(a.Task, 0) && task != "" && utf8.RuneCountInString(task) <= 12000
}
func (q ResearchQueue) Request(ctx context.Context, p Principal, project string, a ResearchInput) (QueuedJob, error) {
	target := a.Case
	if !validCase.MatchString(target) {
		target = ""
	}
	return intake(ctx, q.Service, p, project, "request_research", target, func(db connection) (QueuedJob, error) {
		if !a.valid() {
			return QueuedJob{}, ErrArguments
		}
		fp := a.fingerprint()
		old, e := researchReceipt(db, project, a, fp)
		if e != ErrUnavailable {
			return old, e
		}
		if !q.Enabled[a.Profile] || !q.Allowed[project][a.Profile] {
			return QueuedJob{}, ErrDenied
		}
		return q.enqueue(ctx, db, p.ClientID, project, a, fp)
	})
}
func (q ResearchQueue) enqueue(ctx context.Context, db connection, actor, project string, a ResearchInput, fp string) (QueuedJob, error) {
	daily, found := q.Daily[project]
	if !found {
		daily = 20
	}
	if e := queueRoom(db, project, a.Case, daily); e != nil {
		return QueuedJob{}, e
	}
	return q.stage(ctx, db, actor, project, a, fp)
}
func researchReceipt(db connection, project string, a ResearchInput, fp string) (QueuedJob, error) {
	b, e := db.one("SELECT json_object('fp',fingerprint,'job',json(result)) FROM requests WHERE project=? AND key=?", project, a.Key)
	if e != nil {
		return QueuedJob{}, e
	}
	var prior struct {
		FP  string
		Job QueuedJob
	}
	if json.Unmarshal(b, &prior) != nil || prior.FP != fp || prior.Job.Status != "queued" || !jobID.MatchString(prior.Job.ID) {
		return QueuedJob{}, ErrOperation
	}
	return prior.Job, nil
}

const queueCheck = `SELECT 'ok' WHERE EXISTS(SELECT 1 FROM cases WHERE case_id=?1 AND project=?2)
 AND NOT EXISTS(SELECT 1 FROM jobs WHERE case_id=?1 AND status IN ('queued','running'))
 AND (SELECT count(*) FROM jobs WHERE status='queued')<50
 AND (SELECT count(*) FROM jobs WHERE project=?2 AND status='queued')<10
 AND (SELECT count(*) FROM jobs WHERE project=?2 AND created>CAST(?3 AS REAL))<CAST(?4 AS INTEGER)`

func seconds(t time.Time) string { return strconv.FormatFloat(float64(t.UnixMicro())/1e6, 'f', -1, 64) }
func queueRoom(db connection, project, id string, daily int) error {
	_, e := db.one(queueCheck, id, project, seconds(time.Now().Add(-24*time.Hour)), strconv.Itoa(daily))
	return e
}

func (q ResearchQueue) stage(ctx context.Context, db connection, actor, project string, a ResearchInput, fp string) (QueuedJob, error) {
	if _, e := (catalog.Catalog{Cases: q.Service.Cases}).Read(a.Case); e != nil {
		return QueuedJob{}, e
	}
	f, e := casestore.Open(q.Service.Cases, a.Case)
	if e != nil {
		return QueuedJob{}, e
	}
	defer f.Close()
	var id [16]byte
	rand.Read(id[:])
	id[6] = id[6]&15 | 64
	id[8] = id[8]&63 | 128
	r := QueuedJob{fmt.Sprintf("%x", id), "queued"}
	e = editing.New(f).WithIdle(func(control string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return insertResearch(db, actor, project, a, fp, r, control)
	})
	return r, e
}
func insertResearch(db connection, actor, project string, a ResearchInput, fp string, r QueuedJob, control string) error {
	const insert = `INSERT INTO jobs(id,project,case_id,profile,task,status,detail,created,updated)
 VALUES(?1,?2,?3,?4,?5,'queued','',CAST(?6 AS REAL),CAST(?6 AS REAL))`
	if e := db.rows(insert, nil, r.ID, project, a.Case, a.Profile, a.Task, seconds(time.Now())); e != nil {
		return e
	}
	if e := db.rows("INSERT INTO job_authority(id,client,control_id) VALUES(?,?,?)", nil, r.ID, actor, control); e != nil {
		return e
	}
	raw, _ := json.Marshal(r)
	if e := db.rows("INSERT INTO requests(project,key,fingerprint,result) VALUES(?,?,?,?)", nil, project, a.Key, fp, string(raw)); e != nil {
		return e
	}
	if got, e := researchReceipt(db, project, a, fp); e != nil || got != r {
		return ErrStorage
	}
	_, e := db.one(`SELECT 1 FROM jobs j JOIN job_authority a ON j.id=a.id
 WHERE j.id=? AND j.project=? AND j.case_id=? AND j.profile=? AND j.task=? AND j.status='queued' AND a.client=? AND a.control_id=?`, r.ID, project, a.Case, a.Profile, a.Task, actor, control)
	return e
}
