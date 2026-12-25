package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestInvalidWireLookup(t *testing.T) {
	s := testJournal(t, "")
	p := Principal{"one", "client", []string{"cases:read"}}
	ctx := context.Background()
	for _, raw := range []string{
		"", "null", "[]", "{}", `{"project_id":"one"}`,
		`{"project_id":"one","job_id":null}`, `{"project_id":"one","job_id":42}`,
		`{"project_id":"one","job_id":"a","job_id":"b"}`,
		`{"project_id":"one","job_id":"a","scopes":[]}`,
		`{"project_id":"one","job_id":"a"}{}`,
		`{"project_id":"one","draft_id":"a"}`, strings.Repeat(" ", 4097),
	} {
		if b, e := s.CallRead(ctx, p, "get_job", []byte(raw)); e != ErrArguments || b != nil {
			t.Fatal("invalid input accepted")
		}
	}
	if b, e := s.CallRead(ctx, p, "unknown", nil); e != ErrArguments || b != nil {
		t.Fatal(e)
	}
	if a, e := s.VerifyAudit(ctx); e != nil || a.Events != 0 {
		t.Fatal(a, e)
	}
}
func TestReadService(t *testing.T) {
	s := testJournal(t, "")
	ctx := context.Background()
	p := Principal{"one", "client", []string{"cases:read"}}
	raw := []byte(`{"project_id":"one","draft_id":"00000000000000000000000000000000"}`)
	if b, e := s.CallRead(ctx, p, "get_registration", raw); e != nil || !strings.Contains(string(b), "pending_local_confirmation") {
		t.Fatal(e)
	}
	if b, e := s.CallRead(ctx, Principal{}, "get_registration", raw); e != ErrDenied || b != nil {
		t.Fatal(e)
	}
	if b, e := s.CallRead(ctx, p, "get_registration", []byte(`{"project_id":"one","draft_id":"private-value"}`)); e != ErrOperation || b != nil {
		t.Fatal(e)
	}
	if a, e := s.VerifyAudit(ctx); e != nil || a.Events != 5 {
		t.Fatal(a, e)
	}
	blocked := testJournal(t, "CREATE TRIGGER suppress BEFORE INSERT ON audit WHEN NEW.outcome='ok' BEGIN SELECT RAISE(IGNORE); END;")
	if b, e := blocked.CallRead(ctx, p, "get_registration", raw); e != ErrOperation || b != nil {
		t.Fatal("response despite failed journal")
	}
}

func TestLegacyReadService(t *testing.T) {
	dir := os.Getenv("AI_ORG_LOOKUP_FIXTURE")
	if dir == "" {
		t.Skip("requires synthetic service cases")
	}
	marker, e := os.ReadFile(filepath.Join(dir, "synthetic.marker"))
	if e != nil || string(marker) != "temporary-only" {
		t.Fatal("fixture")
	}
	var cases []struct {
		Action  string
		Args    json.RawMessage
		Allowed bool
		Share   bool
		Result  any
		Error   string
	}
	data, e := os.ReadFile(filepath.Join(dir, "checks.json"))
	if e != nil || json.Unmarshal(data, &cases) != nil || len(cases) == 0 {
		t.Fatal("cases")
	}
	s := Store{Path: filepath.Join(dir, "state.sqlite3"), Projects: map[string]bool{"one": true, "two": true}}
	for i, c := range cases {
		p := Principal{"one", "client", nil}
		if c.Allowed {
			p.Scopes = []string{"cases:read"}
		}
		if c.Action == "list_artifacts" || c.Action == "get_artifact" {
			p.Scopes = []string{"cases:read"}
			if c.Allowed {
				p.Scopes = []string{"artifacts:read"}
			}
		}
		svc := CaseService{s, filepath.Join(dir, "cases"), map[string]bool{"one": c.Share}}
		b, e := svc.CallRead(context.Background(), p, c.Action, c.Args)
		if c.Error != "" {
			if e == nil || e.Error() != c.Error || b != nil {
				t.Fatalf("error mismatch %d", i)
			}
			continue
		}
		var got any
		if e != nil || json.Unmarshal(b, &got) != nil || !reflect.DeepEqual(got, c.Result) {
			t.Fatalf("result mismatch %d", i)
		}
	}
	t.Logf("%d lookup cases matched", len(cases))
}
