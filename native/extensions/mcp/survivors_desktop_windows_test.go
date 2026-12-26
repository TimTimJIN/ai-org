package mcp

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestSurvivorTerminalDecode(t *testing.T) {
	id := strings.Repeat("a", 32)
	good := `{"id":"` + id + `","status":"completed","detail":"done"}`
	if r, e := decodeTerminal([]byte(good), id); e != nil || r != (terminal{id, "completed", "done"}) {
		t.Fatal(r, e)
	}
	for name, raw := range map[string]string{
		"empty":     "",
		"array":     `["id","` + id + `"]`,
		"array end": strings.TrimSuffix(good, "}") + "]",
		"unclosed":  strings.TrimSuffix(good, "}"),
		"trailing":  good + "{}",
		"unknown":   strings.TrimSuffix(good, "}") + `,"extra":"x"}`,
		"duplicate": strings.TrimSuffix(good, "}") + `,"detail":"other"}`,
		"number":    strings.Replace(good, `"done"`, "1", 1),
		"no detail": strings.Replace(good, `"done"`, `""`, 1),
		"missing":   strings.Replace(good, `,"detail":"done"`, "", 1),
		"nul":       strings.Replace(good, "done", `a\u0000`, 1),
		"long":      strings.Replace(good, "done", strings.Repeat("x", 4097), 1),
		"other id":  strings.Replace(good, id, strings.Repeat("b", 32), 1),
		"status":    strings.Replace(good, "completed", "running", 1),
		"bad key":   `{id:1}`,
	} {
		if r, e := decodeTerminal([]byte(raw), id); e != ErrStorage || r != (terminal{}) {
			t.Error(name, r, e)
		}
	}
}

func TestSurvivorTerminalFile(t *testing.T) {
	id := strings.Repeat("a", 32)
	name := "terminal-" + id + ".json"
	good := `{"id":"` + id + `","status":"completed","detail":"done"}`
	for _, mode := range []string{"good", "absent", "directory", "large", "encoding", "linked"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			root, e := os.OpenRoot(dir)
			if e != nil {
				t.Fatal(e)
			}
			defer root.Close()
			body := good
			switch mode {
			case "directory":
				if e = os.Mkdir(filepath.Join(dir, name), 0700); e != nil {
					t.Fatal(e)
				}
			case "large":
				body += strings.Repeat(" ", 16385-len(good))
			case "encoding":
				body = strings.Replace(good, "done", "\xff", 1)
			}
			if mode != "absent" && mode != "directory" {
				stageText(t, dir, name, body)
			}
			if mode == "linked" {
				if e = os.Link(filepath.Join(dir, name), filepath.Join(dir, "second")); e != nil {
					t.Fatal(e)
				}
			}
			r, e := terminalRecord(root, id)
			switch mode {
			case "good":
				if e != nil || r.Status != "completed" {
					t.Fatal(r, e)
				}
			case "absent":
				if e != nil || r.ID != id || r.Status != "interrupted" {
					t.Fatal(r, e)
				}
			default:
				if e != ErrStorage || r != (terminal{}) {
					t.Fatal(r, e)
				}
			}
		})
	}
}

func TestSurvivorPCRunRefused(t *testing.T) {
	for _, mode := range []string{"adapter", "id", "operation", "key", "receipt", "marker", "principal", "project", "profile", "allowed", "fingerprint", "scope", "claimed"} {
		t.Run(mode, func(t *testing.T) {
			w, pc := queuedPC(t)
			s, id := w.Queue.Service, pc.ID
			calls := 0
			adapter := FixtureAdapter(func(context.Context, string, func() error) error { calls++; return nil })
			switch mode {
			case "adapter":
				adapter = nil
			case "id":
				pc.ID = "../"
			case "operation":
				pc.Request.Operation = "shell"
			case "key":
				pc.Request.Key = "other"
			case "receipt":
				pc.ID = strings.Repeat("b", 32)
			case "marker":
				stageText(t, filepath.Dir(s.DB.Path), "terminal-"+id+".json", "{}")
			case "principal":
				p := w.Clients["client"]
				p.ClientID = "other"
				w.Clients["client"] = p
			case "project":
				s.DB.Projects["one"] = false
			case "profile":
				w.Queue.Enabled["pc:codex"] = false
			case "allowed":
				w.Queue.Allowed["one"]["pc:codex"] = false
			case "fingerprint":
				pc.Approval.Fingerprint = strings.Repeat("0", 64)
			case "scope":
				p := w.Clients["client"]
				p.Scopes = []string{"research:run"}
				w.Clients["client"] = p
			case "claimed":
				stageText(t, filepath.Join(s.Cases, pc.Request.Case), "STATUS.md", "kept")
				pc.Approval.Control = "stale"
			}
			if _, e := w.runPCFixture(context.Background(), pc, adapter); e == nil || calls != 0 {
				t.Fatal("started", e, calls)
			}
			if e := withDB(s.DB.Path, readOnly, func(db connection) error {
				_, e := db.one("SELECT 1 FROM jobs WHERE id=? AND status='queued' AND NOT EXISTS(SELECT 1 FROM audit WHERE action='job.start')", id)
				return e
			}); e != nil {
				t.Fatal("changed", e)
			}
		})
	}
}

