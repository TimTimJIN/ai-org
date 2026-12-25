package mcp

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var controller = Principal{"one", "client", []string{"cases:control"}}

func controlFixture(t *testing.T) (CaseService, string, *editing.Manager) {
	s := registrationService(t, `CREATE TABLE remote_pauses(case_id TEXT PRIMARY KEY,project TEXT,request_id TEXT);
 CREATE TABLE jobs(project TEXT,case_id TEXT,status TEXT,detail TEXT,updated REAL);`)
	if e := os.Mkdir(s.Cases, 0700); e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	p := Principal{"one", "client", []string{"cases:write"}}
	draft, e := s.Register(ctx, p, "one", RegisterInput{"title", "objective", "", "key"})
	if e != nil {
		t.Fatal(e)
	}
	r, e := s.Confirm(ctx, p, "one", draft.ID)
	if e != nil {
		t.Fatal(e)
	}
	f, e := casestore.Open(s.Cases, r.CaseID)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { f.Close() })
	return s, r.CaseID, editing.New(f)
}
func TestControlOwner(t *testing.T) {
	s, id, m := controlFixture(t)
	ctx := context.Background()
	token, e := m.Acquire("Codex synthetic")
	if e != nil {
		t.Fatal(e)
	}
	if e = s.DB.changeJournal(ctx, func(db connection, _ *os.Root) error {
		return db.rows("INSERT INTO jobs(project,case_id,status) VALUES('one',?1,'queued'),('two',?1,'queued'),('one',?1,'running')", nil, id)
	}); e != nil {
		t.Fatal(e)
	}
	a, e := s.Pause(ctx, controller, "one", id)
	if e != nil || a.Phase != "pending" {
		t.Fatal(a, e)
	}
	if _, e = s.Resume(ctx, controller, "one", id, a.RequestID, "test"); e == nil {
		t.Fatal("unacknowledged")
	}
	if _, e = m.AcknowledgePause(token, a.RequestID); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{"", " \t", strings.Repeat("試", 2001), string([]byte{0xff})} {
		if _, e = s.Resume(ctx, controller, "one", id, a.RequestID, bad); e == nil {
			t.Fatal("invalid direction")
		}
	}
	if _, e = s.Resume(ctx, controller, "one", id, strings.Repeat("0", 32), "test"); e == nil {
		t.Fatal("wrong request")
	}
	if _, e = s.Resume(ctx, controller, "one", id, a.RequestID, strings.Repeat("試", 2000)); e != nil {
		t.Fatal(e)
	}
	st, e := m.Status(token)
	if e != nil || !st.Needs || !strings.Contains(st.Direction, "[MCP project=one:") {
		t.Fatal("confirmation")
	}
	if e = withDB(s.DB.Path, readOnly, func(db connection) error {
		b, e := db.one("SELECT group_concat(status) FROM (SELECT status FROM jobs ORDER BY rowid)")
		if e != nil || string(b) != "cancelled,queued,running" {
			return ErrStorage
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

func TestControlLocalStop(t *testing.T) {
	s, id, m := controlFixture(t)
	ctx := context.Background()
	for _, scope := range []string{"cases:read", "cases:write"} {
		if _, e := s.Pause(ctx, Principal{"one", "client", []string{scope}}, "one", id); e != ErrDenied {
			t.Fatal("wrong scope")
		}
	}
	s.DB.Projects["two"] = true
	if _, e := s.Pause(ctx, Principal{"two", "client", controller.Scopes}, "two", id); e == nil {
		t.Fatal("other project")
	}
	v, e := readControl(m.RequestPause())
	if e != nil {
		t.Fatal(e)
	}
	a, e := s.Pause(ctx, controller, "one", id)
	if e != nil || a.RequestID != v.RequestID {
		t.Fatal("changed local request", e)
	}
	if _, e = s.Resume(ctx, controller, "one", id, v.RequestID, "test"); e == nil {
		t.Fatal("local pause resumed")
	}
	if st, e := m.Status(""); e != nil || st.State != "paused" {
		t.Fatal(e)
	}
}
func TestControlRace(t *testing.T) {
	s, id, _ := controlFixture(t)
	ctx := context.Background()
	done := make(chan ControlResult, 8)
	for range 8 {
		go func() { r, _ := s.Pause(ctx, controller, "one", id); done <- r }()
	}
	a := <-done
	if a.State != "paused" {
		t.Error("pause")
	}
	for range 7 {
		if r := <-done; r != a {
			t.Error("changed request")
		}
	}
	for range 8 {
		go func() { r, _ := s.Resume(ctx, controller, "one", id, a.RequestID, "test"); done <- r }()
	}
	n := 0
	for range 8 {
		if (<-done).State == "active" {
			n++
		}
	}
	if n != 1 {
		t.Fatal("resumes", n)
	}
	if h, e := s.DB.VerifyAudit(ctx); e != nil || h.Events != 36 {
		t.Fatal(h, e)
	}
}

func TestLegacyControl(t *testing.T) {
	root := os.Getenv("AI_ORG_CONTROL_FIXTURE")
	if root == "" {
		t.Skip("generated fixture only")
	}
	b, e := os.ReadFile(filepath.Join(root, "synthetic.marker"))
	if e != nil || string(b) != "temporary-only" {
		t.Fatal("marker")
	}
	s := CaseService{DB: Store{Path: filepath.Join(root, "state.sqlite3"), Projects: map[string]bool{"one": true}}, Cases: filepath.Join(root, "cases")}
	b, e = os.ReadFile(filepath.Join(root, "pause.json"))
	var old ControlResult
	if e != nil || json.Unmarshal(b, &old) != nil {
		t.Fatal("input")
	}
	ctx := context.Background()
	if r, e := s.Pause(ctx, controller, "one", fixtureCase); e != nil || r != old {
		t.Fatal("repeat", e)
	}
	r, e := s.Resume(ctx, controller, "one", fixtureCase, old.RequestID, "追記😀")
	if e != nil {
		t.Fatal("resume", e)
	}
	a, e := s.Pause(ctx, controller, "one", fixtureCase)
	if e != nil || a.RequestID == old.RequestID {
		t.Fatal("new pause", e)
	}
	b, _ = json.Marshal([]ControlResult{r, a})
	if e = os.WriteFile(filepath.Join(root, "control.json"), b, 0600); e != nil {
		t.Fatal(e)
	}
}
func TestControlRollback(t *testing.T) {
	s, id, m := controlFixture(t)
	ctx := context.Background()
	execSQL := func(stmt string) {
		t.Helper()
		if e := s.DB.changeJournal(ctx, func(db connection, _ *os.Root) error { return db.rows(stmt, nil) }); e != nil {
			t.Fatal(e)
		}
	}
	execSQL("CREATE TRIGGER reject BEFORE INSERT ON audit WHEN NEW.outcome='ok' AND NEW.action='resume_case' BEGIN SELECT RAISE(ABORT,'reject'); END;")
	a, e := s.Pause(ctx, controller, "one", id)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Resume(ctx, controller, "one", id, a.RequestID, "trial"); e == nil {
		t.Fatal("audit")
	}
	if st, e := m.Status(""); e != nil || st.State != "paused" {
		t.Fatal("unexpected resume")
	}
	execSQL("DROP TRIGGER reject")
	if _, e = s.Resume(ctx, controller, "one", id, a.RequestID, "trial"); e != nil {
		t.Fatal(e)
	}
	execSQL("CREATE TRIGGER reject BEFORE INSERT ON remote_pauses BEGIN SELECT RAISE(ABORT,'reject'); END;")
	if _, e = s.Pause(ctx, controller, "one", id); e == nil {
		t.Fatal("grant")
	}
	st, e := m.Status("")
	if e != nil || st.State != "paused" || st.RequestID == nil {
		t.Fatal("lost pause")
	}
	execSQL("DROP TRIGGER reject")
	if _, e = s.Pause(ctx, controller, "one", id); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Resume(ctx, controller, "one", id, *st.RequestID, "test"); e == nil {
		t.Fatal("adopted pause")
	}
	if _, e = m.Resume(*st.RequestID, "local recovery"); e != nil {
		t.Fatal(e)
	}
	if after, e := m.Status(""); e != nil || after.State != "active" || after.Direction != "local recovery" {
		t.Fatal("local recovery")
	}
}
func TestControlOldResumeVersusNewStop(t *testing.T) {
	s, id, m := controlFixture(t)
	ctx := context.Background()
	old, e := s.Pause(ctx, controller, "one", id)
	if e != nil {
		t.Fatal(e)
	}
	// Local recovery leaves a stale DB record. Neither ordering may reuse it.
	if _, e = m.Resume(old.RequestID, "local recovery"); e != nil {
		t.Fatal(e)
	}
	start := make(chan struct{})
	resumed := make(chan error, 1)
	go func() {
		<-start
		_, err := s.Resume(ctx, controller, "one", id, old.RequestID, "obsolete")
		resumed <- err
	}()
	close(start)
	next, e := s.Pause(ctx, controller, "one", id)
	if err := <-resumed; err == nil {
		t.Fatal("stale resume")
	}
	if e != nil || next.RequestID == old.RequestID {
		t.Fatal(e)
	}
	if st, e := m.Status(""); e != nil || st.State != "paused" || st.RequestID == nil || *st.RequestID != next.RequestID {
		t.Fatal("new pause lost")
	}
}
