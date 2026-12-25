package mcp

import (
	"ai-org/native/internal/casestore"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

const reportBody = "# 合成報告😀\nverified"

func syntheticReport(context.Context, string, func() error) ([]byte, error) {
	return []byte(reportBody), nil
}
func reportFixture(t *testing.T) (ResearchWorker, ResearchInput, string) {
	w, a, id, _ := runFixture(t)
	mutateFixture(t, w.Queue.Service.DB, "CREATE TABLE artifacts(id TEXT PRIMARY KEY,project TEXT,case_id TEXT,name TEXT,size INTEGER,sha256 TEXT)")
	return w, a, id
}
func TestReportPublished(t *testing.T) {
	w, _, id := reportFixture(t)
	ctx := context.Background()
	r, e := w.RunReportFixture(ctx, syntheticReport)
	if e != nil || r != (WorkerStep{id, "completed"}) {
		t.Fatal(r, e)
	}
	db := w.Queue.Service.DB
	var key string
	if e = withDB(db.Path, readOnly, func(db connection) error {
		b, e := db.one("SELECT id FROM artifacts WHERE name=? AND project='one'", "research-"+id+".md")
		key = string(b)
		if e != nil {
			return e
		}
		_, e = db.one("SELECT 1 FROM audit WHERE action='artifact.publish' AND actor='worker' AND target=?", key)
		return e
	}); e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(map[string]any{"project_id": "one", "artifact_id": key, "offset": 0})
	response, e := w.Queue.Service.CallRead(ctx, Principal{"one", "client", []string{"artifacts:read"}}, "get_artifact", raw)
	var got struct{ Data []byte }
	if e != nil || json.Unmarshal(response, &got) != nil || string(got.Data) != reportBody {
		t.Fatal("readback", e)
	}
}
func TestReportRefusals(t *testing.T) {
	for _, mode := range []string{"pause", "cancel", "revoked", "empty", "oversize", "collision", "audit"} {
		t.Run(mode, func(t *testing.T) {
			w, a, id := reportFixture(t)
			s := w.Queue.Service
			path := filepath.Join(s.Cases, a.Case, "outputs", "research-"+id+".md")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			want := "failed"
			if mode == "audit" {
				mutateFixture(t, s.DB, "CREATE TRIGGER fail BEFORE INSERT ON audit WHEN NEW.action='artifact.publish' BEGIN SELECT RAISE(ABORT,'fail'); END;")
			}
			r, e := w.RunReportFixture(ctx, func(context.Context, string, func() error) ([]byte, error) {
				switch mode {
				case "pause":
					want = "stopped"
					if _, e := s.Pause(ctx, controller, "one", a.Case); e != nil {
						t.Error(e)
					}
				case "cancel":
					want = "stopped"
					cancel()
				case "revoked":
					want = "stopped"
					mutateFixture(t, s.DB, "DELETE FROM job_authority")
				case "empty":
					return nil, nil
				case "oversize":
					return make([]byte, casestore.MaxBytes+1), nil
				case "collision":
					if e := os.WriteFile(path, []byte("prior"), 0600); e != nil {
						t.Error(e)
					}
				}
				return []byte(reportBody), nil
			})
			if e != nil || r.Status != want {
				t.Fatal(r, e)
			}
			if e = withDB(s.DB.Path, readOnly, func(db connection) error {
				_, e := db.one("SELECT 1 FROM artifacts")
				if e != ErrUnavailable {
					return ErrStorage
				}
				return nil
			}); e != nil {
				t.Fatal("published", e)
			}
			b, e := os.ReadFile(path)
			switch mode {
			case "audit":
				if e != nil || string(b) != reportBody {
					t.Fatal("local evidence")
				}
			case "collision":
				if e != nil || string(b) != "prior" {
					t.Fatal("replaced")
				}
			default:
				if !os.IsNotExist(e) {
					t.Fatal("unexpected output")
				}
			}
		})
	}
}
func TestLegacyReport(t *testing.T) {
	root := os.Getenv("AI_ORG_REPORT_FIXTURE")
	if root == "" {
		t.Skip("generated fixture only")
	}
	if !fixtureRoot(root) {
		t.Fatal("fixture")
	}
	s := CaseService{DB: Store{Path: filepath.Join(root, "state.sqlite3"), Projects: map[string]bool{"one": true}}, Cases: filepath.Join(root, "cases")}
	w := ResearchWorker{Queue: probeQueue(s), Clients: map[string]Principal{"client": researcher}}
	r, e := w.RunReportFixture(context.Background(), syntheticReport)
	if e != nil || r.Status != "completed" {
		t.Fatal(r, e)
	}
}
func TestReportPauseRace(t *testing.T) {
	w, a, _ := reportFixture(t)
	s := w.Queue.Service
	ctx := context.Background()
	race := make(chan struct{})
	paused := make(chan error, 1)
	go func() {
		<-race
		_, e := s.Pause(ctx, controller, "one", a.Case)
		paused <- e
	}()
	result, e := w.RunReportFixture(ctx, func(context.Context, string, func() error) ([]byte, error) {
		close(race)
		return []byte(reportBody), nil
	})
	if e != nil {
		t.Fatal(e)
	}
	if err := <-paused; err != nil {
		t.Fatal(err)
	}
	if e = withDB(s.DB.Path, readOnly, func(db connection) error {
		history, e := db.one("SELECT group_concat(action) FROM (SELECT action FROM audit WHERE action IN ('pause_case','artifact.publish') AND outcome='ok' ORDER BY seq)")
		if e != nil {
			return e
		}
		switch string(history) {
		case "pause_case":
			if result.Status == "stopped" {
				return nil
			}
		case "artifact.publish,pause_case":
			if result.Status == "completed" || result.Status == "completed_cleanup_required" {
				return nil
			}
		}
		return ErrStorage
	}); e != nil {
		t.Fatal(result.Status, e)
	}
}
