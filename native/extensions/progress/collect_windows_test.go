package progress

import (
	"ai-org/native/internal/allocate"
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/catalog"
	"ai-org/native/internal/editing"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	parentCase = "case-00000000000000000000000000000001"
	workCase   = "case-00000000000000000000000000000002"
	heldCase   = "case-00000000000000000000000000000003"
	secretText = "SECRET-BODY-TEXT"
)

type world struct {
	root string
	now  time.Time
	s    *Source
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func claudeLine(session, id string, at time.Time, cwd string, output int) string {
	return fmt.Sprintf(`{"type":"assistant","cwd":%q,"sessionId":%q,"timestamp":%q,"message":{"id":%q,"model":"m","content":%q,"usage":{"input_tokens":1,"cache_read_input_tokens":10,"cache_creation_input_tokens":100,"output_tokens":%d}}}`+"\n",
		cwd, session, at.UTC().Format(time.RFC3339), id, secretText, output)
}

func newWorld(t *testing.T) *world {
	root := t.TempDir()
	now := time.Date(2026, 3, 10, 15, 0, 0, 0, time.Local)
	w := &world{root: root, now: now}
	cases := filepath.Join(root, "data", "cases")
	for id, v := range map[string][2]string{
		parentCase: {"基盤", "進行中"}, workCase: {"P2-7 作業中の件", "進行中"}, heldCase: {"P2-8 保留の件", "完了"},
	} {
		put(t, filepath.Join(cases, id, "TASK.json"), fmt.Sprintf(`{"schema_version":1,"id":%q,"title":%q,"objective":"o","acceptance":"a","created_at":"2026-03-01"}`, id, v[0]))
		put(t, filepath.Join(cases, id, "STATUS.md"), "# 作業状況\n\n状態: "+v[1]+"\n")
	}
	run := filepath.Join(cases, parentCase, "outputs", "run")
	put(t, filepath.Join(run, "queue.json"), fmt.Sprintf(`[{"item":"P2-7","case":%q,"state":"ready","next":"n"},{"item":"P2-8","case":%q,"state":"user","next":"n"}]`, workCase, heldCase))
	put(t, filepath.Join(run, "turn.json"), fmt.Sprintf(`[{"session":"abcd1234","at":%d,"start":%q,"item":"P2-7","case":%q}]`, now.Add(-time.Minute).Unix(), now.Add(-10*time.Minute).Format("2006-01-02 15:04"), workCase))
	put(t, filepath.Join(run, "runlog.jsonl"), `{"start":"2026-03-10 09:00","end":"09:20","item":"P2-8","summary":"済んだ作業"}`+"\n"+`{"start":"2026-03-09 23:50","end":"00:10","item":"P2-7","summary":"日をまたぐ作業"}`+"\n")
	put(t, filepath.Join(run, "usage.json"), fmt.Sprintf(`{"percent":61,"reset":%d.0}`, now.Add(time.Hour).Unix()))
	put(t, filepath.Join(root, "data", "autopilot", "holds", heldCase+".json"), `{}`)
	repo, side := filepath.Join(root, "repo"), filepath.Join(root, "side")
	put(t, filepath.Join(repo, ".ai-org.json"), fmt.Sprintf(`{"case":%q}`, parentCase))
	put(t, filepath.Join(side, ".ai-org.json"), fmt.Sprintf(`{"case":%q}`, heldCase))
	logs := filepath.Join(root, "projects")
	at := func(h, m int) time.Time { return time.Date(2026, 3, 10, h, m, 0, 0, time.Local) }
	put(t, filepath.Join(logs, "a", "one.jsonl"), claudeLine("one", "m1", at(8, 59), repo, 5)+claudeLine("one", "m2", at(9, 10), repo, 5))
	put(t, filepath.Join(logs, "a", "idle.jsonl"), claudeLine("idle", "m3", at(12, 0), repo, 5))
	put(t, filepath.Join(logs, "b", "side.jsonl"), claudeLine("side", "m4", at(13, 0), filepath.Join(side, "sub"), 5))
	put(t, filepath.Join(logs, "c", "else.jsonl"), claudeLine("else", "m5", at(14, 0), root, 5))
	codex := filepath.Join(root, "codex")
	put(t, filepath.Join(codex, "sessions", "2026", "03", "10", "x.jsonl"),
		fmt.Sprintf(`{"type":"session_meta","timestamp":%q,"payload":{"id":"cx","cwd":%q}}`+"\n", at(10, 0).UTC().Format(time.RFC3339), side)+
			fmt.Sprintf(`{"type":"event_msg","timestamp":%q,"payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":50,"cached_input_tokens":20,"output_tokens":3}}}}`+"\n", at(10, 1).UTC().Format(time.RFC3339)))
	filepath.WalkDir(root, func(p string, _ fs.DirEntry, _ error) error { return os.Chtimes(p, now, now) })
	w.s = &Source{Cases: cases, Claude: logs, Codex: codex, Clean: func(s string) string { return s }, Now: func() time.Time { return now },
		CodexUsage: func() ([]allocate.Usage, error) { return nil, errors.New("none") }}
	return w
}

func snapshot(t *testing.T, root string) string {
	var b strings.Builder
	if err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		fmt.Fprintln(&b, p, info.Size(), info.ModTime())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestReadLinksRecordsWithoutWriting(t *testing.T) {
	w := newWorld(t)
	before := snapshot(t, w.root)
	r, err := w.s.Read()
	if err != nil {
		t.Fatal(err)
	}
	if after := snapshot(t, w.root); after != before {
		t.Fatal("records changed")
	}
	if len(r.Missing) != 0 || len(r.View.Working) != 1 || r.View.Working[0].Title != "作業中の件" || r.View.Working[0].Late {
		t.Fatalf("%+v %v", r.View.Working, r.Missing)
	}
	if len(r.View.Held) != 1 || len(r.View.User) != 0 {
		t.Fatal("a hold comes before the user state")
	}
	want := map[string]string{"one": heldCase, "idle": parentCase, "side": heldCase, "else": "", "cx": heldCase}
	for _, s := range r.Tokens.Sessions {
		if s.Case != want[s.Session] {
			t.Error(s.Session, s.Case)
		}
		useful := "unknown"
		if s.Useful != nil {
			useful = fmt.Sprint(*s.Useful)
		}
		if useful != map[string]string{"one": "true", "idle": "false", "side": "unknown", "else": "unknown", "cx": "unknown"}[s.Session] {
			t.Error(s.Session, useful)
		}
	}
	if len(r.Tokens.Sessions) != len(want) {
		t.Fatal(len(r.Tokens.Sessions))
	}
	if len(r.Phases) != 1 || r.Phases[0].Done != 1 || r.Phases[0].Total != 2 {
		t.Fatalf("%+v", r.Phases)
	}
	if !r.View.Recent[0].End.Equal(time.Date(2026, 3, 10, 9, 20, 0, 0, time.Local)) || !r.View.Recent[1].End.Equal(time.Date(2026, 3, 10, 0, 10, 0, 0, time.Local)) {
		t.Fatalf("%+v", r.View.Recent)
	}
	text := r.Text(true)
	for _, part := range []string{"P2-7 作業中の件", "使用 61%", "Codex　不明", "Antigravity　不明", "案件不明", "推定値", "成果のなかった回（推定）1回"} {
		if !strings.Contains(text, part) {
			t.Error("missing", part)
		}
	}
	if strings.Contains(text, secretText) || strings.Contains(text, w.root) || strings.Contains(text, "case-0") {
		t.Fatal("content, path or ID shown", text)
	}
}

func TestReadShowsDamageAndExpiry(t *testing.T) {
	w := newWorld(t)
	run := filepath.Join(w.s.Cases, parentCase, "outputs", "run")
	put(t, filepath.Join(run, "queue.json"), `[{"item":"P2-7","state":"strange"}]`)
	put(t, filepath.Join(run, "usage.json"), `{"percent":61,"reset":1}`)
	put(t, filepath.Join(w.root, "data", "autopilot", "STOP"), "")
	w.now = w.now.Add(time.Hour)
	w.s.Now = func() time.Time { return w.now }
	r, err := w.s.Read()
	if err != nil {
		t.Fatal(err)
	}
	text := r.Text(false)
	for _, part := range []string{"【停止中】", "Claude　不明", "読めなかった記録：作業予定の内容", "【要確認】30分以上"} {
		if !strings.Contains(text, part) {
			t.Error("missing", part, text)
		}
	}
	os.Remove(filepath.Join(run, "queue.json"))
	if r, err = w.s.Read(); err != nil || !strings.Contains(r.Text(false), "読めなかった記録：作業予定") {
		t.Fatal(err)
	}
}

func TestReadReusesUnchangedLogs(t *testing.T) {
	w := newWorld(t)
	if _, err := w.s.Read(); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(w.s.Claude, "a", "one.jsonl")
	kept := w.s.files[name]
	kept.calls[0].Output = 777 // Visible only when the cache is used.
	r, _ := w.s.Read()
	seen := func(r Report) (n int64) {
		for _, s := range r.Tokens.Sessions {
			if s.Session == "one" {
				n = s.Sum.Output
			}
		}
		return
	}
	if seen(r) != 782 {
		t.Fatal(seen(r))
	}
	f, err := os.OpenFile(name, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(claudeLine("one", "m9", w.now, w.root, 5))
	f.Close()
	if r, _ = w.s.Read(); seen(r) != 15 {
		t.Fatal(seen(r))
	}
}

func TestMatchLeavesAmbiguousSessionsAlone(t *testing.T) {
	repo := t.TempDir()
	put(t, filepath.Join(repo, ".ai-org.json"), fmt.Sprintf(`{"case":%q}`, parentCase))
	now := time.Date(2026, 3, 10, 15, 0, 0, 0, time.Local)
	start := time.Date(2026, 3, 10, 9, 0, 0, 0, time.Local)
	file := func(id string) parsed {
		return parsed{cwd: repo, calls: []Call{{ID: id, Session: id, Agent: "claude", At: start}, {ID: id + "2", Session: id, Agent: "claude", At: start.Add(time.Minute)}}}
	}
	log := []logged{{Start: "2026-03-10 09:00", End: "09:10", Item: "P2-7"}}
	for _, r := range match([]parsed{file("a"), file("b")}, log, nil, map[string]string{"P2-7": workCase}, parentCase, now) {
		if r.Case != parentCase || r.Useful != nil && *r.Useful {
			t.Fatalf("%+v", r)
		}
	}
	if r := match([]parsed{file("a")}, log, nil, map[string]string{"P2-7": workCase}, parentCase, now)[0]; r.Case != workCase || r.Useful == nil || !*r.Useful {
		t.Fatalf("%+v", r)
	}
}

func own(t *testing.T, w *world, id, agent string) {
	t.Helper()
	store, err := casestore.Open(w.s.Cases, id)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err = editing.New(store).Acquire(agent); err != nil {
		t.Fatal(err)
	}
}

func TestReadShowsEditRights(t *testing.T) {
	w := newWorld(t)
	own(t, w, heldCase, "Codex 0a1b2c3d")
	own(t, w, parentCase, "Claude Code abcd1234") // The session with the turn.
	logs := filepath.Join(w.s.Claude, "z")
	real := time.Now()
	w.s.Now = func() time.Time { return real.Add(50 * time.Minute) }
	// Another session of the same case must not refresh the contact.
	put(t, filepath.Join(logs, "other.jsonl"), claudeLine("other", "z1", real.Add(49*time.Minute), filepath.Join(w.root, "side"), 1))
	r, err := w.s.Read()
	if err != nil {
		t.Fatal(err)
	}
	find := func() Work {
		t.Helper()
		for _, x := range r.View.Working {
			if x.Case == parentCase {
				t.Fatal("one session shown twice")
			}
			if x.Case == heldCase {
				return x
			}
		}
		t.Fatalf("edit right not shown: %+v", r.View.Working)
		return Work{}
	}
	if x := find(); x.Listed || !x.Late || !x.Last.IsZero() || !strings.Contains(r.Text(false), "最後の連絡は不明") || !strings.Contains(r.Text(false), "AIが残した作業開始の記録から表示しています。途中で止まると、作業していなくても残ることがあります。") {
		t.Fatalf("%+v", x)
	}
	put(t, filepath.Join(logs, "own.jsonl"), claudeLine("0a1b2c3d-1", "z2", real.Add(48*time.Minute), w.root, 1))
	if r, err = w.s.Read(); err != nil {
		t.Fatal(err)
	}
	if x := find(); x.Late || x.Last.IsZero() {
		t.Fatalf("%+v", x)
	}
	if got := r.Stages[heldCase]; got != "完了" {
		t.Fatal("stage", got)
	}
}

func TestReadShowsEveryStop(t *testing.T) {
	const loose = "case-00000000000000000000000000000004"
	w := newWorld(t)
	put(t, filepath.Join(w.s.Cases, loose, "TASK.json"), fmt.Sprintf(`{"schema_version":1,"id":%q,"title":"表にない件","objective":"o","acceptance":"a","created_at":"2026-03-01"}`, loose))
	put(t, filepath.Join(w.s.Cases, loose, "relay", "STOP"), "")
	read := func() Report {
		t.Helper()
		r, err := w.s.Read()
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := read()
	if r.View.Stopped || len(r.View.Held) != 2 || !strings.Contains(r.Text(false), "・表にない件") {
		t.Fatalf("%+v", r.View.Held)
	}
	store, err := casestore.Open(w.s.Cases, workCase)
	if err != nil {
		t.Fatal(err)
	}
	m := editing.New(store)
	_, err = m.RequestPause()
	store.Close()
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(w.s.Cases, parentCase, "outputs", "run", "turn.json"), "[]")
	queue := filepath.Join(w.s.Cases, parentCase, "outputs", "run", "queue.json")
	kept, _ := os.ReadFile(queue)
	put(t, queue, fmt.Sprintf(`[{"item":"P2-7","case":%q,"state":"strange"}]`, workCase))
	if r = read(); len(r.View.Held) != 2 || len(r.Missing) != 1 {
		t.Fatalf("a damaged list hides a hold: %+v", r.View.Held)
	}
	put(t, queue, string(kept))
	if r = read(); len(r.View.Held) != 3 || len(r.View.Ready) != 0 {
		t.Fatalf("%+v", r.View)
	}
	stop := filepath.Join(w.s.Cases, parentCase, "relay", "STOP")
	put(t, stop, "")
	if !read().View.Stopped {
		t.Fatal("stop of the parent not shown")
	}
	os.Remove(stop)
	put(t, filepath.Join(w.root, "data", "autopilot", "holds", parentCase+".json"), "{}")
	if !read().View.Stopped {
		t.Fatal("hold of the parent not shown")
	}
}

func TestWindowKeepsTheRealStart(t *testing.T) {
	first := time.Date(2026, 3, 4, 0, 0, 0, 0, time.Local)
	call := func(id, session string, at time.Time, read int64) Call {
		return Call{ID: id, Session: session, Agent: "claude", At: at, CacheRead: read}
	}
	calls := []Call{call("1", "s", first.Add(-time.Hour), 7), call("2", "s", first.Add(time.Hour), 90), call("3", "old", first.Add(-time.Hour), 5),
		call("1", "copy", first.Add(2*time.Hour), 7)}
	got, err := window(calls, []Run{{Session: "s", Case: "c"}}, first)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Days) != 1 || got.Days[0].Sessions != 0 || got.Days[0].Sum.CacheRead != 90 || len(got.Sessions) != 1 || got.Sessions[0].First != 7 || !got.Sessions[0].Start.Equal(first.Add(-time.Hour)) {
		t.Fatalf("%+v", got)
	}
	if len(got.Cases) != 1 || got.Cases[0].Sum.CacheRead != 90 {
		t.Fatalf("%+v", got.Cases)
	}
}

func TestReadReportsUnreadableLines(t *testing.T) {
	w := newWorld(t)
	name := filepath.Join(w.s.Claude, "a", "bad.jsonl")
	put(t, name, "{\n")
	if r, _ := w.s.Read(); len(r.Missing) != 0 {
		t.Fatal("an unfinished line is normal", r.Missing)
	}
	put(t, name, "{\n{\n")
	if r, _ := w.s.Read(); len(r.Missing) != 1 {
		t.Fatal(r.Missing)
	}
}

func TestPhasesLeaveOutCancelledAndMoved(t *testing.T) {
	got := phases([]catalog.BoardRow{
		{Title: "P1-1 a", Label: "完了"}, {Title: "P1-2 b", Label: "開発完了"}, {Title: "P1-3 c", Label: "進行中"},
		{Title: "P1-4 d", Label: "中止"}, {Title: "P1-5 e", Label: "再評価待ち"}, {Title: "P5-1 f", Label: "再評価待ち"},
	})
	if want := []Phase{{"Phase 1", 2, 3}, {"Phase 5", 0, 1}}; !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestPhasesCountTheChildCaseOfARepeatedNumber(t *testing.T) {
	helper, child := catalog.BoardRow{Parent: "project:x", Title: "x P1-1 helper", Label: "開始待ち"}, catalog.BoardRow{Parent: "case-a", Title: "中 P1-1 a", Label: "完了"}
	for _, rows := range [][]catalog.BoardRow{{helper, child}, {child, helper}} {
		if got := phases(rows); !slices.Equal(got, []Phase{{"Phase 1", 1, 1}}) {
			t.Fatal(got)
		}
	}
	if got := phases([]catalog.BoardRow{helper, helper}); !slices.Equal(got, []Phase{{"Phase 1", 0, 1}}) {
		t.Fatal(got)
	}
}

func TestReadJoinsASplitCodexSession(t *testing.T) {
	w := newWorld(t)
	day := filepath.Join(w.s.Codex, "sessions", "2026", "03", "10")
	at := time.Date(2026, 3, 10, 11, 0, 0, 0, time.Local).UTC().Format(time.RFC3339)
	put(t, filepath.Join(day, "y.jsonl"), fmt.Sprintf(`{"type":"session_meta","timestamp":%q,"payload":{"id":"cx"}}`+"\n", at)+
		fmt.Sprintf(`{"type":"event_msg","timestamp":%q,"payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":80,"cached_input_tokens":40,"output_tokens":7},"last_token_usage":{"input_tokens":30,"cached_input_tokens":20,"output_tokens":4}}}}`+"\n", at))
	r, err := w.s.Read()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range r.Tokens.Sessions {
		if s.Session == "cx" {
			if s.Sum.Input != 40 || s.Sum.CacheRead != 40 || s.Sum.Output != 7 {
				t.Fatalf("%+v", s)
			}
			return
		}
	}
	t.Fatal("session not shown")
}

func TestStopStillShowsRightsAndUnreadableRecords(t *testing.T) {
	w := newWorld(t)
	own(t, w, heldCase, "Codex 0a1b2c3d")
	put(t, filepath.Join(w.s.Cases, workCase, ".editing", "owner.json"), "{broken")
	put(t, filepath.Join(w.root, "data", "autopilot", "STOP"), "")
	r, err := w.s.Read()
	if err != nil {
		t.Fatal(err)
	}
	text := r.Text(false)
	listed := 0
	for _, x := range r.View.Working {
		if x.Listed {
			listed++
		}
	}
	if n := strings.Count(text, "作業開始の記録から表示"); listed == 0 || n == 0 || n != len(r.View.Working)-listed {
		t.Error("note on the wrong rows", listed, n)
	}
	for _, part := range []string{"【停止中】", "Codex 0a1b2c3d", "AIが残した作業開始の記録から表示しています。途中で止まると、作業していなくても残ることがあります。", "読めなかった記録：作業開始の記録の一部"} {
		if !strings.Contains(text, part) {
			t.Error("missing", part)
		}
	}
}
