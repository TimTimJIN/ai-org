package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func browserPage() browserSnapshot {
	return browserSnapshot{"https://example.com/", "GET", "document", "https://example.com/", "text/html; charset=utf-8", "hello", 200, false}
}
func TestPCBrowser(t *testing.T) {
	s := browserPage()
	s.InnerText = strings.Repeat("😀", 30000) + "tail"
	if b, e := s.render("example"); e != nil || string(b) != s.URL+"\n\n"+strings.Repeat("😀", 30000) {
		t.Fatal("limit")
	}
	for _, change := range []func(*browserSnapshot){
		func(p *browserSnapshot) { p.URL += "x" }, func(p *browserSnapshot) { p.Method = "POST" }, func(p *browserSnapshot) { p.Resource = "script" },
		func(p *browserSnapshot) { p.FinalURL += "#fragment" }, func(p *browserSnapshot) { p.Status = 302 }, func(p *browserSnapshot) { p.Redirected = true },
		func(p *browserSnapshot) { p.ContentType = "text/html-malformed" }, func(p *browserSnapshot) { p.InnerText = "\x00" },
	} {
		bad := browserPage()
		change(&bad)
		if _, e := bad.render("example"); e == nil {
			t.Fatal("unexpected navigation")
		}
	}
}
func TestPCApps(t *testing.T) {
	id := strings.Repeat("a", 32)
	good := "RESEARCH_BEGIN " + id + "\r\nanswer\r\nRELAY: READY_FOR_REVIEW " + id
	if b, e := appAnswer(good, id); e != nil || b != "answer" {
		t.Fatal(e)
	}
	for _, bad := range []string{good + "x", strings.ReplaceAll(good, "answer", " "), strings.ReplaceAll(good, "answer", strings.Repeat("x", 32000)), strings.ReplaceAll(good, "READY_FOR_REVIEW", "APPROVED"), strings.ReplaceAll(good, id, "other")} {
		if _, e := appAnswer(bad, id); e == nil {
			t.Fatal("marker")
		}
	}
	calls := 0
	ask := appFixture(func(_ context.Context, app, n, prompt string) (string, error) {
		calls++
		return strings.ReplaceAll(good, id, n), nil
	})
	_, e := ask.collect(context.Background(), "research", "x", func() error {
		if calls > 0 {
			return ErrDenied
		}
		return nil
	})
	if e == nil || calls != 1 {
		t.Fatal("second call after stop")
	}
}

func TestPCAppOutput(t *testing.T) {
	for _, op := range []string{"browser", "claude_app", "gemini_app", "research"} {
		t.Run(op, func(t *testing.T) {
			q, p, a, permit := pcQueueFixture(t)
			mutateFixture(t, q.Service.DB, "CREATE TABLE artifacts(id TEXT PRIMARY KEY,project TEXT,case_id TEXT,name TEXT,size INTEGER,sha256 TEXT)")
			q.Enabled["pc:"+op] = true
			q.Allowed["one"]["pc:"+op] = true
			a.Operation = op
			a.Task = "connection_check"
			if op == "browser" {
				a.Task = "example"
			}
			permit.Fingerprint = a.fingerprint()
			ctx := context.Background()
			job, e := q.requestPCFixture(ctx, p, "one", a, permit)
			if e != nil {
				t.Fatal(e)
			}
			w := ResearchWorker{Queue: q, Clients: map[string]Principal{"client": p}}
			pc := pcRun{job.ID, a, permit}
			ext := ".md"
			var step WorkerStep
			if op == "browser" {
				ext = ".txt"
				step, e = w.runBrowserFixture(ctx, pc, browserPage())
			} else {
				step, e = w.runAppFixture(ctx, pc, func(_ context.Context, app, nonce, prompt string) (string, error) {
					if !strings.Contains(prompt, "接続成功") {
						t.Error("prompt")
					}
					return "RESEARCH_BEGIN " + nonce + "\n" + app + "\nRELAY: READY_FOR_REVIEW " + nonce, nil
				})
			}
			if e != nil || step.Status != "completed" {
				t.Fatal(step, e)
			}
			name := op + "-" + job.ID + ext
			b, e := os.ReadFile(filepath.Join(q.Service.Cases, a.Case, "outputs", name))
			want := map[string]string{"browser": "https://example.com/\n\nhello", "claude_app": "## Claude\n\nclaude", "gemini_app": "## Gemini\n\ngemini", "research": "## Claude\n\nclaude\n\n## Gemini\n\ngemini"}
			if e != nil || string(b) != want[op] {
				t.Fatal("readback", e)
			}
			if e = withDB(q.Service.DB.Path, readOnly, func(db connection) error { _, e := db.one(byFilename, "one", a.Case, name); return e }); e != nil {
				t.Fatal(e)
			}
		})
	}
}
func TestPCBrowserLength(t *testing.T) {
	for _, n := range []int{29999, 30000, 30001} {
		s := browserPage()
		s.InnerText = strings.Repeat("😀", n)
		if b, e := s.render("example"); e != nil || string(b) != s.URL+"\n\n"+strings.Repeat("😀", min(30000, n)) {
			t.Fatal(n, e)
		}
	}
}
func TestPCAppPause(t *testing.T) {
	q, p, a, permit := pcQueueFixture(t)
	mutateFixture(t, q.Service.DB, "CREATE TABLE artifacts(id TEXT PRIMARY KEY,project TEXT,case_id TEXT,name TEXT,size INTEGER,sha256 TEXT)")
	q.Enabled["pc:research"] = true
	q.Allowed["one"]["pc:research"] = true
	a.Operation = "research"
	a.Task = "connection_check"
	permit.Fingerprint = a.fingerprint()
	ctx := context.Background()
	job, e := q.requestPCFixture(ctx, p, "one", a, permit)
	if e != nil {
		t.Fatal(e)
	}
	w := ResearchWorker{Queue: q, Clients: map[string]Principal{"client": p}}
	calls := 0
	step, e := w.runAppFixture(ctx, pcRun{job.ID, a, permit}, func(_ context.Context, app, nonce, prompt string) (string, error) {
		calls++
		if _, err := q.Service.Pause(ctx, controller, "one", a.Case); err != nil {
			t.Error(err)
		}
		return "RESEARCH_BEGIN " + nonce + "\nanswer\nRELAY: READY_FOR_REVIEW " + nonce, nil
	})
	if e != nil || calls != 1 || step.Status != "stopped" {
		t.Fatal(calls, step, e)
	}
	if _, e = os.Stat(filepath.Join(q.Service.Cases, a.Case, "outputs", "research-"+job.ID+".md")); !os.IsNotExist(e) {
		t.Fatal("file")
	}
	if e = withDB(q.Service.DB.Path, readOnly, func(db connection) error { return expectNone(db, "SELECT 1 FROM artifacts") }); e != nil {
		t.Fatal(e)
	}
}
