package mcp

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ai-org/native/internal/editing"
)

func TestSurvivorFixtureRoot(t *testing.T) {
	mark := func(dir, text string) string {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "synthetic.marker"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const text = "temporary-only"
	temp := mark(filepath.Join(base, "temp"), text)
	outside := mark(filepath.Join(base, "outside"), text)
	t.Setenv("TMP", temp)
	if !fixtureRoot(mark(filepath.Join(temp, "good"), text)) {
		t.Fatal("refused a fixture")
	}
	folder := filepath.Join(temp, "folder")
	if err := os.MkdirAll(filepath.Join(folder, "synthetic.marker"), 0700); err != nil {
		t.Fatal(err)
	}
	for why, dir := range map[string]string{
		"the temporary folder itself": temp, "outside": outside, "missing": filepath.Join(temp, "missing"), "marker is a folder": folder,
		"other text": mark(filepath.Join(temp, "other"), "temporary-0nly"), "longer": mark(filepath.Join(temp, "longer"), text+"\n"),
	} {
		if fixtureRoot(dir) {
			t.Error("accepted", why)
		}
	}
	link := filepath.Join(temp, "link")
	if os.Symlink(outside, link) == nil && fixtureRoot(link) {
		t.Error("accepted a link")
	}
	t.Setenv("TMP", filepath.Join(base, "gone"))
	if fixtureRoot(outside) {
		t.Error("accepted without a temporary folder")
	}
}

// Both folders must be marked, not only one of them.
func TestSurvivorExecuteRoots(t *testing.T) {
	for n := range 2 {
		w, _, _, _ := runFixture(t)
		s := w.Queue.Service
		dir := []string{filepath.Dir(s.DB.Path), filepath.Dir(s.Cases)}[n]
		if err := os.Remove(filepath.Join(dir, "synthetic.marker")); err != nil {
			t.Fatal(err)
		}
		if _, err := w.RunFixture(t.Context(), func(context.Context, string, func() error) error { t.Error("ran"); return nil }); err != ErrStorage {
			t.Error(n, err)
		}
	}
}

// A job that was not claimed as running is never executed.
func TestSurvivorExecuteUnclaimed(t *testing.T) {
	w, _, id, _ := runFixture(t)
	ran := func(context.Context, string, func() error) error { t.Error("ran"); return nil }
	delete(w.Clients, "client")
	if r, err := w.RunFixture(t.Context(), ran); err != nil || r != (WorkerStep{id, "cancelled"}) {
		t.Error(r, err)
	}
	if r, err := w.RunFixture(t.Context(), ran); err == nil || r != (WorkerStep{}) {
		t.Error("empty queue", r, err)
	}
	job, err := w.Queue.Service.DB.GetJob(t.Context(), Principal{"one", "client", []string{"cases:read"}}, "one", id)
	if err != nil || job.Status != "cancelled" || job.Detail == nil || !strings.HasPrefix(*job.Detail, "Authority or stop") {
		t.Error(job, err)
	}
}

func directRun(t *testing.T) (*execution, *editing.Manager, Store) {
	t.Helper()
	w, a, id, m := runFixture(t)
	db := w.Queue.Service.DB
	mutateFixture(t, db, "UPDATE jobs SET status='running'")
	client, control := "client", ""
	return &execution{worker: w, edit: m, job: workerJob{ID: id, Project: "one", Case: a.Case, Profile: a.Profile, Client: &client, Control: &control}}, m, db
}

func TestSurvivorExecuteStart(t *testing.T) {
	r, m, _ := directRun(t)
	ran := func(context.Context, string, func() error) error { t.Error("ran"); return nil }
	token, err := m.Acquire("someone else")
	if err != nil {
		t.Fatal(err)
	}
	if status, detail := r.execute(t.Context(), ran, nil); status != "cancelled" || detail != "Case paused or busy" {
		t.Error("busy", status, detail)
	}
	if st, err := m.Status(token); err != nil || !st.Mine {
		t.Error("took the claim of someone else", err)
	}
	r.job.Case = "case-" + strings.Repeat("0", 32)
	if status, detail := r.execute(t.Context(), ran, nil); status != "failed" || detail != "Case unavailable" {
		t.Error("missing", status, detail)
	}
}

// ready and task look at the claim, the stop generation and the direction.
func TestSurvivorExecuteReady(t *testing.T) {
	r, m, db := directRun(t)
	works := func(why string, want bool) {
		t.Helper()
		if _, err := r.task(t.Context()); (err == nil) != want {
			t.Error("task", why, err)
		}
	}
	other, none := strings.Repeat("0", 31)+"1", ""
	if r.token = "not-mine"; r.ready() {
		t.Error("ready without the claim")
	}
	works("without the claim", false)
	if stopped, err := r.release(); err == nil || stopped {
		t.Error("released the claim of nobody")
	}
	var err error
	if r.token, err = m.Acquire("worker"); err != nil {
		t.Fatal(err)
	}
	if !r.ready() {
		t.Error("not ready")
	}
	works("ready", true)
	r.job.Control = &other
	if r.ready() {
		t.Error("ready for another stop")
	}
	mutateFixture(t, db, "UPDATE job_authority SET control_id='"+other+"'")
	works("another stop", false)

	if _, err = m.RequestPause(); err != nil {
		t.Fatal(err)
	}
	st, err := m.Status(r.token)
	if err != nil || st.RequestID == nil {
		t.Fatal(err)
	}
	id := *st.RequestID
	r.job.Control = &id
	mutateFixture(t, db, "UPDATE job_authority SET control_id='"+id+"'")
	if r.ready() {
		t.Error("ready while stopping")
	}
	works("stopping", false)
	if _, err = m.AcknowledgePause(r.token, id); err != nil {
		t.Fatal(err)
	}
	if r.ready() {
		t.Error("ready while paused")
	}
	works("paused", false)
	if _, err = m.Resume(id, "go on"); err != nil {
		t.Fatal(err)
	}
	works("direction not confirmed", false)
	for _, wrong := range []*string{&none, &other} {
		if r.job.Control = wrong; r.ready() {
			t.Error("ready for", *wrong)
		}
	}
	if st, err = m.Status(r.token); err != nil || !st.Needs {
		t.Error("confirmed for the wrong job", err)
	}
	if r.job.Control = &id; !r.ready() {
		t.Error("not ready after the direction")
	}
	works("confirmed", true)
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = r.task(ended); err != ErrDenied {
		t.Error("task after the end", err)
	}
	if stopped, err := r.release(); err != nil || stopped {
		t.Error("release", stopped, err)
	}
}

func TestSurvivorExecuteTaskChanged(t *testing.T) {
	w, _, id, _ := runFixture(t)
	r, err := w.RunFixture(t.Context(), func(_ context.Context, _ string, check func() error) error {
		mutateFixture(t, w.Queue.Service.DB, "UPDATE jobs SET task='another'")
		if check() == nil {
			t.Error("missed another task")
		}
		return nil
	})
	if err != nil || r != (WorkerStep{id, "stopped"}) {
		t.Error(r, err)
	}
}

// Work that was stopped writes nothing into the case.
func TestSurvivorExecuteNoStatus(t *testing.T) {
	for _, mode := range []string{"revoke", "cancel", "done"} {
		w, a, _, _ := runFixture(t)
		path := filepath.Join(w.Queue.Service.Cases, a.Case, "STATUS.md")
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		if _, err = w.RunFixture(ctx, func(context.Context, string, func() error) error {
			switch mode {
			case "revoke":
				delete(w.Clients, "client")
			case "cancel":
				cancel()
			}
			return nil
		}); err != nil {
			t.Error(mode, err)
		}
		cancel()
		after, err := os.ReadFile(path)
		if err != nil || (string(after) == string(before)) != (mode != "done") {
			t.Error("status", mode, err)
		}
	}
}

func TestSurvivorCleanupOutcome(t *testing.T) {
	bad := ErrOperation
	for n, c := range []struct {
		status          string
		report, stopped bool
		release, write  error
		want            string
	}{
		{"completed", true, false, nil, nil, "completed"}, {"completed", true, true, nil, nil, "completed_cleanup_required"},
		{"completed", true, false, bad, nil, "completed_cleanup_required"}, {"completed", true, false, nil, bad, "completed_cleanup_required"},
		{"completed", false, true, nil, nil, "stopped"}, {"failed", true, true, nil, nil, "stopped"}, {"completed", false, false, bad, nil, "interrupted"},
		{"completed", false, true, bad, nil, "interrupted"}, {"completed", false, false, nil, bad, "completed_cleanup_required"},
		{"failed", false, false, nil, bad, "interrupted"}, {"failed", true, false, nil, nil, "failed"},
	} {
		status, detail := cleanupOutcome(c.status, "as before", c.report, c.stopped, c.release, c.write)
		if status != c.want || (detail == "as before") != (status == c.status) || strings.Contains(detail, "artifact available") != (c.report && status == "completed_cleanup_required") {
			t.Error(n, status, detail)
		}
	}
}

// A damaged row or a case that is in use does not start.
func TestSurvivorWorkerClaim(t *testing.T) {
	for _, change := range []string{"case_id='bad'", "project='a b'", "id='bad'"} {
		w, _, _ := workerFixture(t)
		db := w.Queue.Service.DB
		mutateFixture(t, db, "UPDATE jobs SET "+change)
		if r, err := w.ClaimNext(t.Context()); err != ErrStorage || r != (WorkerStep{}) {
			t.Error(change, r, err)
		}
		mutateFixture(t, db, "UPDATE jobs SET status='seen' WHERE status='queued'")
		if err := withDB(db.Path, readOnly, func(c connection) error { _, err := c.one("SELECT 1 FROM jobs WHERE status='seen'"); return err }); err != nil {
			t.Error("not left waiting", change, err)
		}
	}
	for _, mode := range []string{"in use", "stopped", "damaged"} {
		w, a, id, m := runFixture(t)
		switch mode {
		case "in use":
			if _, err := m.Acquire("someone else"); err != nil {
				t.Fatal(err)
			}
		case "stopped":
			if _, err := m.RequestPause(); err != nil {
				t.Fatal(err)
			}
		case "damaged":
			if err := os.Remove(filepath.Join(w.Queue.Service.Cases, a.Case, "TASK.json")); err != nil {
				t.Fatal(err)
			}
		}
		if r, err := w.ClaimNext(t.Context()); err != nil || r != (WorkerStep{id, "cancelled"}) {
			t.Error(mode, r, err)
		}
	}
	for _, trigger := range []string{"BEFORE INSERT ON audit WHEN NEW.action='job.start'", "BEFORE UPDATE ON jobs WHEN NEW.status='cancelled'"} {
		w, _, _ := workerFixture(t)
		delete(w.Clients, "client")
		mutateFixture(t, w.Queue.Service.DB, "CREATE TRIGGER reject "+trigger+" BEGIN SELECT RAISE(ABORT,'fail'); END;")
		if r, err := w.ClaimNext(t.Context()); err == nil || r != (WorkerStep{}) {
			t.Error(trigger, r, err)
		}
	}
}

func TestSurvivorWorkerClient(t *testing.T) {
	w, a, id := workerFixture(t)
	client, control := "client", ""
	good := workerJob{ID: id, Project: "one", Case: a.Case, Profile: a.Profile, Client: &client, Control: &control}
	if !w.clientAllowed(good) || !w.permitted(connection{}, good) {
		t.Fatal("refused")
	}
	for why, change := range map[string]func(*workerJob){
		"no client": func(j *workerJob) { j.Client = nil }, "no stop": func(j *workerJob) { j.Control = nil },
		"another project": func(j *workerJob) { j.Project = "two" }, "another profile": func(j *workerJob) { j.Profile = "unknown" },
		"desktop work without the owner": func(j *workerJob) { j.Profile = "pc:excel" },
	} {
		j := good
		change(&j)
		if w.clientAllowed(j) || w.permitted(connection{}, j) {
			t.Error("allowed", why)
		}
	}
	// The entry must be of this client, not only under its name.
	w.Clients["client"] = Principal{"one", "other", researcher.Scopes}
	if w.clientAllowed(good) {
		t.Error("allowed the entry of another client")
	}
	w.Clients["client"] = researcher
	w.Queue.Allowed["one"]["probe"] = false
	if w.clientAllowed(good) {
		t.Error("allowed a profile that the project does not have")
	}
}

func TestSurvivorEngineLongReply(t *testing.T) {
	id := strings.Repeat("a", 32)
	text := func(n int) string {
		head, tail := "RESEARCH_BEGIN "+id+"\n\n", "\n\nRELAY: APPROVED "+id
		return head + strings.Repeat("b", n-len(head)-len(tail)) + tail
	}
	if _, _, err := framed(text(100000), id); err != nil {
		t.Error("refused the longest", err)
	}
	if _, _, err := framed(text(100001), id); err == nil {
		t.Error("accepted a longer one")
	}
}

// The approval of the owner does not replace the policy for research.
func TestSurvivorWorkerApproved(t *testing.T) {
	for _, on := range []bool{true, false} {
		f := newApproval(t)
		id := f.approved(Ask{Case: f.ask.Case, Profile: "claude", Key: "study", Task: "調べる"})
		w := f.Worker()
		want := "running"
		if !on {
			w.Clients, want = map[string]Principal{}, "cancelled"
		}
		if r, err := w.ClaimNext(t.Context()); err != nil || r != (WorkerStep{id, want}) {
			t.Error(on, r, err)
		}
	}
}

// Work whose authority changed after the claim ends before it starts, and
// writes nothing into the case.
func TestSurvivorExecuteChangedBefore(t *testing.T) {
	for _, mode := range []string{"stop generation", "record"} {
		r, _, db := directRun(t)
		if mode == "record" {
			mutateFixture(t, db, "UPDATE job_authority SET control_id='other'")
		} else {
			other := "other"
			r.job.Control = &other
		}
		path := filepath.Join(r.worker.Queue.Service.Cases, r.job.Case, "STATUS.md")
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		status, detail := r.execute(t.Context(), func(context.Context, string, func() error) error { t.Error("ran"); return nil }, nil)
		if status != "cancelled" || !strings.HasPrefix(detail, "Authority or stop") {
			t.Error(mode, status, detail)
		}
		if after, err := os.ReadFile(path); err != nil || string(after) != string(before) {
			t.Error("wrote", mode, err)
		}
	}
}

// Nothing is sent once the owner has stopped the work.
func TestSurvivorEngineStopped(t *testing.T) {
	m, calls := fakeModels(func(_ int, _ modelCall, out io.Writer) error { return says(out, "x") })
	b, err := m.research(ResearchProfile{MaxTurn: 1, MaxReviews: 1})(t.Context(), "task", func() error { return ErrDenied })
	if err == nil || b != nil || len(*calls) != 0 {
		t.Error("sent", len(*calls), err)
	}
	e := Engines{Page: func(context.Context, string) (browserSnapshot, error) {
		t.Error("opened a page for a bad task")
		return browserSnapshot{}, nil
	}}
	if b, err := e.report(workerJob{Profile: "pc:browser"}, nil)(t.Context(), "not a plan", func() error { return nil }); err == nil || b != nil {
		t.Error("accepted a bad task")
	}
}