func TestSurvivorPCQueueRefused(t *testing.T) {
	for _, mode := range []string{"database marker", "case marker", "case", "key", "operation", "project", "family", "enabled", "expired"} {
		t.Run(mode, func(t *testing.T) {
			q, p, a, permit := pcQueueFixture(t)
			switch mode {
			case "database marker":
				if e := os.Remove(filepath.Join(filepath.Dir(q.Service.DB.Path), "synthetic.marker")); e != nil {
					t.Fatal(e)
				}
			case "case marker":
				if e := os.Remove(filepath.Join(filepath.Dir(q.Service.Cases), "synthetic.marker")); e != nil {
					t.Fatal(e)
				}
			case "case":
				a.Case = "../"
			case "key":
				a.Key = "bad key"
			case "operation":
				a.Operation = "shell"
				q.Enabled["pc:shell"] = true
				q.Allowed["one"]["pc:shell"] = true
			case "project":
				permit.Project = "two"
			case "family":
				permit.Family = "short"
			case "enabled":
				q.Enabled["pc:codex"] = false
			case "expired":
				permit.Expires = time.Now().Add(-time.Second)
			}
			permit.Fingerprint = a.fingerprint()
			if r, e := q.requestPCFixture(context.Background(), p, "one", a, permit); e == nil || r != (QueuedJob{}) {
				t.Fatal("accepted", r, e)
			}
			if e := withDB(q.Service.DB.Path, readOnly, func(db connection) error {
				_, e := db.one("SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM jobs) AND NOT EXISTS(SELECT 1 FROM pc_authority)")
				return e
			}); e != nil {
				t.Fatal("partial", e)
			}
		})
	}
}

// A repeated request returns the first job only under the same approval.
func TestSurvivorPCQueueRepeat(t *testing.T) {
	q, p, a, permit := pcQueueFixture(t)
	first, e := q.requestPCFixture(context.Background(), p, "one", a, permit)
	if e != nil {
		t.Fatal(e)
	}
	if again, e := q.requestPCFixture(context.Background(), p, "one", a, permit); e != nil || again.ID != first.ID {
		t.Fatal(again, e)
	}
	permit.Family = strings.Repeat("c", 32)
	if _, e := q.requestPCFixture(context.Background(), p, "one", a, permit); e == nil {
		t.Fatal("other approval")
	}
}

func TestSurvivorPCRestartOutput(t *testing.T) {
	for mode, sql := range map[string]string{
		"id":          "UPDATE artifacts SET id='bad'",
		"case":        "UPDATE artifacts SET case_id='case-" + strings.Repeat("0", 32) + "'",
		"name":        "UPDATE artifacts SET name='other.md'",
		"size":        "UPDATE artifacts SET size=0",
		"digest":      "UPDATE artifacts SET sha256='" + strings.Repeat("0", 64) + "'",
		"project":     "UPDATE artifacts SET project='two'",
		"profile":     "UPDATE jobs SET profile='pc:shell'",
		"job case":    "UPDATE jobs SET case_id='../'",
		"job project": "UPDATE jobs SET project='two'",
	} {
		t.Run(mode, func(t *testing.T) {
			w, pc, _ := developmentCase(t, "codex")
			s := w.Queue.Service
			mutateFixture(t, s.DB, "CREATE TRIGGER reject BEFORE INSERT ON audit WHEN NEW.action='job.finish' BEGIN SELECT RAISE(ABORT,'fail'); END;")
			if _, e := w.runDevelopmentFixture(context.Background(), pc, func(context.Context, string, func() error) ([]byte, error) { return []byte("fixture"), nil }); e == nil {
				t.Fatal("finished")
			}
			mutateFixture(t, s.DB, sql)
			if n, e := s.restartPCFixtures(context.Background()); e == nil || n != 0 {
				t.Fatal("unsafe restart", n, e)
			}
			if e := withDB(s.DB.Path, readOnly, func(db connection) error {
				_, e := db.one("SELECT 1 FROM jobs WHERE id=? AND status='running'", pc.ID)
				return e
			}); e != nil {
				t.Fatal("partial", e)
			}
		})
	}
}

