package mcp

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/catalog"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A later job of the same approval does not run under the request of the one that ended.
func TestSurvivorPCRunOtherReceipt(t *testing.T) {
	q, p, a, permit := pcQueueFixture(t)
	if _, e := q.requestPCFixture(context.Background(), p, "one", a, permit); e != nil {
		t.Fatal(e)
	}
	mutateFixture(t, q.Service.DB, "UPDATE jobs SET status='completed'")
	b, other := a, permit
	b.Key = "second"
	other.Fingerprint = b.fingerprint()
	r, e := q.requestPCFixture(context.Background(), p, "one", b, other)
	if e != nil {
		t.Fatal(e)
	}
	w := ResearchWorker{Queue: q, Clients: map[string]Principal{p.ClientID: p}}
	calls := 0
	adapter := func(context.Context, string, func() error) error { calls++; return nil }
	if _, e = w.runPCFixture(context.Background(), pcRun{r.ID, a, permit}, adapter); e != ErrDenied || calls != 0 {
		t.Fatal(e, calls)
	}
	if _, e = w.runPCFixture(context.Background(), pcRun{r.ID, b, other}, adapter); e != nil || calls != 1 {
		t.Fatal("own request", e, calls)
	}
}

func TestSurvivorRegisterDraft(t *testing.T) {
	good := RegisterInput{"title", "objective", "acceptance", "key"}
	if f, e := good.draft(); e != nil || f["title"] != "title" {
		t.Fatal(f, e)
	}
	for name, change := range map[string]func(*RegisterInput){
		"key":        func(a *RegisterInput) { a.Key = "bad key" },
		"title":      func(a *RegisterInput) { a.Title = "a\xff" },
		"objective":  func(a *RegisterInput) { a.Objective = "a\xff" },
		"acceptance": func(a *RegisterInput) { a.Acceptance = "a\xff" },
	} {
		a := good
		change(&a)
		if f, e := a.draft(); e != ErrOperation || f != nil {
			t.Error(name, f, e)
		}
	}
}

func TestSurvivorStageDraft(t *testing.T) {
	id := strings.Repeat("a", 32)
	fields, e := RegisterInput{"title", "objective", "", "key"}.draft()
	if e != nil {
		t.Fatal(e)
	}
	for _, mode := range []string{"new", "same", "relative", "case exists", "broken", "different", "linked"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			cases := filepath.Join(dir, "cases")
			draft := filepath.Join(dir, "inbox", id+".json")
			if e := os.Mkdir(cases, 0700); e != nil {
				t.Fatal(e)
			}
			var e error
			target := cases
			switch mode {
			case "new":
			case "relative":
				t.Chdir(dir)
				target = "cases"
			case "case exists":
				e = os.Mkdir(filepath.Join(cases, "case-"+id), 0700)
			default:
				if e = stageDraft(cases, id, fields); e != nil {
					t.Fatal(e)
				}
				switch mode {
				case "broken":
					e = os.WriteFile(draft, []byte("{"), 0600)
				case "different":
					e = os.WriteFile(draft, []byte(`{"title":"other","objective":"objective","acceptance":""}`), 0600)
				case "linked":
					e = os.Link(draft, draft+".second")
				}
			}
			if e != nil {
				t.Fatal(e)
			}
			before, _ := os.ReadFile(draft)
			e = stageDraft(target, id, fields)
			if (e == nil) != (mode == "new" || mode == "same") {
				t.Fatal(e)
			}
			if after, _ := os.ReadFile(draft); mode != "new" && string(after) != string(before) {
				t.Fatal("draft changed")
			}
		})
	}
}

func TestSurvivorRegisterReceipt(t *testing.T) {
	ctx := context.Background()
	p := Principal{"one", "client", []string{"cases:write"}}
	a := RegisterInput{"title", "objective", "", "key"}
	for mode, sql := range map[string]string{
		"fingerprint": "UPDATE requests SET fingerprint='" + strings.Repeat("0", 64) + "'",
		"receipt":     "UPDATE requests SET result=json_set(result,'$.message','other')",
		"type":        "UPDATE requests SET result=json_set(result,'$.message',1)",
		"full":        "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<1000) INSERT INTO requests SELECT 'one','k'||i,'','{\"draft_id\":\"x\"}' FROM n",
	} {
		t.Run(mode, func(t *testing.T) {
			s := registrationService(t, "")
			if mode != "full" {
				if _, e := s.Register(ctx, p, "one", a); e != nil {
					t.Fatal(e)
				}
			}
			mutateFixture(t, s.DB, sql)
			if r, e := s.Register(ctx, p, "one", a); e != ErrOperation || r != (Receipt{}) {
				t.Fatal(r, e)
			}
		})
	}
}

