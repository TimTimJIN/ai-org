package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDeniedBeforeOpen(t *testing.T) {
	id := strings.Repeat("1", 32)
	store := Store{Path: filepath.Join(t.TempDir(), "state.sqlite3"), Projects: map[string]bool{"one": true}}
	principal := Principal{"one", "fixture", []string{"cases:read"}}
	for _, tc := range []struct {
		p            Principal
		project, job string
	}{
		{Principal{}, "one", id},
		{Principal{"one", "", principal.Scopes}, "one", id},
		{Principal{"two", "fixture", principal.Scopes}, "one", id},
		{Principal{"two", "fixture", principal.Scopes}, "two", id},
		{Principal{"one", "fixture", []string{"artifacts:read"}}, "one", id},
		{principal, "one", "invalid"},
	} {
		j, e := store.GetJob(context.Background(), tc.p, tc.project, tc.job)
		if e != ErrUnavailable || j != (Job{}) {
			t.Fatal("unexpected denial")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := store.GetJob(ctx, principal, "one", id); e != context.Canceled {
		t.Fatal("cancellation")
	}
	if _, e := store.GetJob(context.Background(), principal, "one", id); e != ErrStorage {
		t.Fatal("missing database")
	}
	if _, e := os.Stat(store.Path); !os.IsNotExist(e) {
		t.Fatal("created database")
	}
	if e := os.WriteFile(store.Path, []byte("corrupt"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := store.GetJob(context.Background(), principal, "one", id); e != ErrStorage {
		t.Fatal("corrupt database")
	}
}
func TestLegacyJob(t *testing.T) {
	path := os.Getenv("AI_ORG_JOB_FIXTURE")
	if path == "" {
		t.Skip("isolated Python fixture only")
	}
	s := Store{Path: path, Projects: map[string]bool{"one": true, "two": true}}
	for i, project := range []string{"one", "two"} {
		p := Principal{project, "client", []string{"cases:read"}}
		id := strings.Repeat(string(rune('1'+i)), 32)
		at := time.Now()
		j, e := s.GetJob(context.Background(), p, project, id)
		mode := os.Getenv("AI_ORG_FIXTURE_MODE")
		if mode == "locked" {
			elapsed := time.Since(at)
			if e != ErrStorage || j != (Job{}) || elapsed < time.Second || elapsed > 8*time.Second {
				t.Fatalf("locked mismatch %v %v", e, elapsed)
			}
			t.Logf("exclusive lock: denied after %v", elapsed)
			return
		}
		if mode == "wal" {
			if j.Detail != nil {
				t.Fatal("stale view")
			}
		} else if j.Detail == nil || *j.Detail != "日本語😀" {
			t.Fatal("bad detail")
		}
		if e != nil || j.ID != id || j.Case != "case-"+id || j.Status != "done" || j.Profile != "fixture" || j.Created != 1700000000.25 || j.Updated != 1700000001.5 {
			t.Fatalf("fixture mismatch %v", e)
		}
		b, e := json.Marshal(j)
		if e != nil || strings.Contains(string(b), "NOT_IN_RESPONSE") {
			t.Fatal("unexpected field")
		}
		other := strings.Repeat(string(rune('2'-i)), 32)
		if _, e := s.GetJob(context.Background(), p, project, other); e != ErrUnavailable {
			t.Fatal("cross-project")
		}
		entry, err := s.GetRegistration(context.Background(), p, project, id)
		if err != nil || entry.DraftID != id {
			t.Fatal("registration lookup")
		}
		if i == 0 && (entry.Status != "confirmed" || entry.CaseID != "case-"+id) {
			t.Fatal("missing binding")
		}
		if i == 1 && (entry.Status != "pending_local_confirmation" || entry.CaseID != "") {
			t.Fatal("unexpected binding")
		}
		if _, err = s.GetRegistration(context.Background(), p, project, other); err != ErrUnavailable {
			t.Fatal("foreign registration")
		}
		t.Log("job and registration: matched allowed row, rejected other group")
	}
}
