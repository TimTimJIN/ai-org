package mcp

import (
	"ai-org/native/internal/casestore"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

// Approvals turns a request of the outside owner into one job, after the owner
// has compared a code and approved the exact request. A proposal queues
// nothing, and an approval covers one job for one hour
// (research: and the time it may take).
type Approvals struct {
	Queue  ResearchQueue
	Config *Config
}

// NewApprovals takes every permission from the setup.
func NewApprovals(service CaseService, c *Config) Approvals {
	q := ResearchQueue{service, map[string]bool{}, map[string]map[string]bool{}, map[string]int{}}
	for name, p := range c.Profiles {
		q.Enabled[name] = p.Enabled
	}
	q.Service.DB.Projects, q.Service.ShareStatus = map[string]bool{}, map[string]bool{}
	for name, p := range c.Projects {
		q.Service.DB.Projects[name], q.Service.ShareStatus[name] = true, p.ShareStatus
		q.Allowed[name], q.Daily[name] = map[string]bool{}, p.Daily
		for _, profile := range p.Profiles {
			q.Allowed[name][profile] = true
		}
	}
	return Approvals{q, c}
}

// Worker runs only what the owner has approved.
func (s Approvals) Worker() ResearchWorker {
	clients := map[string]Principal{}
	for name, c := range s.Config.Clients {
		if c.Enabled {
			clients[name] = Principal{c.Project, name, baseScopes}
		}
	}
	return ResearchWorker{Queue: s.Queue, Clients: clients, Owner: &s}
}

// Ask is one request: an operation on the desktop, or research with a profile.
type Ask struct {
	Case      string `json:"case_id"`
	Operation string `json:"operation,omitempty"`
	Profile   string `json:"profile,omitempty"`
	Key       string `json:"request_key"`
	Task      string `json:"task"`
}

// PendingAsk is what the owner compares. It is also the stored form, the same
// as in the Python server.
type PendingAsk struct {
	Project string `json:"project"`
	Args    Ask    `json:"args"`
	Control string `json:"control"`
	Binding string `json:"binding"`
}

// Proposal is the reply to a request. Only an approved one has a job.
type Proposal struct {
	Status    string `json:"status"`
	Job       string `json:"job_id,omitempty"`
	Operation string `json:"operation,omitempty"`
	Code      string `json:"code,omitempty"`
	ExpiresIn int    `json:"expires_in,omitempty"`
	Message   string `json:"message,omitempty"`
}

// oneJob is what an approval is for. The worker compares all of it again.
type oneJob struct {
	Binding   string `json:"binding"`
	Job       string `json:"job"`
	Project   string `json:"project"`
	Operation string `json:"operation"`
	Case      string `json:"case_id"`
	Task      string `json:"task_hash"`
	// The files as they were when approved. The Python server refuses a job that
	// has this.
	Material string `json:"material,omitempty"`
}

const (
	proposalLife  = 5 * time.Minute
	approvalLife  = time.Hour
	proposalLimit = 10
	proposalText  = "Not queued. Owner must compare details and approve on the main PC. Retry identical request for job_id. Never approve via a tool."
)

func (a Ask) job() (ResearchInput, string) {
	if a.Operation != "" {
		return ResearchInput{a.Case, "pc:" + a.Operation, a.Key, a.Task}, pcRequest{a.Case, a.Operation, a.Key, a.Task}.fingerprint()
	}
	job := ResearchInput{a.Case, a.Profile, a.Key, a.Task}
	return job, job.fingerprint()
}

// Propose answers with a code to compare, or with the job once approved.
func (s Approvals) Propose(ctx context.Context, p Principal, project string, a Ask) (Proposal, error) {
	target := a.Case
	if !validCase.MatchString(target) {
		target = ""
	}
	return intake(ctx, s.Queue.Service, p, project, "propose_pc_task", target, func(db connection) (Proposal, error) {
		if err := s.permitted(p.ClientID, project, a); err != nil {
			return Proposal{}, err
		}
		// Before the case is checked: it is busy while the approved job runs.
		job, fp := a.job()
		if old, err := researchReceipt(db, project, job, fp); err == nil {
			return Proposal{Status: old.Status, Job: old.ID}, nil
		} else if err != ErrUnavailable {
			return Proposal{}, err
		}
		control, err := s.idle(db, project, a.Case)
		if err != nil {
			return Proposal{}, err
		}
		code, left, err := s.keep(db, p.ClientID, PendingAsk{project, a, control, s.Config.Binding})
		if err != nil {
			return Proposal{}, err
		}
		operation := a.Operation
		if operation == "" {
			operation = "request_research"
		}
		return Proposal{Status: "pending_local_approval", Operation: operation, Code: code, ExpiresIn: left, Message: proposalText}, nil
	})
}

// permitted checks a request against the setup, not against the case.
func (s Approvals) permitted(client, project string, a Ask) error {
	c := s.Config
	owner, found := c.Clients[client]
	job, _ := a.job()
	if !found || client != c.Owner.LocalClient || !owner.Enabled || owner.Project != project || (a.Operation == "") == (a.Profile == "") || !validCase.MatchString(a.Case) || !projectID.MatchString(a.Key) {
		return ErrDenied
	}
	if a.Operation != "" {
		if !slices.Contains(c.Operations, a.Operation) {
			return ErrDenied
		}
		_, err := parsePC(a.Operation, a.Task)
		return err
	}
	if !c.Authenticator || !c.Profiles[a.Profile].Enabled || !slices.Contains(c.Projects[project].Profiles, a.Profile) || !job.valid() {
		return ErrDenied
	}
	return nil
}

// idle returns the last stop of a case of the project, if nothing holds it.
func (s Approvals) idle(db connection, project, id string) (string, error) {
	if _, err := db.one("SELECT 1 FROM cases WHERE project=? AND case_id=?", project, id); err != nil {
		return "", err
	}
	control, idle, err := idleControl(s.Queue.Service.Cases, id)
	if err == nil && !idle {
		err = ErrDenied
	}
	return control, err
}

// keep stores the request for five minutes, or finds the same one again.
func (s Approvals) keep(db connection, client string, r PendingAsk) (string, int, error) {
	now := journalTime()
	if err := db.rows("DELETE FROM oauth WHERE kind IN ('pc_pending','pc_one') AND expires<=CAST(? AS REAL)", nil, stampTime(now)); err != nil {
		return "", 0, err
	}
	type row struct {
		Code, Data string
		Expires    float64
	}
	var rows []row
	err := db.rows("SELECT json_object('code',proof,'data',data,'expires',expires) FROM oauth WHERE kind='pc_pending' AND client=?", func(b []byte) error {
		var x row
		if json.Unmarshal(b, &x) != nil {
			return ErrStorage
		}
		rows = append(rows, x)
		return nil
	}, client)
	if err != nil {
		return "", 0, err
	}
	for _, x := range rows {
		var other PendingAsk
		if json.Unmarshal([]byte(x.Data), &other) != nil {
			return "", 0, ErrStorage
		}
		if other.Args.Key == r.Args.Key {
			if other != r {
				return "", 0, ErrOperation
			}
			return x.Code, int(x.Expires - now), nil
		}
	}
	if len(rows) >= proposalLimit {
		return "", 0, ErrOperation
	}
	var random [6]byte
	rand.Read(random[:])
	code, data := fmt.Sprintf("%X", random), encode(r)
	if err = db.rows("INSERT INTO oauth VALUES('pc_pending',?,?,?,CAST(? AS REAL))", nil, code, client, data, stampTime(now+proposalLife.Seconds())); err != nil {
		return "", 0, err
	}
	_, err = db.one("SELECT 1 FROM oauth WHERE kind='pc_pending' AND proof=? AND client=? AND data=?", code, client, data)
	return code, int(proposalLife.Seconds()), err
}

func encode(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// Review returns the request behind a code, for the owner to compare.
func (s Approvals) Review(ctx context.Context, code string) (PendingAsk, error) {
	var r PendingAsk
	err := s.Queue.Service.DB.changeJournal(ctx, func(db connection, _ *os.Root) (err error) {
		r, err = s.pending(db, code)
		return err
	})
	if err != nil {
		return PendingAsk{}, err
	}
	return r, nil
}

// pending reads a request and checks everything again that could have changed.
func (s Approvals) pending(db connection, code string) (PendingAsk, error) {
	client := s.Config.Owner.LocalClient
	raw, err := db.one("SELECT data FROM oauth WHERE kind='pc_pending' AND proof=? AND client=? AND expires>CAST(? AS REAL)", code, client, stampTime(journalTime()))
	if err != nil {
		return PendingAsk{}, err
	}
	var r PendingAsk
	if json.Unmarshal(raw, &r) != nil {
		return PendingAsk{}, ErrStorage
	}
	if err = s.permitted(client, r.Project, r.Args); err != nil {
		return PendingAsk{}, err
	}
	control, err := s.idle(db, r.Project, r.Args.Case)
	if err == nil && (r.Binding != s.Config.Binding || r.Control != control) {
		err = ErrDenied
	}
	if err != nil {
		return PendingAsk{}, err
	}
	return r, nil
}

// Approve queues the request that the owner has just compared on this PC.
// Never dispatch it as an MCP tool.
func (s Approvals) Approve(ctx context.Context, code string, reviewed PendingAsk) (QueuedJob, error) {
	var job QueuedJob
	err := s.Queue.Service.DB.changeJournal(ctx, func(db connection, root *os.Root) error {
		r, err := s.pending(db, code)
		if err != nil {
			return err
		}
		if r != reviewed {
			return ErrDenied
		}
		job, err = s.commit(ctx, db, root, code, r, "local-operator")
		return err
	})
	if err != nil {
		return QueuedJob{}, err
	}
	return job, nil
}

// commit uses the request up and queues its job, in the caller's transaction.
func (s Approvals) commit(ctx context.Context, db connection, root *os.Root, code string, r PendingAsk, operator string) (QueuedJob, error) {
	client, q := s.Config.Owner.LocalClient, s.Queue
	if err := drop(db, code); err != nil {
		return QueuedJob{}, err
	}
	in, fp := r.Args.job()
	if _, err := researchReceipt(db, r.Project, in, fp); err != ErrUnavailable {
		return QueuedJob{}, ErrDenied
	}
	job, err := q.enqueue(ctx, db, client, r.Project, in, fp)
	if err != nil {
		return QueuedJob{}, err
	}
	// The case could have been stopped and resumed since it was looked at.
	if _, err = db.one("SELECT 1 FROM job_authority WHERE id=? AND client=? AND control_id=?", job.ID, client, r.Control); err != nil {
		return QueuedJob{}, ErrDenied
	}
	// The Python server knows only the approval of desktop work, and passes by
	// the other.
	action, life := "research.approve_one", approvalLife+time.Duration(s.Config.Profiles[r.Args.Profile].MaxMinutes)*time.Minute
	material, err := s.material(r.Args)
	if err != nil {
		return QueuedJob{}, err
	}
	if err = grantOne(db, client, oneJob{r.Binding, job.ID, r.Project, granted(in.Profile), r.Args.Case, hash(r.Args.Task), material}, life); err != nil {
		return QueuedJob{}, err
	}
	if r.Args.Operation != "" {
		action = "pc.approve_one"
		if err = appendEvent(ctx, db, root, auditEvent{At: journalTime(), Actor: client, Project: r.Project, Action: in.Profile, Target: job.ID, Outcome: "queued"}); err != nil {
			return QueuedJob{}, err
		}
	}
	return job, appendEvent(ctx, db, root, auditEvent{At: journalTime(), Actor: operator, Project: r.Project, Action: action, Target: job.ID, Outcome: "ok"})
}

func hash(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

// material fixes the files that a desktop request names.
func (s Approvals) material(a Ask) (string, error) {
	if a.Operation == "" {
		return "", nil
	}
	plan, err := parsePC(a.Operation, a.Task)
	if err != nil || len(plan.Files) == 0 {
		return "", err
	}
	f, err := casestore.Open(s.Queue.Service.Cases, a.Case)
	if err != nil {
		return "", err
	}
	defer f.Close()
	docs, err := pcMaterial(f, a.Operation, plan.Files)
	return hash(docs), err
}

// desktop describes an approved job for the code that carries it out.
func (s Approvals) desktop(j workerJob) *pcRun {
	pc := &pcRun{ID: j.ID}
	_ = withDB(s.Queue.Service.DB.Path, readOnly, func(db connection) error {
		g, task, err := s.approval(db, j.ID)
		if err == nil {
			pc.Request = pcRequest{Case: g.Case, Operation: g.Operation, Task: task}
			pc.Approval.Material = g.Material
		}
		return err
	})
	return pc
}

// granted names the work of an approval: the operation, or the research profile.
func granted(profile string) string {
	if operation, found := strings.CutPrefix(profile, "pc:"); found {
		return operation
	}
	return "request_research:" + profile
}

func grantOne(db connection, client string, g oneJob, life time.Duration) error {
	var random [24]byte
	rand.Read(random[:])
	family := fmt.Sprintf("one-%x", random)
	if err := db.rows("INSERT INTO pc_authority(id,family) VALUES(?,?)", nil, g.Job, family); err != nil {
		return err
	}
	if err := db.rows("INSERT INTO oauth VALUES('pc_one',?,?,?,CAST(? AS REAL))", nil, family, client, encode(g), stampTime(journalTime()+life.Seconds())); err != nil {
		return err
	}
	_, err := db.one("SELECT 1 FROM pc_authority p JOIN oauth o ON o.proof=p.family WHERE p.id=? AND p.family=? AND o.kind='pc_one' AND o.client=? AND o.data=?", g.Job, family, client, encode(g))
	return err
}

func drop(db connection, code string) error {
	if err := db.rows("DELETE FROM oauth WHERE kind='pc_pending' AND proof=?", nil, code); err != nil {
		return err
	}
	return expectNone(db, "SELECT 1 FROM oauth WHERE kind='pc_pending' AND proof=?", code)
}

// Deny removes a request that the owner did not want.
func (s Approvals) Deny(ctx context.Context, code string, reviewed PendingAsk) error {
	return s.Queue.Service.DB.changeJournal(ctx, func(db connection, root *os.Root) error {
		if err := drop(db, code); err != nil {
			return err
		}
		return appendEvent(ctx, db, root, auditEvent{At: journalTime(), Actor: "local-operator", Project: reviewed.Project, Action: "pc.approve_one", Outcome: "denied"})
	})
}

// authorized reports whether a job still has its own approval.
func (s Approvals) authorized(db connection, id string) error {
	_, _, err := s.approval(db, id)
	return err
}

func (s Approvals) approval(db connection, id string) (oneJob, string, error) {
	raw, err := db.one(`SELECT json_object('client',a.client,'data',o.data,'project',j.project,'case',j.case_id,'profile',j.profile,'task',j.task)
 FROM jobs j JOIN job_authority a ON a.id=j.id JOIN pc_authority p ON p.id=j.id JOIN oauth o ON o.client=a.client AND o.proof=p.family
 WHERE j.id=? AND o.kind='pc_one' AND o.expires>CAST(? AS REAL)`, id, stampTime(journalTime()))
	if err != nil {
		return oneJob{}, "", err
	}
	var j struct{ Client, Data, Project, Case, Profile, Task string }
	var g oneJob
	if json.Unmarshal(raw, &j) != nil || json.Unmarshal([]byte(j.Data), &g) != nil {
		return oneJob{}, "", ErrStorage
	}
	operation, found := strings.CutPrefix(j.Profile, "pc:")
	if g != (oneJob{s.Config.Binding, id, j.Project, granted(j.Profile), j.Case, hash(j.Task), g.Material}) {
		return oneJob{}, "", ErrDenied
	}
	a := Ask{Case: j.Case, Profile: j.Profile, Key: "approved", Task: j.Task}
	if found {
		a.Operation, a.Profile = operation, ""
	}
	return g, j.Task, s.permitted(j.Client, j.Project, a)
}
