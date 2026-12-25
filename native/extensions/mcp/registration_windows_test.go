package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestRegistration(t *testing.T) {
	id := strings.Repeat("c", 32)
	query := fmt.Sprintf(`CREATE TABLE requests(project TEXT,result TEXT);
 CREATE TABLE cases(project TEXT,case_id TEXT);
 INSERT INTO requests VALUES('one','{"draft_id":"%s"}'),('one','{"draft_id":"%s"}');`, id, id)
	for _, tc := range []struct{ owner, status string }{
		{"", "pending_local_confirmation"}, {"two", "pending_local_confirmation"}, {"one", "confirmed"},
	} {
		sql := query
		if tc.owner != "" {
			sql += fmt.Sprintf("INSERT INTO cases VALUES('%s','case-%s');", tc.owner, id)
		}
		s := Store{Path: seed(t, sql), Projects: map[string]bool{"one": true, "two": true}}
		p := Principal{"one", "client", []string{"cases:read"}}
		got, e := s.GetRegistration(context.Background(), p, "one", id)
		if e != nil || got.DraftID != id || got.Status != tc.status {
			t.Fatal("result")
		}
		b, _ := json.Marshal(got)
		if tc.owner == "one" {
			if got.CaseID != "case-"+id {
				t.Fatal("case id")
			}
		} else if strings.Contains(string(b), "case_id") {
			t.Fatal("unexpected binding")
		}
		p.Subject = "two"
		if r, e := s.GetRegistration(context.Background(), p, "two", id); e != ErrUnavailable || r != (Registration{}) {
			t.Fatal("foreign draft")
		}
	}
}
