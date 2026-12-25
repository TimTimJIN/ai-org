package mcp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestBindingLostResponse(t *testing.T) {
	ctx := context.Background()
	p := Principal{"one", "client", []string{"cases:write"}}
	a := RegisterInput{"sample", "lost reply", "", "key"}
	want, _ := a.receipt("one")
	if dir := os.Getenv("AI_ORG_LOST_REPLY_TEST"); dir != "" {
		if b, e := os.ReadFile(filepath.Join(dir, "synthetic.marker")); e != nil || string(b) != "crash-only" {
			t.Fatal("marker")
		}
		svc := CaseService{DB: Store{Path: filepath.Join(dir, "state.sqlite3"), Projects: map[string]bool{"one": true}}, Cases: filepath.Join(dir, "cases")}
		switch os.Getenv("AI_ORG_LOST_REPLY_STEP") {
		case "register":
			if r, e := svc.Register(ctx, p, "one", a); e != nil || r != want {
				t.Fatal(e)
			}
		case "confirm":
			if r, e := svc.Confirm(ctx, p, "one", want.ID); e != nil || r.Status != "confirmed" {
				t.Fatal(e)
			}
		default:
			t.Fatal("step")
		}
		// Drop the process after commit without delivering a response to its caller.
		os.Exit(76)
	}
	svc := registrationService(t, "")
	dir := filepath.Dir(svc.DB.Path)
	svc.Cases = filepath.Join(dir, "cases")
	if e := os.Mkdir(svc.Cases, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dir, "synthetic.marker"), []byte("crash-only"), 0600); e != nil {
		t.Fatal(e)
	}
	for i, step := range []string{"register", "confirm"} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestBindingLostResponse$")
		cmd.Env = append(os.Environ(), "AI_ORG_LOST_REPLY_TEST="+dir, "AI_ORG_LOST_REPLY_STEP="+step)
		if e := cmd.Run(); e == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 76 {
			t.Fatal(e)
		}
		report, e := svc.DB.CheckBindings(ctx)
		if e != nil || len(report.Issues) != 0 || report.Pending != 1-i || report.Bound != i {
			t.Fatal(report, e)
		}
		path := filepath.Join(dir, "inbox", want.ID+".json")
		if i == 1 {
			path = filepath.Join(svc.Cases, "case-"+want.ID, "TASK.json")
		}
		before, e := os.Stat(path)
		if e != nil {
			t.Fatal(e)
		}
		if r, e := svc.Register(ctx, p, "one", a); e != nil || r != want {
			t.Fatal("receipt", e)
		}
		if i == 1 {
			if r, e := svc.Confirm(ctx, p, "one", want.ID); e != nil || r != (Registration{want.ID, "case-" + want.ID, "confirmed"}) {
				t.Fatal("confirmation", e)
			}
		}
		if after, e := os.Stat(path); e != nil || !os.SameFile(before, after) {
			t.Fatal("replaced")
		}
	}
	if h, e := svc.DB.VerifyAudit(ctx); e != nil || h.Events != 10 {
		t.Fatal(h, e)
	}
}
func TestBindingAmbiguity(t *testing.T) {
	s := registrationService(t, "INSERT INTO requests VALUES('one','a','x',json_object('draft_id',printf('%032d',0))),('two','b','x',json_object('draft_id',printf('%032d',0)));")
	report, e := s.DB.CheckBindings(context.Background())
	if e != nil || len(report.Issues) != 2 {
		t.Fatal(report, e)
	}
	for _, issue := range report.Issues {
		if issue.State != "review" {
			t.Fatal(issue)
		}
	}
}
func TestBindingForeignClaim(t *testing.T) {
	ctx := context.Background()
	s := registrationService(t, "")
	if e := os.Mkdir(s.Cases, 0700); e != nil {
		t.Fatal(e)
	}
	p := Principal{"one", "client", []string{"cases:write"}}
	r, e := s.Register(ctx, p, "one", RegisterInput{"title", "objective", "", "key"})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.DB.changeJournal(ctx, func(db connection, _ *os.Root) error {
		return db.rows("INSERT INTO requests SELECT 'two',key,fingerprint,result FROM requests", nil)
	}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Confirm(ctx, p, "one", r.ID); e == nil {
		t.Fatal("ambiguous registration")
	}
	if files, e := os.ReadDir(s.Cases); e != nil || len(files) != 0 {
		t.Fatal("published")
	}
}
func TestBindingInvalid(t *testing.T) {
	s := registrationService(t, "INSERT INTO requests VALUES('one','a','x',json_object('draft_id','../'));")
	if report, e := s.DB.CheckBindings(context.Background()); e == nil || report.Issues != nil {
		t.Fatal("invalid ID")
	}
}
