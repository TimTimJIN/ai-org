package mcp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestConfirmCrash(t *testing.T) {
	ctx := context.Background()
	p := Principal{"one", "client", []string{"cases:write"}}
	a := RegisterInput{"trial", "recovery", "", "unique"}
	want, _ := a.receipt("one")
	if dir := os.Getenv("AI_ORG_CONFIRM_CRASH_TEST"); dir != "" {
		if b, e := os.ReadFile(filepath.Join(dir, "synthetic.marker")); e != nil || string(b) != "crash-only" {
			t.Fatal("fixture")
		}
		svc := CaseService{DB: Store{Path: filepath.Join(dir, "state.sqlite3"), Projects: map[string]bool{"one": true}}, Cases: filepath.Join(dir, "cases")}
		e := svc.DB.changeJournal(ctx, func(db connection, _ *os.Root) error {
			if _, e := svc.confirmOnce(db, "one", "client", want.ID); e != nil {
				return e
			}
			os.Exit(77)
			return nil
		})
		t.Fatal(e)
	}
	svc := registrationService(t, "")
	dir := filepath.Dir(svc.DB.Path)
	svc.Cases = filepath.Join(dir, "cases")
	if e := os.Mkdir(svc.Cases, 0700); e != nil {
		t.Fatal(e)
	}
	if r, e := svc.Register(ctx, p, "one", a); e != nil || r != want {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dir, "synthetic.marker"), []byte("crash-only"), 0600); e != nil {
		t.Fatal(e)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestConfirmCrash$")
	cmd.Env = append(os.Environ(), "AI_ORG_CONFIRM_CRASH_TEST="+dir)
	if e := cmd.Run(); e == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 77 {
		t.Fatal(e)
	}
	path := filepath.Join(svc.Cases, "case-"+want.ID, "TASK.json")
	before, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	reader := Principal{"one", "client", []string{"cases:read"}}
	if r, e := svc.DB.GetRegistration(ctx, reader, "one", want.ID); e != nil || r.Status != "pending_local_confirmation" {
		t.Fatal("rollback", e)
	}
	report, e := svc.DB.CheckBindings(ctx)
	if e != nil || len(report.Issues) != 1 || report.Issues[0] != (BindingIssue{"one", want.ID, "published_unbound"}) {
		t.Fatal("lost publication", report, e)
	}
	done := make(chan bool, 8)
	for range 8 {
		go func() {
			r, e := svc.Confirm(ctx, p, "one", want.ID)
			done <- e == nil && r == (Registration{want.ID, "case-" + want.ID, "confirmed"})
		}()
	}
	for range 8 {
		if !<-done {
			t.Error("retry")
		}
	}
	if after, e := os.Stat(path); e != nil || !os.SameFile(before, after) {
		t.Fatal("replaced")
	}
	if h, e := svc.DB.VerifyAudit(ctx); e != nil || h.Events != 18 {
		t.Fatal(h, e)
	}
}
func TestConfirmReject(t *testing.T) {
	ctx := context.Background()
	s := registrationService(t, "")
	s.DB.Projects["two"] = true
	if e := os.Mkdir(s.Cases, 0700); e != nil {
		t.Fatal(e)
	}
	p := Principal{"one", "client", []string{"cases:write"}}
	r, e := s.Register(ctx, p, "one", RegisterInput{"title", "objective", "", "key"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Confirm(ctx, Principal{"one", "client", []string{"cases:read"}}, "one", r.ID); e != ErrDenied {
		t.Fatal(e)
	}
	if _, e = s.Confirm(ctx, Principal{"two", "client", p.Scopes}, "two", r.ID); e == nil {
		t.Fatal("other project")
	}
	if _, e = s.Confirm(ctx, p, "one", "../"); e == nil {
		t.Fatal("invalid")
	}
	if e = s.DB.changeJournal(ctx, func(db connection, _ *os.Root) error {
		return db.rows("INSERT INTO cases(project,case_id) VALUES('two',?)", nil, "case-"+r.ID)
	}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Confirm(ctx, p, "one", r.ID); e == nil {
		t.Fatal("foreign owner")
	}
	if entries, e := os.ReadDir(s.Cases); e != nil || len(entries) != 0 {
		t.Fatal("published")
	}
}

func TestLegacyConfirm(t *testing.T) {
	root := os.Getenv("AI_ORG_CONFIRM_FIXTURE")
	if root == "" {
		t.Skip("generated fixture only")
	}
	b, e := os.ReadFile(filepath.Join(root, "synthetic.marker"))
	if e != nil || string(b) != "temporary-only" {
		t.Fatal("marker")
	}
	s := CaseService{DB: Store{Path: filepath.Join(root, "state.sqlite3"), Projects: map[string]bool{"one": true}}, Cases: filepath.Join(root, "cases")}
	var row struct {
		Input    RegisterInput
		Expected Receipt
	}
	b, e = os.ReadFile(filepath.Join(root, "register.json"))
	if e != nil || json.Unmarshal(b, &row) != nil {
		t.Fatal("input")
	}
	p := Principal{"one", "client", []string{"cases:write"}}
	ctx := context.Background()
	for _, key := range []string{"retry-a", "retry-b"} {
		row.Input.Key = key
		want, _ := row.Input.receipt("one")
		r, e := s.Confirm(ctx, p, "one", want.ID)
		if e != nil || r != (Registration{want.ID, "case-" + want.ID, "confirmed"}) {
			t.Fatal("confirm", e)
		}
	}
	mixedConfirm(t, s, p, row.Input, root)
}

func mixedConfirm(t *testing.T, s CaseService, p Principal, a RegisterInput, root string) {
	if e := os.WriteFile(filepath.Join(root, "ready"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	until := time.Now().Add(20 * time.Second)
	for {
		if _, e := os.Stat(filepath.Join(root, "start")); e == nil {
			break
		}
		if time.Now().After(until) {
			t.Fatal("barrier")
		}
		time.Sleep(5 * time.Millisecond)
	}
	ctx := context.Background()
	a.Key = "mixed"
	want, _ := a.receipt("one")
	for range 8 {
		if r, e := s.Register(ctx, p, "one", a); e != nil || r != want {
			t.Fatal("mixed registration", e)
		}
		if r, e := s.Confirm(ctx, p, "one", want.ID); e != nil || r.CaseID != "case-"+want.ID {
			t.Fatal("mixed confirmation", e)
		}
	}
}
func TestConfirmNoSilentBind(t *testing.T) {
	ctx := context.Background()
	s := registrationService(t, "CREATE TRIGGER skip BEFORE INSERT ON cases BEGIN SELECT RAISE(IGNORE); END;")
	if e := os.Mkdir(s.Cases, 0700); e != nil {
		t.Fatal(e)
	}
	p := Principal{"one", "client", []string{"cases:write"}}
	r, e := s.Register(ctx, p, "one", RegisterInput{"title", "objective", "", "key"})
	if e != nil {
		t.Fatal(e)
	}
	if got, e := s.Confirm(ctx, p, "one", r.ID); e != ErrOperation || got != (Registration{}) {
		t.Fatal("suppressed binding", e)
	}
	if e = s.DB.changeJournal(ctx, func(db connection, _ *os.Root) error { return db.rows("DROP TRIGGER skip", nil) }); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(s.Cases, "case-"+r.ID, "TASK.json")
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	var task map[string]any
	if json.Unmarshal(b, &task) != nil {
		t.Fatal("task")
	}
	task["objective"] = "different"
	b, _ = json.Marshal(task)
	if e = os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Confirm(ctx, p, "one", r.ID); e != ErrOperation {
		t.Fatal("mismatched task")
	}
	reader := Principal{"one", "client", []string{"cases:read"}}
	if got, e := s.DB.GetRegistration(ctx, reader, "one", r.ID); e != nil || got.Status != "pending_local_confirmation" {
		t.Fatal("bound", e)
	}
}