func TestSurvivorPCParse(t *testing.T) {
	if trimPC("\x1c\x01a\x1f") != "\x01a" {
		t.Error("trim")
	}
	for name, c := range map[string][2]string{
		"separators":  {"codex", "\x1c\x1f"},
		"encoding":    {"codex", "a\xff"},
		"six files":   {"codex", `{"instruction":"a","files":["1.md","2.md","3.md","4.md","5.md","6.md"]}`},
		"files type":  {"codex", `{"instruction":"a","files":["1.md",2]}`},
		"cell escape": {"excel", `[["\ud800"]]`},
		"empty row":   {"excel", `[["a"],[]]`},
	} {
		if p, e := parsePC(c[0], c[1]); e != ErrOperation || p.Instruction != "" || p.Rows != nil {
			t.Error(name, p, e)
		}
	}
	if p, e := parsePC("codex", `{"instruction":"a","files":["1.md","2.md","3.md","4.md","5.md"]}`); e != nil || len(p.Files) != 5 {
		t.Error("five files", e)
	}
}

func TestSurvivorDevelopmentRefused(t *testing.T) {
	for _, mode := range []string{"generator", "id", "operation", "task"} {
		t.Run(mode, func(t *testing.T) {
			w, pc, _ := developmentCase(t, "codex")
			calls := 0
			generate := FixtureReport(func(context.Context, string, func() error) ([]byte, error) { calls++; return []byte("x"), nil })
			want := ErrArguments
			switch mode {
			case "generator":
				generate = nil
			case "id":
				pc.ID = "../"
			case "operation":
				pc.Request.Operation = "research"
			case "task":
				pc.Request.Task = ""
				want = ErrOperation
			}
			if _, e := w.runDevelopmentFixture(context.Background(), pc, generate); e != want || calls != 0 {
				t.Fatal(e, calls)
			}
		})
	}
	for name, c := range map[string]struct {
		body string
		err  error
	}{"error": {"answer", ErrStorage}, "encoding": {"a\xff", nil}, "blank": {" \x1c", nil}} {
		b, e := developmentReport(func(context.Context, string, func() error) ([]byte, error) { return []byte(c.body), c.err })(context.Background(), "", nil)
		if e != ErrOperation || b != nil {
			t.Error(name, string(b), e)
		}
	}
}