func TestSurvivorConfirm(t *testing.T) {
	ctx := context.Background()
	p := Principal{"one", "client", []string{"cases:write"}}
	for _, mode := range []string{"invalid", "draft missing", "draft broken", "task changed", "task missing", "bound"} {
		t.Run(mode, func(t *testing.T) {
			s := registrationService(t, "")
			if e := os.Mkdir(s.Cases, 0700); e != nil {
				t.Fatal(e)
			}
			r, e := s.Register(ctx, p, "one", RegisterInput{"title", "objective", "", "key"})
			if e != nil {
				t.Fatal(e)
			}
			if mode == "invalid" {
				if _, e = s.Confirm(ctx, p, "one", "../"); e != ErrOperation {
					t.Fatal(e)
				}
				return
			}
			drafts, e := filepath.Glob(filepath.Join(filepath.Dir(s.Cases), "*", "*"+r.ID+"*"))
			if e != nil || len(drafts) != 1 {
				t.Fatal(drafts, e)
			}
			task := filepath.Join(s.Cases, "case-"+r.ID, "TASK.json")
			switch mode {
			case "draft missing":
				e = os.Remove(drafts[0])
			case "draft broken":
				e = os.WriteFile(drafts[0], []byte("{"), 0600)
			default:
				if _, e = s.Confirm(ctx, p, "one", r.ID); e != nil {
					t.Fatal(e)
				}
				if mode == "task missing" {
					e = os.Remove(task)
				}
				if mode == "task changed" {
					var b []byte
					if b, e = os.ReadFile(task); e == nil {
						changed := regexp.MustCompile(`:\s*"objective"`).ReplaceAll(b, []byte(`: "changed"`))
						if string(changed) == string(b) {
							t.Fatal("same task")
						}
						e = os.WriteFile(task, changed, 0600)
					}
					mutateFixture(t, s.DB, "DELETE FROM cases")
				}
			}
			if e != nil {
				t.Fatal(e)
			}
			_, e = s.Confirm(ctx, p, "one", r.ID)
			if mode == "bound" {
				if e != nil {
					t.Fatal(e)
				}
				return
			}
			if e == nil {
				t.Fatal("confirmed")
			}
		})
	}
}

func TestSurvivorJobAccess(t *testing.T) {
	s := Store{Projects: map[string]bool{"one": true}}
	p := Principal{"one", "client", []string{"cases:read"}}
	for _, action := range []string{"list_artifacts", "get_artifact"} {
		if s.actionAllowed(p, "one", action) {
			t.Error(action)
		}
		if !s.actionAllowed(Principal{"one", "client", []string{"artifacts:read"}}, "one", action) {
			t.Error("refused", action)
		}
	}
	for _, raw := range []string{"{", `{"id":"b","status":"queued"}`, `{"id":"a"}`} {
		if j, e := decodeJob([]byte(raw), "a"); e != ErrStorage || j != (Job{}) {
			t.Error(raw, e)
		}
	}
}

