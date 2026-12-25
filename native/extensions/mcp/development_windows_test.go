package mcp

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func developmentCase(t *testing.T, op string) (ResearchWorker, pcRun, string) {
	t.Helper()
	q, p, a, permit := pcQueueFixture(t)
	mutateFixture(t, q.Service.DB, "CREATE TABLE artifacts(id TEXT PRIMARY KEY,project TEXT,case_id TEXT,name TEXT,size INTEGER,sha256 TEXT)")
	q.Enabled["pc:"+op] = true
	q.Allowed["one"]["pc:"+op] = true
	a.Operation = op
	permit.Fingerprint = a.fingerprint()
	job, e := q.requestPCFixture(context.Background(), p, "one", a, permit)
	if e != nil {
		t.Fatal(e)
	}
	return ResearchWorker{Queue: q, Clients: map[string]Principal{"client": p}}, pcRun{job.ID, a, permit}, filepath.Join(q.Service.Cases, a.Case, "outputs", op+"-"+job.ID+".md")
}

func TestPCDevelopment(t *testing.T) {
	for _, op := range []string{"codex", "claude_code"} {
		w, pc, path := developmentCase(t, op)
		answer := strings.Repeat("😀", 100000)
		step, e := w.runDevelopmentFixture(context.Background(), pc, func(_ context.Context, prompt string, check func() error) ([]byte, error) {
			if prompt != developmentPrompt+pc.Request.Task {
				t.Error("prompt")
			}
			return []byte(answer), check()
		})
		if e != nil || step.Status != "completed" {
			t.Fatal(step, e)
		}
		data, e := os.ReadFile(path)
		if e != nil || string(data) != developmentHeading+answer {
			t.Fatal("body", e)
		}
		if e = withDB(w.Queue.Service.DB.Path, readOnly, func(db connection) error {
			_, e := db.one(byFilename, "one", pc.Request.Case, filepath.Base(path))
			return e
		}); e != nil {
			t.Fatal(e)
		}
	}
}
func TestPCDevelopmentLimits(t *testing.T) {
	for _, mode := range []string{"empty", "large", "nul", "invalid", "collision", "revoked", "pause", "audit"} {
		t.Run(mode, func(t *testing.T) {
			w, pc, path := developmentCase(t, "codex")
			s := w.Queue.Service
			want := "failed"
			ctx := context.Background()
			step, e := w.runDevelopmentFixture(ctx, pc, func(context.Context, string, func() error) ([]byte, error) {
				switch mode {
				case "empty":
					return []byte("  "), nil
				case "large":
					return []byte(strings.Repeat("x", 100001)), nil
				case "nul":
					return []byte("x\x00"), nil
				case "invalid":
					return []byte{255}, nil
				case "collision":
					stageText(t, filepath.Dir(path), filepath.Base(path), "prior")
				case "revoked":
					want = "stopped"
					mutateFixture(t, s.DB, "DELETE FROM pc_authority")
				case "pause":
					want = "stopped"
					if _, e := s.Pause(ctx, controller, "one", pc.Request.Case); e != nil {
						t.Error(e)
					}
				case "audit":
					mutateFixture(t, s.DB, "CREATE TRIGGER fail BEFORE INSERT ON audit WHEN NEW.action='artifact.publish' BEGIN SELECT RAISE(ABORT,'fail'); END;")
				}
				return []byte("test"), nil
			})
			if e != nil || step.Status != want {
				t.Fatal(step, e)
			}
			if e = withDB(s.DB.Path, readOnly, func(db connection) error { return expectNone(db, "SELECT 1 FROM artifacts") }); e != nil {
				t.Fatal(e)
			}
			data, e := os.ReadFile(path)
			switch mode {
			case "collision":
				if string(data) != "prior" {
					t.Fatal("overwritten")
				}
			case "audit":
				if string(data) != developmentHeading+"test" {
					t.Fatal("evidence")
				}
				mutateFixture(t, s.DB, "DROP TRIGGER fail")
				if _, e = w.runDevelopmentFixture(ctx, pc, syntheticReport); e == nil {
					t.Fatal("replayed")
				}
				if saved, e := os.ReadFile(path); e != nil || string(saved) != string(data) {
					t.Fatal("evidence changed")
				}
			default:
				if !os.IsNotExist(e) {
					t.Fatal("unexpected file")
				}
			}
		})
	}
}
func TestPCDevelopmentPath(t *testing.T) {
	f, _ := materialCase(t)
	name := "outputs/codex-" + strings.Repeat("a", 32) + ".md"
	for _, bad := range []string{"STATUS.md", "outputs/../" + name, "outputs/other.md", name + ".exe", "outputs/codex-short.md"} {
		if f.CreatePCOutput(bad, []byte("x")) == nil {
			t.Fatal(bad)
		}
	}
	if f.Create(name, []byte("x")) == nil {
		t.Fatal("record allowlist")
	}
	if f.CreatePCOutput(name, make([]byte, 8<<20+1)) == nil {
		t.Fatal("size")
	}
	if e := f.CreatePCOutput(name, []byte("ok")); e != nil {
		t.Fatal(e)
	}
	if f.CreatePCOutput(name, []byte("again")) == nil {
		t.Fatal("overwritten")
	}
}

func TestPCDevelopmentCollision(t *testing.T) {
	f, _ := materialCase(t)
	name := "outputs/claude_code-" + strings.Repeat("b", 32) + ".md"
	results := make(chan string, 8)
	for i := range 8 {
		go func() {
			text := strings.Repeat(string(rune('a'+i)), 4096)
			if f.CreatePCOutput(name, []byte(text)) != nil {
				text = ""
			}
			results <- text
		}()
	}
	var winner string
	for range 8 {
		if result := <-results; result != "" {
			if winner != "" {
				t.Error("multiple winners")
			}
			winner = result
		}
	}
	_, file, err := f.OpenSource(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	b, err := io.ReadAll(file)
	if err != nil || winner == "" || string(b) != winner {
		t.Fatal("partial or overwritten")
	}
}