func TestSurvivorPublishRefused(t *testing.T) {
	for _, mode := range []string{"cancelled", "project off", "project id", "case id", "encoding", "name", "unbound", "task", "missing", "other row", "bad row"} {
		t.Run(mode, func(t *testing.T) {
			s, path := publisher(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			project, id, name := "one", fixtureCase, "sample.bin"
			want := ErrUnavailable
			var e error
			switch mode {
			case "cancelled":
				cancel()
				want = context.Canceled
			case "project off":
				s.DB.Projects["one"] = false
			case "project id":
				project = "bad id"
				s.DB.Projects[project] = true
				mutateFixture(t, s.DB, "UPDATE cases SET project='bad id'")
			case "case id":
				id = "case-x"
				mutateFixture(t, s.DB, "UPDATE cases SET case_id='case-x'")
			case "encoding":
				name = "a\xff.bin"
			case "name":
				name = "../TASK.json"
			case "unbound":
				mutateFixture(t, s.DB, "DELETE FROM cases")
			case "task":
				e = os.Remove(filepath.Join(s.Cases, id, "TASK.json"))
				want = ErrStorage
			case "missing":
				e = os.Remove(path)
				want = ErrStorage
			case "other row", "bad row":
				if _, e = s.PublishLocal(ctx, project, id, name); e != nil {
					t.Fatal(e)
				}
				want = ErrStorage
				if mode == "other row" {
					mutateFixture(t, s.DB, "UPDATE artifacts SET id='bad'")
				} else {
					mutateFixture(t, s.DB, "UPDATE artifacts SET size='many'")
				}
			}
			if e != nil {
				t.Fatal(e)
			}
			if key, e := s.PublishLocal(ctx, project, id, name); e != want || key != "" {
				t.Fatal(key, e)
			}
		})
	}
}

func TestSurvivorPCMaterialRefused(t *testing.T) {
	f, dir := materialCase(t)
	stageText(t, dir, "a.md", "a")
	stageText(t, dir, "bad.exe", "a")
	for name, names := range map[string][]string{
		"six":     {"a.md", "a.md", "a.md", "a.md", "a.md", "a.md"},
		"invalid": {"bad.exe"},
	} {
		if d, e := pcMaterial(f, "codex", names); e != ErrArguments || d != "" {
			t.Error(name, d, e)
		}
	}
	if d, e := pcMaterial(f, "codex", []string{"absent.md"}); e != ErrStorage || d != "" {
		t.Error("absent", d, e)
	}
	run := &execution{pc: &pcRun{Request: pcRequest{Operation: "codex", Task: "work"}}}
	calls := 0
	adapter := func(context.Context, string, func() error) error { calls++; return nil }
	if e := run.invoke(context.Background(), f, "", func() error { return ErrDenied }, adapter); e != ErrDenied || calls != 0 {
		t.Error("stopped", e, calls)
	}
	run.pc.Request.Operation = "shell"
	if e := run.invoke(context.Background(), f, "", func() error { return nil }, adapter); e != ErrDenied || calls != 0 {
		t.Error("operation", e, calls)
	}
}

// Only the text that the owner prepared for an app is called a request; development input stays reference material.
func TestSurvivorPCMaterialLabel(t *testing.T) {
	for _, op := range []string{"codex", "claude_code", "research"} {
		f, dir := materialCase(t)
		if op != "codex" {
			dir = filepath.Join(filepath.Dir(dir), op)
			if e := os.MkdirAll(dir, 0700); e != nil {
				t.Fatal(e)
			}
		}
		stageText(t, dir, "a.md", "a")
		docs, e := pcMaterial(f, op, []string{"a.md"})
		if e != nil {
			t.Fatal(op, e)
		}
		for _, instruction := range []string{pcBrief, "brief", "summary"} {
			pc := pcRun{Request: pcRequest{Operation: op, Task: `{"instruction":"` + instruction + `","files":["a.md"]}`}, Approval: pcApproval{Material: fmt.Sprintf("%x", sha256.Sum256([]byte(docs)))}}
			text, e := pc.prompt(f)
			if op == "research" && instruction == pcBrief {
				if e == nil {
					t.Error("free text", text)
				}
				continue
			}
			if e != nil || strings.Contains(text, "本人確認済み") != (op == "research" && instruction == "brief") {
				t.Error(op, instruction, text, e)
			}
		}
	}
}

func TestSurvivorBindingRows(t *testing.T) {
	id := strings.Repeat("a", 32)
	cat := catalog.Catalog{Cases: filepath.Join(t.TempDir(), "cases")}
	for name, raw := range map[string]string{
		"json":    "{",
		"project": `{"project":"bad id","draft_id":"` + id + `","state":"review"}`,
		"draft":   `{"project":"one","draft_id":"../","state":"review"}`,
		"state":   `{"project":"one","draft_id":"` + id + `","state":"other"}`,
	} {
		r := BindingReport{}
		if e := r.inspect(cat, []byte(raw)); e != ErrStorage || len(r.Issues) != 0 {
			t.Error(name, r, e)
		}
	}
	good := []byte(`{"project":"one","draft_id":"` + id + `","state":"review"}`)
	for _, r := range []BindingReport{{Bound: 10000}, {Pending: 10000}, {Issues: make([]BindingIssue, 10000)}} {
		if e := r.inspect(cat, good); e != ErrStorage {
			t.Error("limit", e)
		}
	}
	if r := (BindingReport{Bound: 9999}); r.inspect(cat, good) != nil || len(r.Issues) != 1 {
		t.Error("last row", r)
	}
	s := testJournal(t, "DROP TABLE requests;CREATE TABLE requests(project TEXT,key TEXT,fingerprint TEXT,result TEXT)")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := s.CheckBindings(ctx); e == nil {
		t.Error("cancelled")
	}
	s.Path = filepath.Join(t.TempDir(), "absent", "state.sqlite3")
	if _, e := s.CheckBindings(context.Background()); e != ErrStorage {
		t.Error("absent", e)
	}
}

func TestSurvivorUnboundState(t *testing.T) {
	id := strings.Repeat("a", 32)
	fields, e := RegisterInput{"title", "objective", "", "key"}.draft()
	if e != nil {
		t.Fatal(e)
	}
	for mode, want := range map[string]string{"absent": "review", "broken": "review", "pending": "pending", "no task": "review", "other task": "review", "published": "published_unbound"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			cat := catalog.Catalog{Cases: filepath.Join(dir, "cases")}
			if e := os.Mkdir(cat.Cases, 0700); e != nil {
				t.Fatal(e)
			}
			draft := filepath.Join(dir, "inbox", id+".json")
			if mode != "absent" {
				if e := stageDraft(cat.Cases, id, fields); e != nil {
					t.Fatal(e)
				}
			}
			var e error
			switch mode {
			case "broken":
				e = os.WriteFile(draft, []byte("{"), 0600)
			case "no task":
				e = os.Mkdir(filepath.Join(cat.Cases, "case-"+id), 0700)
			case "published", "other task":
				e = publishRegistered(cat, id, "test")
				if e == nil && mode == "other task" {
					e = os.WriteFile(draft, []byte(`{"title":"other","objective":"objective","acceptance":""}`), 0600)
				}
			}
			if e != nil {
				t.Fatal(e)
			}
			if got := unboundState(cat, id); got != want {
				t.Fatal(got)
			}
			if _, e = casestore.ReadDraft(cat.Cases, id); mode == "pending" && e != nil {
				t.Fatal("draft", e)
			}
		})
	}
}