func TestSurvivorRotate(t *testing.T) {
	for _, mode := range []string{"good", "archive is a file", "cancelled", "segment", "anchor", "delete", "head", "events"} {
		t.Run(mode, func(t *testing.T) {
			s := testJournal(t, "")
			if mode == "archive is a file" {
				stageText(t, filepath.Dir(s.Path), "audit-archive", "x")
			}
			if e := s.recordLookup(context.Background(), Principal{}, "", "get_job", "", "attempt"); e != nil {
				t.Fatal(e)
			}
			var got error
			_ = s.changeJournal(context.Background(), func(db connection, root *os.Root) error {
				before, _, e := history(context.Background(), db, root)
				if e != nil {
					t.Fatal(e)
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				reject := ""
				switch mode {
				case "cancelled":
					cancel()
				case "segment":
					reject = "INSERT ON audit_segments"
				case "anchor":
					reject = "UPDATE ON audit_anchor"
				case "delete":
					reject = "DELETE ON audit"
				case "head":
					before.Head = strings.Repeat("0", 64)
				case "events":
					before.Events++
				}
				if reject != "" {
					if e = db.rows("CREATE TRIGGER survivor BEFORE "+reject+" BEGIN SELECT RAISE(ABORT,'fail'); END", nil); e != nil {
						t.Fatal(e)
					}
				}
				got = rotate(ctx, db, root, before)
				return ErrOperation
			})
			if (got == nil) != (mode == "good") || mode != "good" && got != ErrRotation {
				t.Fatal(got)
			}
		})
	}
}

// The approval still holds, but another worker took the case after it was queued.
func TestSurvivorPCRunBusy(t *testing.T) {
	w, pc := queuedPC(t)
	s := w.Queue.Service
	f, e := casestore.Open(s.Cases, pc.Request.Case)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if _, e = editing.New(f).Acquire("other"); e != nil {
		t.Fatal(e)
	}
	calls := 0
	if _, e = w.runPCFixture(context.Background(), pc, func(context.Context, string, func() error) error { calls++; return nil }); e != ErrDenied || calls != 0 {
		t.Fatal(e, calls)
	}
	if e = withDB(s.DB.Path, readOnly, func(db connection) error {
		_, e := db.one("SELECT 1 FROM jobs WHERE id=? AND status='queued'", pc.ID)
		return e
	}); e != nil {
		t.Fatal(e)
	}
}

func TestSurvivorPCRestartRefused(t *testing.T) {
	for _, mode := range []string{"case marker", "job", "operation", "history", "research history", "research job", "cleanup"} {
		t.Run(mode, func(t *testing.T) {
			w, pc, path := developmentCase(t, "codex")
			s, ctx := w.Queue.Service, context.Background()
			dir := filepath.Dir(s.DB.Path)
			set := "UPDATE jobs SET status='running'"
			switch mode {
			case "case marker":
				if e := os.Remove(filepath.Join(filepath.Dir(s.Cases), "synthetic.marker")); e != nil {
					t.Fatal(e)
				}
			case "job":
				set += ",id='bad'"
			case "operation":
				set += ",profile='pc:shell'"
			case "research job":
				set += ",id='bad',profile='probe'"
			case "research history":
				set += ",profile='probe'"
			case "cleanup":
				mutateFixture(t, s.DB, "CREATE TRIGGER reject BEFORE INSERT ON audit WHEN NEW.action='job.finish' BEGIN SELECT RAISE(ABORT,'fail'); END;")
				if _, e := w.runDevelopmentFixture(ctx, pc, func(context.Context, string, func() error) ([]byte, error) { return []byte("fixture"), nil }); e == nil {
					t.Fatal("finished")
				}
				stageText(t, dir, "terminal-"+pc.ID+".json", `{"id":"`+pc.ID+`","status":"completed_cleanup_required","detail":"x"}`)
				stageText(t, filepath.Dir(path), filepath.Base(path), "changed")
			}
			mutateFixture(t, s.DB, set)
			if strings.HasSuffix(mode, "history") {
				mutateFixture(t, s.DB, "UPDATE audit_anchor SET seq=seq+1")
			}
			restart := s.restartPCFixtures
			if strings.HasPrefix(mode, "research") {
				restart = s.DB.RestartResearch
			}
			if n, e := restart(ctx); e == nil || n != 0 {
				t.Fatal("restarted", n, e)
			}
			if e := withDB(s.DB.Path, readOnly, func(db connection) error {
				_, e := db.one("SELECT 1 WHERE (SELECT count(*) FROM jobs WHERE status='running')=1")
				return e
			}); e != nil {
				t.Fatal("changed", e)
			}
		})
	}
}
