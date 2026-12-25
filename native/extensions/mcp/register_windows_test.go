package mcp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func registrationService(t *testing.T, extra string) CaseService {
	return CaseService{DB: testJournal(t, "DROP TABLE requests;CREATE TABLE requests(project TEXT,key TEXT,fingerprint TEXT,result TEXT,PRIMARY KEY(project,key));"+extra), Cases: filepath.Join(t.TempDir(), "cases")}
}
func TestRegisterRetry(t *testing.T) {
	s := registrationService(t, "CREATE TRIGGER fail BEFORE INSERT ON requests BEGIN SELECT RAISE(ABORT,'fail'); END;")
	ctx := context.Background()
	p := Principal{"one", "client", []string{"cases:write"}}
	a := RegisterInput{" 受付😀 ", "試験", "", "key"}
	want, _ := a.receipt("one")
	if r, e := s.Register(ctx, p, "one", a); e != ErrOperation || r != (Receipt{}) {
		t.Fatal(e)
	}
	path := filepath.Join(filepath.Dir(s.Cases), "inbox", want.ID+".json")
	before, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.DB.changeJournal(ctx, func(db connection, _ *os.Root) error {
		pair, e := db.one("SELECT group_concat(outcome) FROM (SELECT outcome FROM audit ORDER BY seq)")
		if e != nil || string(pair) != "attempt,failed" {
			return ErrAudit
		}
		return db.rows("DROP TRIGGER fail", nil)
	}); e != nil {
		t.Fatal(e)
	}
	done := make(chan bool, 8)
	for range 8 {
		go func() { r, e := s.Register(ctx, p, "one", a); done <- e == nil && r == want }()
	}
	for range 8 {
		if !<-done {
			t.Error("retry")
		}
	}
	after, e := os.Stat(path)
	if e != nil || !os.SameFile(before, after) {
		t.Fatal("rewritten")
	}
	if _, e = os.Stat(s.Cases); !os.IsNotExist(e) {
		t.Fatal("unexpected confirmation")
	}
	a.Title = "other"
	if _, e = s.Register(ctx, p, "one", a); e != ErrOperation {
		t.Fatal("conflict")
	}
	if h, e := s.DB.VerifyAudit(ctx); e != nil || h.Events != 20 {
		t.Fatal(h, e)
	}
}
func TestRegisterBoundary(t *testing.T) {
	s := registrationService(t, "")
	ctx := context.Background()
	p := Principal{"one", "client", []string{"cases:read"}}
	a := RegisterInput{"title", "trial", "", "key"}
	if _, e := s.Register(ctx, p, "one", a); e != ErrDenied {
		t.Fatal(e)
	}
	p.Scopes = []string{"cases:write"}
	if _, e := s.Register(ctx, p, "two", a); e != ErrDenied {
		t.Fatal(e)
	}
	limited := registrationService(t, "WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<1000) INSERT INTO requests SELECT 'one',i,'x',json_object('draft_id',i) FROM n;")
	if _, e := limited.Register(ctx, p, "one", a); e != ErrOperation {
		t.Fatal(e)
	}
	dir := filepath.Join(filepath.Dir(s.Cases), "inbox")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	r, _ := a.receipt("one")
	path := filepath.Join(dir, r.ID+".json")
	other := `{"title":"other","objective":"trial","acceptance":""}`
	if e := os.WriteFile(path, []byte(other), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Register(ctx, p, "one", a); e != ErrOperation {
		t.Fatal(e)
	}
	if b, e := os.ReadFile(path); e != nil || string(b) != other {
		t.Fatal("collision")
	}
}
func TestLegacyRegister(t *testing.T) {
	root := os.Getenv("AI_ORG_REGISTER_FIXTURE")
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
	if r, e := s.Register(context.Background(), p, "one", row.Input); e != nil || r != row.Expected {
		t.Fatal("legacy replay", e)
	}
	row.Input.Key = "retry-b"
	r, e := s.Register(context.Background(), p, "one", row.Input)
	if e != nil || r.ID == row.Expected.ID {
		t.Fatal("native", e)
	}
	b, _ = json.Marshal(r)
	if e = os.WriteFile(filepath.Join(root, "receipt.json"), b, 0600); e != nil {
		t.Fatal(e)
	}
}
func TestRegisterCrash(t *testing.T) {
	ctx := context.Background()
	a := RegisterInput{"trial", "recovery", "", "unique"}
	p := Principal{"one", "client", []string{"cases:write"}}
	if dir := os.Getenv("AI_ORG_REGISTER_CRASH_TEST"); dir != "" {
		if b, e := os.ReadFile(filepath.Join(dir, "synthetic.marker")); e != nil || string(b) != "crash-only" {
			t.Fatal("fixture")
		}
		svc := CaseService{DB: Store{Path: filepath.Join(dir, "state.sqlite3"), Projects: map[string]bool{"one": true}}, Cases: filepath.Join(dir, "cases")}
		e := svc.DB.changeJournal(ctx, func(db connection, _ *os.Root) error {
			if _, e := svc.registerOnce(db, "one", a); e != nil {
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
	if e := os.WriteFile(filepath.Join(dir, "synthetic.marker"), []byte("crash-only"), 0600); e != nil {
		t.Fatal(e)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestRegisterCrash$")
	cmd.Env = append(os.Environ(), "AI_ORG_REGISTER_CRASH_TEST="+dir)
	if e := cmd.Run(); e == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 77 {
		t.Fatal(e)
	}
	expected, _ := a.receipt("one")
	path := filepath.Join(dir, "inbox", expected.ID+".json")
	before, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = svc.DB.changeJournal(ctx, func(db connection, _ *os.Root) error {
		count, e := db.one("SELECT CAST(count(*) AS TEXT) FROM requests")
		if e != nil || string(count) != "0" {
			return ErrStorage
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	if r, e := svc.Register(ctx, p, "one", a); e != nil || r != expected {
		t.Fatal("retry", e)
	}
	if after, e := os.Stat(path); e != nil || !os.SameFile(before, after) {
		t.Fatal("replaced")
	}
}
