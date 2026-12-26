package mcp

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestSurvivorConfigParts(t *testing.T) {
	count := 0
	for _, raw := range []string{"[]", `"a"`, ""} {
		if e := exact([]byte(raw), "x", nil, nil); e == nil {
			t.Errorf("exact %q", raw)
		}
		if e := named(map[string]int{}, func([]byte) (int, error) { count++; return 0, nil })([]byte(raw)); e == nil || count != 0 {
			t.Errorf("named %q %v", raw, e)
		}
	}
	if e := exact([]byte("{}"), "x", nil, nil); e != nil {
		t.Error("nothing required", e)
	}
	for raw, ok := range map[string]bool{`{"list":["a","b"]}`: true, `{"list":["a",null]}`: false, `{"list":[""]}`: false, `{"list":["a"`: false} {
		var list []string
		if e := exact([]byte(raw), "x", nil, map[string]any{"list": &list}); (e == nil) != ok {
			t.Error(raw, e)
		}
	}
	for _, c := range [][2]string{{"{", "{}"}, {"{}", "{"}} {
		if b, e := binding([]byte(c[0]), []byte(c[1]), "x"); e != ErrArguments || b != "" {
			t.Error("binding", c, b, e)
		}
	}
}

func TestSurvivorEnrolRefused(t *testing.T) {
	opened := 0
	if e := Enrol(context.Background(), t.TempDir()+`\absent.json`, func(string) error { opened++; return errors.New("stop") }); !errors.Is(e, os.ErrNotExist) || opened != 0 {
		t.Error("no setup", e, opened)
	}
	if e, err := (Approvals{Config: &Config{State: "a\x00"}}).enrolling("127.0.0.1:9"); err == nil || errors.Is(err, ErrEnrolled) || e != nil {
		t.Error("unreadable state", err)
	}
}

// An authenticator that was stored while the page was open is neither replaced nor removed.
func TestSurvivorEnrolKeepsStored(t *testing.T) {
	e := newRemote(t).enrolling()
	if err := os.WriteFile(e.file, []byte("stored"), 0600); err != nil {
		t.Fatal(err)
	}
	w := e.visit("POST", e.digits(), nil)
	select {
	case <-e.end:
	default:
		t.Fatal("still open", w.Code)
	}
	if b, err := os.ReadFile(e.file); err != nil || string(b) != "stored" || e.err == nil {
		t.Fatal(string(b), err, e.err)
	}
}

func TestSurvivorBrowserRefused(t *testing.T) {
	for name, change := range map[string]func(*browserSnapshot){
		"type":     func(p *browserSnapshot) { p.ContentType = "text/html; charset" },
		"kind":     func(p *browserSnapshot) { p.ContentType = "text/plain" },
		"encoding": func(p *browserSnapshot) { p.InnerText = "a\xff" },
	} {
		p := browserPage()
		change(&p)
		if b, e := p.render("example"); e == nil || b != nil {
			t.Error(name, string(b))
		}
	}
	// A site that is not on the list has no address, and neither has this page.
	blank := browserPage()
	blank.URL, blank.FinalURL = "", ""
	if b, e := blank.render("other"); e != ErrDenied || b != nil {
		t.Error("site", string(b), e)
	}
	page := "https://example.com/\n\n"
	pc := &pcRun{Request: pcRequest{Operation: "browser"}}
	for text, ok := range map[string]bool{page + "hello": true, page + strings.Repeat("😀", 30000): true, page + strings.Repeat("a", 30001): false, "https://other.invalid/\n\nhello": false} {
		if name, e := pc.textOutput("id", "example", []byte(text)); (e == nil) != ok || (name == "browser-id.txt") != ok {
			t.Error(len(text), name, e)
		}
	}
	if name, e := pc.textOutput("id", "other", []byte("\n\nhello")); e != ErrArguments || name != "" {
		t.Error("other site", name, e)
	}
}

func TestSurvivorAppAnswer(t *testing.T) {
	id := strings.Repeat("a", 32)
	begin, end := "RESEARCH_BEGIN "+id+"\n", "\nRELAY: READY_FOR_REVIEW "+id
	if b, e := appAnswer(begin+"answer"+end, id); e != nil || b != "answer" {
		t.Fatal(b, e)
	}
	for name, raw := range map[string]string{
		"encoding": begin + "a\xff" + end, "zero": begin + "a\x00" + end, "no begin": "hello\nanswer" + end,
		"one line": "RESEARCH_BEGIN " + id, "two lines": begin + strings.TrimSpace(end), "mark in text": begin + "see " + id + end,
	} {
		if b, e := appAnswer(raw, id); e == nil || b != "" {
			t.Error(name, b)
		}
	}
}

func TestSurvivorAppCollect(t *testing.T) {
	pass := func() error { return nil }
	calls := 0
	reply := func(answer string, err error) appFixture {
		return func(_ context.Context, _, nonce, _ string) (string, error) {
			calls++
			return "RESEARCH_BEGIN " + nonce + "\n" + answer + "\nRELAY: READY_FOR_REVIEW " + nonce, err
		}
	}
	if b, e := reply("x", nil).collect(context.Background(), "browser", "x", pass); e != ErrArguments || b != nil || calls != 0 {
		t.Error("operation", string(b), e)
	}
	if b, e := appFixture(nil).collect(context.Background(), "research", "x", pass); e != ErrArguments || b != nil {
		t.Error("no app", string(b), e)
	}
	// The second app is not asked once the first one failed, even with a usable text.
	for name, ask := range map[string]appFixture{"failed": reply("x", ErrStorage), "empty": reply(" ", nil)} {
		calls = 0
		if b, e := ask.collect(context.Background(), "research", "x", pass); e != ErrOperation || b != nil || calls != 1 {
			t.Error(name, string(b), e, calls)
		}
	}
}

func TestSurvivorDesktopRefused(t *testing.T) {
	id := strings.Repeat("a", 32)
	calls := 0
	ask := appFixture(func(context.Context, string, string, string) (string, error) { calls++; return "", nil })
	w := ResearchWorker{}
	for _, c := range []struct {
		id, op string
		ask    appFixture
	}{{id, "research", nil}, {"../", "research", ask}, {id, "browser", ask}, {id, "codex", ask}} {
		if s, e := w.runAppFixture(context.Background(), pcRun{ID: c.id, Request: pcRequest{Operation: c.op}}, c.ask); e != ErrArguments || s != (WorkerStep{}) || calls != 0 {
			t.Error("app", c.id, c.op, s, e)
		}
	}
	for _, c := range [][2]string{{"../", "browser"}, {id, "research"}} {
		if s, e := w.runBrowserFixture(context.Background(), pcRun{ID: c[0], Request: pcRequest{Operation: c[1]}}, browserPage()); e != ErrArguments || s != (WorkerStep{}) {
			t.Error("browser", c, s, e)
		}
	}
}
