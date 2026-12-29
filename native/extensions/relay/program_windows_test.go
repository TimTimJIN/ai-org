package relay

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

const relayCase = "case-0000000000000000000000000000000a"

type fakeRelay struct {
	*Program
	t       *testing.T
	cases   string
	prompts []string // "side: text", in the order of sending.
	replies map[string][]string
	during  func(side string, ctx context.Context) error
}

// newRelay has two agents that answer from a script. "{id}" is the relay-id.
func newRelay(t *testing.T, claude, codex []string) *fakeRelay {
	t.Helper()
	cases := filepath.Join(t.TempDir(), "cases")
	dir := filepath.Join(cases, relayCase)
	put := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	put("TASK.json", `{"id":"`+relayCase+`","title":"t","created_at":"t","objective":"o","acceptance":"a","schema_version":1}`)
	put("ROLES.json", `{"case_id":"`+relayCase+`","plan":"claude-implements","implementer":"Claude Code","reviewer":"Codex","alternate":true,"schema_version":1}`)
	f := &fakeRelay{t: t, cases: cases, replies: map[string][]string{claudeSide: claude, codexSide: codex}}
	exe, _ := os.Executable()
	sides := map[string]*CLI{}
	for _, side := range []string{claudeSide, codexSide} {
		sides[side] = &CLI{Side: side, Program: exe, Project: t.TempDir(), Exited: func(error) bool { return false },
			Run: func(ctx context.Context, _ string, argv, _ []string, input string, out, _ io.Writer) error {
				f.prompts = append(f.prompts, side+": "+input)
				if f.during != nil {
					if err := f.during(side, ctx); err != nil {
						return err
					}
				}
				if len(f.replies[side]) == 0 {
					return errors.New("unexpected message to " + side)
				}
				id, _, _ := strings.Cut(strings.TrimPrefix(input, "relay-id: "), "\n")
				reply := strings.ReplaceAll(f.replies[side][0], "{id}", id)
				f.replies[side] = f.replies[side][1:]
				if side == codexSide {
					return os.WriteFile(argv[slices.Index(argv, "-o")+1], []byte(reply), 0600)
				}
				return json.NewEncoder(out).Encode(map[string]any{"result": reply, "session_id": "s", "usage": map[string]int{"input_tokens": 3}})
			}}
	}
	f.Program = &Program{Cases: cases, Case: relayCase, Project: sides[claudeSide].Project, Sides: sides, Rounds: 1, MaxReviews: 4, MaxInputChars: 50000,
		Limit: time.Hour, Turn: time.Minute, Head: func() string { return "base123" }, Out: io.Discard, poll: 20 * time.Millisecond,
		Changed: func() error { return nil }, Tool: func(string) string { return "ai-org" }, Finish: func(string) string { return "ai-org finish" }}
	return f
}

func (f *fakeRelay) manager(do func(*editing.Manager)) {
	f.t.Helper()
	store, err := casestore.Open(f.cases, relayCase)
	if err != nil {
		f.t.Fatal(err)
	}
	defer store.Close()
	do(editing.New(store))
}

func (f *fakeRelay) implementer() (name string) {
	f.manager(func(m *editing.Manager) {
		p, err := m.Plan()
		if err != nil || p.Warning != "" {
			f.t.Fatal(p, err)
		}
		name = p.Implementer
	})
	return
}

func (f *fakeRelay) exists(name string) bool {
	_, err := os.Stat(filepath.Join(f.cases, relayCase, "relay", name))
	return err == nil
}

func (f *fakeRelay) kinds() (kinds []string) {
	b, err := os.ReadFile(filepath.Join(f.folder, "events.jsonl"))
	if err != nil {
		f.t.Fatal(err)
	}
	for _, line := range bytes.Split(bytes.TrimSpace(b), []byte("\n")) {
		var e struct{ Kind string }
		if err = json.Unmarshal(line, &e); err != nil {
			f.t.Fatal(err)
		}
		kinds = append(kinds, e.Kind)
	}
	return
}

func TestProgramFixThenApprove(t *testing.T) {
	f := newRelay(t, []string{"実装した\nRELAY: READY_FOR_REVIEW {id}", "直した\n**RELAY: READY_FOR_REVIEW {id}**"},
		[]string{"ここが違う\nRELAY: CHANGES_REQUESTED {id}", "よい\nRELAY: APPROVED"})
	if err := f.Run(t.Context(), " 機能を足す\n"); err != nil {
		t.Fatal(err)
	}
	if len(f.prompts) != 4 || f.implementer() != "Codex" || f.exists("RUNNING") || f.exists("STOP") {
		t.Fatal(len(f.prompts), f.implementer())
	}
	for i, want := range [][]string{
		{"claude-code: relay-id: " + f.run + "-1-", "機能を足す", `--agent "Claude Code relay ` + f.run + `"`, "ai-org finish --token-file"},
		{"codex: ", "<<<\n実装した\n>>>", "git diff base123..HEAD", "レビュー担当"},
		{"claude-code: ", "<<<\nここが違う\n>>>", "重大な指摘を直し、同じ種類の穴"},
		{"codex: ", "直した"},
	} {
		for _, w := range want {
			if !strings.Contains(f.prompts[i], w) {
				t.Errorf("message %d lacks %s", i, w)
			}
		}
		id := regexp.MustCompile(`relay-id: (\S+)`).FindStringSubmatch(f.prompts[i])[1]
		if !regexp.MustCompile(`^\d{8}-\d{6}-[0-9a-f]{4}-\d-[0-9a-f]{6}$`).MatchString(id) || !strings.HasSuffix(f.prompts[i], "\n\nrelay-id: "+id) || strings.Contains(f.prompts[i], "--turn-done") {
			t.Error("message", i, id)
		}
	}
	// Only a review has no limit, and it is asked for everything at once.
	for i, prompt := range f.prompts {
		review := i%2 == 1
		if strings.Contains(prompt, reviewAll) != review || strings.Contains(prompt, "500字以内") == review || strings.Contains(prompt, "字数と件数の上限はない") != review {
			t.Error("message", i, "asks for the wrong length")
		}
	}
	if strings.Contains(f.prompts[1], "READY_FOR_REVIEW") {
		t.Error("the closing mark was passed on")
	}
	got := strings.Join(f.kinds(), " ")
	if got != "start round route send cli_usage reply route send reply route send cli_usage reply route send reply route turn done" {
		t.Error(got)
	}
	b, _ := os.ReadFile(filepath.Join(f.folder, "transcript.md"))
	if !strings.Contains(string(b), "## ← 返答 Codex（") || !strings.Contains(string(b), "ここが違う") {
		t.Error("transcript")
	}
	if b, _ = os.ReadFile(filepath.Join(f.folder, "events.jsonl")); !strings.Contains(string(b), "次の実装担当は Codex") || !strings.Contains(f.prompts[0], `\scratchpad\ai-org-`) {
		t.Error("the swap or the place of the token is not told")
	}
	if f.Run(t.Context(), "x") == nil || len(f.prompts) != 4 {
		t.Error("used twice")
	}
}

// A review comes first, and each request after it opens a new conversation.
func TestProgramReviewFirst(t *testing.T) {
	const changes, approved = "ここが違う\n指摘の件数: ２\nRELAY: CHANGES_REQUESTED {id}", "よい\nRELAY: APPROVED {id}"
	begin := func(claude, codex []string) (*fakeRelay, *bytes.Buffer) {
		f, out := newRelay(t, claude, codex), &bytes.Buffer{}
		f.Base, f.Report, f.Out = "start1", "元の報告", out
		return f, out
	}
	f, out := begin(nil, []string{"長い本文\n指摘の件数: 0\nRELAY: APPROVED {id}"})
	if err := f.Run(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if len(f.prompts) != 1 || f.implementer() != "Codex" || out.String() != "[ai-org relay] レビュー（Codex）：APPROVED　指摘の件数：0\n" {
		t.Fatal(f.prompts, f.implementer(), out)
	}
	has := func(prompt string, want bool, texts ...string) {
		t.Helper()
		for _, text := range texts {
			if strings.Contains(prompt, text) != want {
				t.Errorf("%q: %v", text, !want)
			}
		}
	}
	has(f.prompts[0], true, "codex: ", "元の報告", "git diff start1..HEAD", reviewAll, countRule)
	has(f.prompts[0], false, recheck)
	if kinds := strings.Join(f.kinds(), " "); kinds != "start round route send reply review route turn done" {
		t.Error(kinds)
	}

	f, out = begin([]string{"質問\nRELAY: CONSULT {id}", "直した\nRELAY: READY_FOR_REVIEW {id}"}, []string{changes, approved})
	f.KeepRoles = true
	f.Sides[codexSide].session = "old"
	var resumed []bool
	for _, side := range f.Sides {
		send := side.Run
		side.Run = func(ctx context.Context, dir string, argv, env []string, input string, out, problems io.Writer) error {
			resumed = append(resumed, slices.Contains(argv, "--resume") || slices.Contains(argv, "resume"))
			return send(ctx, dir, argv, env, input, out, problems)
		}
	}
	if err := f.Run(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	// Only the declined question goes on in its conversation, which holds the claim.
	if len(f.prompts) != 4 || !slices.Equal(resumed, []bool{false, false, true, false}) || f.implementer() != "Claude Code" {
		t.Fatal(len(f.prompts), resumed, f.implementer())
	}
	has(f.prompts[1], true, "claude-code: ", "ここが違う", "元の報告", "git diff start1..HEAD", "担当は入れ替えない")
	has(f.prompts[1], false, "担当を入れ替える")
	has(f.prompts[2], true, "断られました", "ここが違う")
	has(f.prompts[2], false, "元の報告")
	has(f.prompts[3], true, "直した", "元の報告", "ここが違う", recheck, countRule)
	has(out.String(), true, "CHANGES_REQUESTED　指摘の件数：2\n", "APPROVED　指摘の件数：不明\n")
	has(out.String(), false, "ここが違う")

	for name, x := range map[string]struct {
		set  func(*fakeRelay)
		text string
		sent int
	}{
		"limit": {func(f *fakeRelay) { f.MaxReviews = 1 }, "上限（1 回）", 1},
		"chars": {func(f *fakeRelay) { f.MaxInputChars = 100 }, "累積入力", 0},
		"time":  {func(f *fakeRelay) { f.Limit = time.Nanosecond }, "時間の上限", 0},
		"stop":  {func(f *fakeRelay) { SetStop(f.cases, relayCase, true) }, "停止ファイル", 0},
		"stopped": {func(f *fakeRelay) {
			f.during = func(string, context.Context) error { return SetStop(f.cases, relayCase, true) }
		}, "停止ファイル", 1},
		"claimed": {func(f *fakeRelay) { f.manager(func(m *editing.Manager) { m.Acquire("別の会話") }) }, "別の会話", 0},
		"pending": {func(f *fakeRelay) {
			os.MkdirAll(filepath.Join(f.cases, relayCase, "relay"), 0700)
			os.WriteFile(filepath.Join(f.cases, relayCase, "relay", "PENDING"), nil, 0600)
		}, "未確認", 0},
	} {
		f, _ := begin(nil, []string{changes})
		x.set(f)
		if err := f.Run(t.Context(), ""); err == nil || !strings.Contains(err.Error(), x.text) || len(f.prompts) != x.sent || f.implementer() != "Claude Code" || f.exists("RUNNING") {
			t.Error(name, err, len(f.prompts))
		}
	}
	for i, set := range []func(*Program){
		func(p *Program) { p.Base = "" }, func(p *Program) { p.Report = " " }, func(p *Program) { p.Report = "\xff" }, func(p *Program) { p.Rounds = 2 },
		func(p *Program) { p.Changed = nil },
	} {
		f, _ := begin(nil, nil)
		set(f.Program)
		if err := f.Run(t.Context(), ""); err == nil || !strings.Contains(err.Error(), "設定が不正") || f.exists("") {
			t.Error(i, err)
		}
	}
	f, _ = begin(nil, nil)
	if err := f.Run(t.Context(), "x"); err == nil || f.exists("") {
		t.Error("took a task as well")
	}
}

// The claim has to be back before a new conversation, and only the one that
// holds it may go on.
func TestProgramReviewFirstClaims(t *testing.T) {
	const changes, question = "b\nRELAY: CHANGES_REQUESTED {id}", "質問\nRELAY: CONSULT {id}"
	const ready, approved = "a\nRELAY: READY_FOR_REVIEW {id}", "よい\nRELAY: APPROVED {id}"
	claim := func(f *fakeRelay, by, name string) {
		f.during = func(side string, _ context.Context) error {
			if side == by {
				f.manager(func(m *editing.Manager) { m.Acquire(name) })
			}
			return nil
		}
	}
	lose := func(f *fakeRelay, side string) {
		send := f.Sides[side].Run
		f.Sides[side].Run = func(ctx context.Context, dir string, argv, env []string, input string, out, problems io.Writer) error {
			var b bytes.Buffer
			err := send(ctx, dir, argv, env, input, &b, problems)
			out.Write(bytes.ReplaceAll(b.Bytes(), []byte(`"session_id":"s"`), []byte(`"session_id":""`)))
			return err
		}
	}
	for name, x := range map[string]struct {
		claude, codex []string
		set           func(*fakeRelay)
		text          string
		sent          int
	}{
		"fixer keeps it":       {[]string{ready}, []string{changes}, func(f *fakeRelay) { claim(f, claudeSide, "Claude Code relay x") }, "Claude Code relay x が編集権を持ったまま", 2},
		"another takes it":     {nil, []string{changes}, func(f *fakeRelay) { claim(f, codexSide, "別の会話") }, "別の会話 が編集権を持ったまま", 1},
		"fixer cannot go on":   {[]string{question}, []string{changes}, func(f *fakeRelay) { lose(f, claudeSide) }, "会話ID", 2},
		"reviewer cannot, too": {nil, []string{question}, func(f *fakeRelay) {}, "会話ID", 1},
	} {
		f := newRelay(t, x.claude, x.codex)
		f.Base, f.Report = "start1", "元の報告"
		x.set(f)
		if err := f.Run(t.Context(), ""); err == nil || !strings.Contains(err.Error(), x.text) || len(f.prompts) != x.sent || f.exists("RUNNING") || f.exists("STOP") {
			t.Error(name, err, len(f.prompts))
		}
	}

	f := newRelay(t, []string{question, ready}, []string{changes, approved})
	f.Base, f.Report, f.KeepRoles = "start1", "元の報告", true
	token := ""
	f.during = func(side string, _ context.Context) error {
		if side == claudeSide {
			f.manager(func(m *editing.Manager) {
				var err error
				if token == "" {
					token, err = m.Acquire("Claude Code relay x")
				} else {
					err = m.Release(token)
				}
				if err != nil {
					t.Error(err)
				}
			})
		}
		return nil
	}
	if err := f.Run(t.Context(), ""); err != nil || len(f.prompts) != 4 {
		t.Error(err, len(f.prompts))
	}
}

// Every review is of a change, also after a fix that undid it.
func TestProgramReviewFirstChecksEveryReview(t *testing.T) {
	const changes, ready = "b\nRELAY: CHANGES_REQUESTED {id}", "取り消した\nRELAY: READY_FOR_REVIEW {id}"
	for name, x := range map[string]struct {
		claude, codex []string
		fine, sent    int
	}{
		"first":    {nil, nil, 0, 0},
		"undone":   {[]string{ready}, []string{changes}, 1, 2},
		"declined": {nil, []string{"質問\nRELAY: CONSULT {id}"}, 1, 1},
	} {
		f := newRelay(t, x.claude, x.codex)
		f.Base, f.Report = "start1", "元の報告"
		f.Changed = func() error {
			if x.fine == 0 {
				return errors.New("変更がありません。")
			}
			x.fine--
			return nil
		}
		// Codex names its conversation, so the declined question can go on.
		send := f.Sides[codexSide].Run
		f.Sides[codexSide].Run = func(ctx context.Context, dir string, argv, env []string, input string, out, problems io.Writer) error {
			io.WriteString(out, `{"type":"thread.started","thread_id":"c"}`+"\n")
			return send(ctx, dir, argv, env, input, out, problems)
		}
		if err := f.Run(t.Context(), ""); err == nil || !strings.Contains(err.Error(), "変更がありません") || len(f.prompts) != x.sent || f.implementer() != "Claude Code" {
			t.Error(name, err, len(f.prompts))
		}
	}
}

// Without findings the fixer would get an ordinary task, without a report the
// reviewer nothing to go by.
func TestProgramReviewFirstPassesOnNothingEmpty(t *testing.T) {
	const changes, ready = "RELAY: CHANGES_REQUESTED {id}", "RELAY: READY_FOR_REVIEW {id}"
	for _, reply := range []string{changes, "\n \n**" + changes + "**", "指摘の件数: 2\n" + changes, "指摘の件数: ２\r\n\r\n`" + changes + "`",
		"```\nrelay-id: {id}\n```\n---\n" + changes, "指摘の件数: **2**\n" + changes, "\u3000指摘の件数: 2\n" + changes, "- 指摘の件数: 2\n" + changes} {
		f := newRelay(t, nil, []string{reply})
		f.Base, f.Report = "start1", "元の報告"
		if err := f.Run(t.Context(), ""); err == nil || !strings.Contains(err.Error(), "Codex の返答に指摘の本文がない") || len(f.prompts) != 1 {
			t.Errorf("%q %v %d", reply, err, len(f.prompts))
		}
	}
	for _, reply := range []string{ready, "\n**" + ready + "**"} {
		f := newRelay(t, []string{reply}, []string{"b\n" + changes})
		f.Base, f.Report = "start1", "元の報告"
		if err := f.Run(t.Context(), ""); err == nil || !strings.Contains(err.Error(), "Claude Code の返答に報告の本文がない") || len(f.prompts) != 2 {
			t.Errorf("%q %v %d", reply, err, len(f.prompts))
		}
	}
	f := newRelay(t, []string{"済\n" + ready}, []string{"a.py:3\n" + changes, "RELAY: APPROVED {id}"})
	f.Base, f.Report = "start1", "元の報告"
	if err := f.Run(t.Context(), ""); err != nil || len(f.prompts) != 3 {
		t.Error(err, len(f.prompts))
	}
}

func TestProgramKeepsRoles(t *testing.T) {
	for _, held := range []bool{false, true} {
		f := newRelay(t, []string{"a\nRELAY: READY_FOR_REVIEW {id}"}, []string{"b\nRELAY: APPROVED {id}"})
		f.KeepRoles = true
		if held {
			f.during = func(side string, _ context.Context) error {
				if side == claudeSide {
					f.manager(func(m *editing.Manager) { m.Acquire("Claude Code relay x") })
				}
				return nil
			}
		}
		err := f.Run(t.Context(), "x")
		if f.implementer() != "Claude Code" || held != (err != nil) || held && !strings.Contains(err.Error(), "持ったまま") {
			t.Error(held, err)
		}
	}
}

func TestFindings(t *testing.T) {
	for text, want := range map[string]any{"指摘の件数: 3": 3, "**指摘の件数：１２件**": 12, "指摘の件数: 1\r\nx\r\n`指摘の件数: 0`\r\n": 0,
		"指摘の件数: <数>": nil, "本文に 指摘の件数: 3": nil, "": nil} {
		if got := findings(text); got != want {
			t.Error(text, got)
		}
	}
}

// The same table as test_lines_the_relay_asks_for in Python.
func TestRelayLines(t *testing.T) {
	for _, x := range []struct {
		text  string
		count any
		body  bool
	}{
		{"指摘の件数: **2**", 2, false},
		{"\u3000指摘の件数: 2", 2, false},
		{"- 指摘の件数: 2", 2, false},
		{"1. **指摘の件数**： `２` 件。", 2, false},
		{"## 指摘の件数 : 12件", 12, false},
		{"> * __指摘の件数:__ 2\\", 2, false},
		{"・指摘の件数：\u00a0２\u3000", 2, false},
		{"「指摘の件数: 2」", 2, false},
		{"| 指摘の件数: 2 |", 2, false},
		{"\u200b指摘の件数: 2\ufeff", 2, false},
		{"```text\n指摘の件数: 2\n```", 2, false},
		{"- RELAY: **CHANGES_REQUESTED** x-1", nil, false},
		{"\u3000**RELAY:** CHANGES\\_REQUESTED `x-1`", nil, false},
		{"「ＲＥＬＡＹ： CHANGES_REQUESTED」", nil, false},
		{"1) RELAY: CHANGES_REQUESTED relay-id: x-1", nil, false},
		{"- relay-id: **x-1**", nil, false},
		{"\u3000relay\u2011id： `x-1`", nil, false},
		{"**Relay-ID**: x-1", nil, false},
		{"***\n- \n\u3000", nil, false},
		{"指摘の件数: 2 a.py:3 が違う", nil, true},
		{"指摘の件数: 2（a.py:3）", nil, true},
		{"- 指摘の件数: 1/2", nil, true},
		{"本文に 指摘の件数: 3", nil, true},
		{"指摘の件数: 2\n- a.py:3", 2, true},
		{"- RELAY: CHANGES_REQUESTED x-1 a.py:3 が違う", nil, true},
		{"relay-id: x-1 の扱いが違う", nil, true},
		{"relay-id の扱いが違う", nil, true},
		{"```a.py```", nil, true},
		{"①", nil, true},
		{"2件", nil, true},
		{"RELAY: CHANGES_REQUESTED x-1 " + strings.Repeat("-", 3000), nil, false},
		{"RELAY: CHANGES_REQUESTED " + strings.Repeat("-", 3000) + " 違う", nil, true},
		{strings.Repeat("relay-id: x-1 ", 300) + "違う", nil, true},
		{"RELAY: CHANGES_REQUESTED x-1 (指摘の件数: 2)", nil, false},
		{"指摘の件数: 2 / RELAY: CHANGES_REQUESTED x-1", nil, false},
		{"relay-id: x-1、指摘の件数: 2件", nil, false},
		{"RELAY: CHANGES_REQUESTED x-1 (指摘の件数: 2) a.py:3", nil, true},
	} {
		for _, text := range []string{x.text, strings.ReplaceAll(x.text, "\n", "\r\n")} {
			if n, b := findings(text), hasBody(text); n != x.count || b != x.body {
				t.Errorf("%q %v %v", text, n, b)
			}
		}
	}
}

func TestProgramRoundsAlternate(t *testing.T) {
	f := newRelay(t, []string{"a\nRELAY: READY_FOR_REVIEW {id}", "b\nRELAY: APPROVED {id}"}, []string{"c\nRELAY: APPROVED {id}", "d\nRELAY: READY_FOR_REVIEW {id}"})
	f.Rounds, f.poll = 2, 0 // As in use.
	if err := f.Run(t.Context(), "一つ目"); err != nil {
		t.Fatal(err)
	}
	if f.implementer() != "Claude Code" || len(f.prompts) != 4 || !strings.Contains(f.prompts[2], NextTask) || !strings.Contains(f.prompts[2], "## 前のラウンド\nラウンド 1：Claude Code が実装し") {
		t.Fatal(f.prompts[2:])
	}
}

func TestProgramStops(t *testing.T) {
	ready, changes := "a\nRELAY: READY_FOR_REVIEW {id}", "b\nRELAY: CHANGES_REQUESTED {id}"
	hold := func(f *fakeRelay) {
		f.during = func(side string, _ context.Context) error {
			if side == claudeSide {
				f.manager(func(m *editing.Manager) {
					if _, err := m.Acquire("Claude Code relay x"); err != nil {
						t.Error(err)
					}
				})
			}
			return nil
		}
	}
	for _, x := range []struct {
		name          string
		claude, codex []string
		set           func(*fakeRelay)
		kind, text    string
		sent          int
		stop          bool
	}{
		{"blocked", []string{"x\nRELAY: BLOCKED {id}"}, nil, nil, "blocked", "進められない", 1, false},
		{"no mark", []string{"印なし"}, nil, nil, "error", "終わりの印", 1, false},
		{"old reply", []string{"x\nRELAY: READY_FOR_REVIEW 20260101-000000-abcd-1-aaaaaa"}, nil, nil, "error", "印", 1, false},
		{"wrong mark", []string{"x\nRELAY: APPROVED {id}"}, nil, nil, "error", "想定外", 1, false},
		{"replan", []string{"x\nRELAY: REPLAN {id}"}, nil, nil, "error", "やり直し", 1, false},
		{"review limit", []string{ready, ready}, []string{changes, changes}, func(f *fakeRelay) { f.MaxReviews = 2 }, "error", "上限（2 回）", 4, false},
		{"consult loop", slices.Repeat([]string{"q\nRELAY: CONSULT {id}"}, 30), nil, func(f *fakeRelay) { f.MaxInputChars = 1 << 20 }, "error", "20 通", 20, false},
		{"claim kept", []string{ready}, []string{"b\nRELAY: APPROVED {id}"}, hold, "error", "持ったまま", 2, false},
		{"input limit", nil, nil, func(f *fakeRelay) { f.MaxInputChars = 100 }, "error", "累積入力", 0, false},
		{"lost reply", nil, nil, nil, "error", "unexpected message", 1, true},
		{"plan changed", []string{ready}, []string{"b\nRELAY: APPROVED {id}"}, func(f *fakeRelay) {
			f.during = func(side string, _ context.Context) error {
				if side == codexSide {
					p := filepath.Join(f.cases, relayCase, "ROLES.json")
					b, _ := os.ReadFile(p)
					return os.WriteFile(p, append(b, ' '), 0600)
				}
				return nil
			}
		}, "error", "ラウンド開始後", 2, false},
		{"mark of another", nil, nil, func(f *fakeRelay) {
			os.MkdirAll(filepath.Join(f.cases, relayCase, "relay"), 0700)
			os.WriteFile(filepath.Join(f.cases, relayCase, "relay", "RUNNING"), []byte("{}"), 0600)
		}, "error", "別の中継", 0, false},
		{"pending", nil, nil, func(f *fakeRelay) {
			os.MkdirAll(filepath.Join(f.cases, relayCase, "relay"), 0700)
			os.WriteFile(filepath.Join(f.cases, relayCase, "relay", "PENDING"), nil, 0600)
		}, "user_stop", "未確認", 0, false},
	} {
		t.Run(x.name, func(t *testing.T) {
			f := newRelay(t, x.claude, x.codex)
			if x.set != nil {
				x.set(f)
			}
			err := f.Run(t.Context(), "x")
			if err == nil || !strings.Contains(err.Error(), x.text) || Classify(err) != x.kind || len(f.prompts) != x.sent || f.exists("STOP") != x.stop {
				t.Fatal(err, len(f.prompts), f.exists("STOP"))
			}
			if f.implementer() != "Claude Code" || f.exists("RUNNING") != (x.name == "mark of another") {
				t.Fatal("swapped or left its mark")
			}
			if x.stop { // Nothing is sent again until a person has looked.
				id := regexp.MustCompile(`relay-id: (\S+)`).FindStringSubmatch(f.prompts[0])[1]
				if b, _ := os.ReadFile(filepath.Join(f.cases, relayCase, "relay", "STOP")); !strings.Contains(string(b), id) {
					t.Fatal("does not say which request", string(b))
				}
				again := newRelay(t, []string{ready}, nil)
				again.Cases = f.cases
				if err = again.Run(t.Context(), "x"); Classify(err) != "user_stop" || len(again.prompts) != 0 {
					t.Fatal("sent again", err)
				}
			}
		})
	}
}

func TestProgramStopsWhileWaiting(t *testing.T) {
	for _, x := range []struct {
		name, kind, text string
		act              func(*fakeRelay, context.CancelFunc)
	}{
		{"pause", "user_stop", "一時停止が要求されました。相手の返答を待つのをやめました。", func(f *fakeRelay, _ context.CancelFunc) {
			f.manager(func(m *editing.Manager) {
				if _, err := m.RequestPause(); err != nil {
					t.Error(err)
				}
			})
		}},
		{"stop file", "user_stop", "停止ファイル", func(f *fakeRelay, _ context.CancelFunc) {
			os.WriteFile(filepath.Join(f.cases, relayCase, "relay", "STOP"), nil, 0600)
		}},
		{"interrupt", "user_stop", "利用者の操作", func(_ *fakeRelay, cancel context.CancelFunc) { cancel() }},
		{"time limit", "time_limit", "時間の上限", func(f *fakeRelay, _ context.CancelFunc) {}},
		{"no reply", "error", "返答しませんでした", func(f *fakeRelay, _ context.CancelFunc) {}},
	} {
		t.Run(x.name, func(t *testing.T) {
			f := newRelay(t, nil, nil)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch x.name {
			case "time limit":
				f.Limit = 700 * time.Millisecond
			case "no reply":
				f.Turn = 300 * time.Millisecond
			}
			f.during = func(_ string, ctx context.Context) error {
				x.act(f, cancel)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(20 * time.Second):
					return errors.New("not stopped")
				}
			}
			err := f.Run(ctx, "x")
			if err == nil || !strings.Contains(err.Error(), x.text) || Classify(err) != x.kind || len(f.prompts) != 1 || !f.exists("STOP") || f.exists("RUNNING") {
				t.Fatal(err, len(f.prompts))
			}
			if k := f.kinds(); k[len(k)-1] != "stop" || !slices.Contains(k, "delivery_unknown") {
				t.Fatal(k)
			}
		})
	}
}

func TestClosing(t *testing.T) {
	for _, x := range [][3]string{
		{"本文\nRELAY: APPROVED r-1", "本文", "APPROVED"},
		{"本文\r\n\r\nRELAY: APPROVED\r\n", "本文\n", "APPROVED"},
		{"> **RELAY: APPROVED r-1**", "> **RELAY: APPROVED r-1**", "APPROVED"},
		{"RELAY: APPROVED r-1\n追記", "RELAY: APPROVED r-1\n追記", "APPROVED"},
		{"RELAY: BLOCKED r-1\nRELAY: APPROVED r-2", "", ""},
		{"RELAY: APPROVED r-2", "", ""},
		{"本文\nRELAY: APPROVED `r-2`", "", ""},
		{"本文\n> **RELAY: APPROVED r-2**", "", ""},
		{"本文\n`RELAY: APPROVED` r-2", "", ""},
		{"本文\nRELAY: APPROVED **r-2**", "", ""},
		{"本文\nRELAY: APPROVED r-10", "", ""},
		{"RELAY: APPROVED\n追記", "", ""},
		{"最後の行に RELAY: BLOCKED r-1 と書く", "", ""},
		{"RELAY: SOMETHING r-1", "", ""},
		{"", "", ""},
	} {
		body, marker := closing(x[0], "r-1", false)
		if x[0] == "RELAY: BLOCKED r-1\nRELAY: APPROVED r-2" {
			x[1], x[2] = x[0], "BLOCKED" // Only the mark for this request counts.
		} else if x[2] == "" {
			x[1] = x[0]
		}
		if body != x[1] || marker != x[2] {
			t.Error(fmt.Sprintf("%q", x[0]), body, marker)
		}
	}
}

// The same table as in Python: only the final line decides, and never one for
// another request.
func TestOwnMark(t *testing.T) {
	for _, x := range [][2]string{
		{"よい\nRELAY: APPROVED r-1", "APPROVED"},
		{"よい\n**RELAY: APPROVED `r-1`**\n\n", "APPROVED"},
		{"よい\nRELAY: APPROVED", "APPROVED"},
		{"よい\n`RELAY: APPROVED`", "APPROVED"},
		{"RELAY: APPROVED r-1\n追記", ""},
		{"RELAY: APPROVED r-0\nRELAY: CHANGES_REQUESTED r-1", "CHANGES_REQUESTED"},
		{"RELAY: APPROVED r-1\nRELAY: CHANGES_REQUESTED", "CHANGES_REQUESTED"},
		{"RELAY: APPROVED r-1\nRELAY: の行を書いた", ""},
		{"よい\nRELAY: APPROVED r-0", ""},
		{"よい\nRELAY: APPROVED r-10", ""},
		{"よい\nRELAY: APPROVED **r-0**", ""},
		{"よい\n`RELAY: APPROVED` r-0", ""},
		{"RELAY: BLOCKED r-1\nRELAY: APPROVED r-0", ""},
		{"RELAY: APPROVED r-1\nRELAY: CHANGES_REQUESTED r-0\n追記", ""},
		{"RELAY: APPROVED r-1\nRELAY: CHANGES_REQUESTED\n追記", ""},
		{"RELAY: APPROVED r-1\n- RELAY: CHANGES_REQUESTED r-1", ""},
		{"RELAY: APPROVED r-1\n\u3000RELAY: **CHANGES_REQUESTED** r-1", ""},
		{"RELAY: APPROVED r-1\nRELAY: SOMETHING r-1", ""},
		{"RELAY: APPROVED です", ""},
		{"RELAY: APPROVED r-1 は例です。承認できません", ""},
		{"RELAY: CHANGES_REQUESTED r-1 (指摘の件数: 2)", ""},
		{"RELAY: APPROVED r-1_x", ""},
		{"RELAY: APPROVED r-1。ただし a.py:3", ""},
		{"RELAY: APPROVED r-1 は例です\nRELAY: CHANGES_REQUESTED r-1", "CHANGES_REQUESTED"},
		{"RELAY: APPROVED r-1\nRELAY: APPROVED r-1 は例です", ""},
		{"RELAY: APPROVED r-1 ❌", ""},
		{"「\nRELAY: APPROVED r-1」", "APPROVED"},
		{"> **RELAY: APPROVED `r-1`** \u3000", "APPROVED"},
		{"RELAY: APPROVED r-1。", "APPROVED"},
		{"RELAY: APPROVED r-1\\", "APPROVED"},
		{"> RELAY: APPROVED r-1\n修正が必要\n指摘の件数: 2 / RELAY: CHANGES_REQUESTED r-1", ""},
		{"> RELAY: APPROVED r-1\n止まる\nRELAY: blocked r-1", ""},
		{"RELAY: APPROVED r-1\nrelay: CHANGES_REQUESTED r-1", ""},
		{"RELAY: APPROVED r-1\nRELAY CHANGES_REQUESTED r-1", ""},
		{"RELAY: APPROVED r-1\n結果は RELAY: CHANGES_REQUESTED r-1", ""},
		{"RELAY: APPROVED r-1\n指摘の件数: 2", ""},
		{"RELAY: APPROVED r-1\n```", ""},
		{"よい\n\u3000RELAY: APPROVED r-1", ""},
		{"よい\nRELAY: APPROVED r-1\n \u3000\n\t\n", "APPROVED"},
		{"", ""},
	} {
		for _, text := range []string{x[0], strings.ReplaceAll(x[0], "\n", "\r\n")} {
			if _, marker := closing(text, "r-1", true); marker != x[1] {
				t.Errorf("%q %s", text, marker)
			}
		}
	}
	for _, mark := range []string{"APPROVED", "CHANGES_REQUESTED"} {
		f := newRelay(t, nil, []string{"よい\nRELAY: BLOCKED {id}\nRELAY: " + mark + " run-1-aaaaaa"})
		f.Base, f.Report = "start1", "元の報告"
		if err := f.Run(t.Context(), ""); err == nil || !strings.Contains(err.Error(), "Codex の返答に終わりの印") || len(f.prompts) != 1 || f.implementer() != "Claude Code" {
			t.Error(mark, err, len(f.prompts))
		}
	}
}

func TestProgramRefusesSettings(t *testing.T) {
	for i, set := range []func(*Program){
		func(p *Program) { p.Sides = map[string]*CLI{codexSide: p.Sides[codexSide]} },
		func(p *Program) { p.Sides = map[string]*CLI{claudeSide: p.Sides[claudeSide]} },
		func(p *Program) { p.Tool = nil }, func(p *Program) { p.Finish = nil },
		func(p *Program) { p.Head = nil }, func(p *Program) { p.Out = nil },
		func(p *Program) { p.Rounds = 0 }, func(p *Program) { p.Rounds = 21 },
		func(p *Program) { p.MaxReviews = 0 }, func(p *Program) { p.MaxReviews = 11 },
		func(p *Program) { p.MaxInputChars = 0 }, func(p *Program) { p.Limit = 0 }, func(p *Program) { p.Turn = 0 },
	} {
		f := newRelay(t, nil, nil)
		set(f.Program)
		if err := f.Run(t.Context(), "x"); err == nil || !strings.Contains(err.Error(), "設定が不正") || f.exists("") {
			t.Error(i, err)
		}
	}
	for task, text := range map[string]string{" \n": "依頼が空", "\xff": "設定が不正"} {
		f := newRelay(t, nil, nil)
		if err := f.Run(t.Context(), task); err == nil || !strings.Contains(err.Error(), text) || f.exists("") {
			t.Error(task, err)
		}
	}
	for _, roles := range []string{"broken", strings.Repeat(" ", 1<<20)} {
		f := newRelay(t, nil, nil)
		if err := os.WriteFile(filepath.Join(f.cases, relayCase, "ROLES.json"), []byte(roles), 0600); err != nil {
			t.Fatal(err)
		}
		if err := f.Run(t.Context(), "x"); err == nil || len(f.prompts) != 0 || f.exists("RUNNING") {
			t.Error("unknown roles", err)
		}
	}
	f := newRelay(t, nil, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := f.Run(ctx, "x"); Classify(err) != "user_stop" || len(f.prompts) != 0 || f.exists("STOP") {
		t.Error("cancelled before", err)
	}
}

// A declined question goes back with the reason, once.
func TestProgramDeclinesConsult(t *testing.T) {
	f := newRelay(t, []string{"q\nRELAY: CONSULT {id}", "a\nRELAY: READY_FOR_REVIEW {id}"}, []string{"b\nRELAY: APPROVED {id}"})
	if err := f.Run(t.Context(), "x"); err != nil {
		t.Fatal(err)
	}
	const note = "規則で断られました"
	if len(f.prompts) != 3 || strings.Contains(f.prompts[0], note) || !strings.Contains(f.prompts[1], note) || strings.Contains(f.prompts[2], note) {
		t.Fatal(f.prompts)
	}
}

// The state is briefly unreadable while an agent writes it. That does not end
// its work, but a state that stays unreadable does.
func TestProgramUnreadableState(t *testing.T) {
	for _, lasting := range []bool{false, true} {
		f := newRelay(t, []string{"a\nRELAY: READY_FOR_REVIEW {id}"}, []string{"b\nRELAY: APPROVED {id}"})
		f.poll = 100 * time.Millisecond
		f.during = func(side string, ctx context.Context) error {
			if side != claudeSide {
				return nil
			}
			name := filepath.Join(f.cases, relayCase, ".editing", "work-control.json")
			if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
				return err
			}
			for range 4 { // More failures than allowed, but never in a row.
				if err := os.WriteFile(name, []byte("broken"), 0600); err != nil {
					return err
				}
				if lasting {
					<-ctx.Done()
					return ctx.Err()
				}
				time.Sleep(250 * time.Millisecond)
				if err := os.Remove(name); err != nil {
					return err
				}
				time.Sleep(250 * time.Millisecond)
			}
			return ctx.Err()
		}
		err := f.Run(t.Context(), "x")
		if (err != nil) != lasting || f.exists("STOP") != lasting || lasting && (Classify(err) != "error" || strings.Contains(err.Error(), "返答しません")) {
			t.Error(lasting, err)
		}
	}
}

func TestSetStop(t *testing.T) {
	f := newRelay(t, nil, nil)
	path := filepath.Join(f.cases, relayCase, "relay", "STOP")
	for _, stop := range []bool{false, true} { // Before the first relay.
		if err := SetStop(f.cases, relayCase, stop); err != nil || f.exists("STOP") != stop {
			t.Fatal(stop, err)
		}
	}
	if err := os.WriteFile(path, []byte("確認待ち"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := SetStop(f.cases, relayCase, true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "確認待ち" {
		t.Fatal("evidence replaced", string(b))
	}
	if err := SetStop(f.cases, relayCase, false); err != nil || f.exists("STOP") {
		t.Fatal(err)
	}
	if SetStop(f.cases, "case-0000000000000000000000000000000b", true) == nil {
		t.Fatal("unknown case")
	}
	if err := os.MkdirAll(filepath.Join(path, "x"), 0700); err != nil {
		t.Fatal(err)
	}
	if SetStop(f.cases, relayCase, false) == nil {
		t.Fatal("reported a stop as lifted")
	}
}

// The relay claims and commits for Codex only, before the review and not after
// a stop, and always returns the claim.
func TestProgramCommitsForCodex(t *testing.T) {
	ready, approved := "a\nRELAY: READY_FOR_REVIEW {id}", "b\nRELAY: APPROVED {id}"
	const asked = "コミットと push はしない"
	for _, x := range []struct {
		name    string
		commits int
		text    string
	}{{"both", 1, ""}, {"consult", 1, ""}, {"taken", 0, "編集権を取得できませんでした"}, {"kept", 1, "not returned"}, {"refused", 1, "refused"}, {"stopped", 0, "停止ファイル"}, {"stopped after claim", 0, "停止ファイル"}, {"stopped after commit", 1, "停止ファイル"}, {"blocked", 0, "進められない"}} {
		f := newRelay(t, []string{ready, approved}, []string{approved, ready})
		f.Rounds = 2
		calls, trace := 0, ""
		f.Codex = &Custody{Claim: func(agent, token string) error {
			if trace += "claim "; agent != "Codex relay "+f.run || !strings.HasSuffix(token, "relay-"+f.run+"-codex.token") || len(f.prompts) != 2 {
				t.Error("wrong claim", agent, token, len(f.prompts))
			}
			if x.name == "taken" {
				return errors.New("taken")
			}
			if x.name == "stopped after claim" {
				return SetStop(f.cases, relayCase, true)
			}
			return nil
		}, Release: func(string) error {
			if trace += "release "; x.name == "kept" {
				return errors.New("not returned")
			}
			return nil
		}}
		f.Codex.Commit = func(_ context.Context, run, token string, stop func() error) error {
			trace += "commit "
			if calls++; run != f.run || len(f.prompts) != map[bool]int{false: 3, true: 4}[x.name == "consult"] || stop() != nil || !strings.HasSuffix(token, "relay-"+run+"-codex.token") {
				t.Error("wrong moment", run, len(f.prompts))
			}
			if x.name == "refused" {
				return errors.New("refused")
			}
			if x.name == "stopped after commit" {
				return SetStop(f.cases, relayCase, true)
			}
			return nil
		}
		f.during = func(side string, _ context.Context) error {
			if len(f.prompts) != 3 {
				return nil
			}
			switch x.name {
			case "consult":
				f.replies[side] = append([]string{"x\nRELAY: CONSULT {id}"}, f.replies[side]...)
			case "blocked":
				f.replies[side][0] = "x\nRELAY: BLOCKED {id}"
			case "stopped":
				return os.WriteFile(filepath.Join(f.cases, relayCase, "relay", "STOP"), nil, 0600)
			}
			return nil
		}
		if x.name == "stopped" {
			f.poll = time.Hour // Only the check before the commit can see it.
		}
		err := f.Run(t.Context(), "x")
		if (err == nil) != (x.text == "") || err != nil && !strings.Contains(err.Error(), x.text) || calls != x.commits {
			t.Fatal(x.name, err, calls)
		}
		want := map[string]string{"both": "claim commit release ", "consult": "claim commit release ", "refused": "claim commit release ", "kept": "claim commit release ", "stopped after commit": "claim commit release ", "taken": "claim "}[x.name]
		if want == "" {
			want = "claim release "
		}
		if trace != want {
			t.Fatal(x.name, trace)
		}
		if x.name == "taken" || x.name == "stopped after claim" {
			if len(f.prompts) != 2 {
				t.Fatal(x.name, "sent")
			}
			continue
		}
		if strings.Contains(f.prompts[0], asked) || !strings.Contains(f.prompts[2], asked) || strings.Contains(f.prompts[2], ".token") || err != nil && len(f.prompts) != 3 {
			t.Fatal(x.name, "prompts")
		}
		// What was committed is reviewed before the turn counts.
		if err == nil && (len(f.prompts) != map[string]int{"both": 4, "consult": 5}[x.name] || !strings.Contains(f.prompts[len(f.prompts)-1], "レビュー担当です") || f.implementer() != "Claude Code") {
			t.Fatal(x.name, "not reviewed", len(f.prompts))
		}
	}
}

// Another relay's mark stays, even if it appeared during the run.
func TestProgramKeepsMarkOfAnother(t *testing.T) {
	f := newRelay(t, []string{"a\nRELAY: BLOCKED {id}"}, nil)
	mark := filepath.Join(f.cases, relayCase, "relay", "RUNNING")
	f.during = func(string, context.Context) error { return os.WriteFile(mark, []byte("other"), 0600) }
	if err := f.Run(t.Context(), "x"); Classify(err) != "blocked" {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(mark); string(b) != "other" {
		t.Fatalf("%q", b)
	}
}

func TestProgramNeedsItsRecord(t *testing.T) {
	f := newRelay(t, nil, nil)
	started := 0
	f.Started = func(run, dir string) {
		if started++; run != f.run || dir != f.folder || !f.exists(run) || len(f.prompts) != 0 {
			t.Error("told too late", run, dir)
		}
		if err := os.Mkdir(filepath.Join(dir, "events.jsonl"), 0700); err != nil {
			t.Error(err)
		}
	}
	if err := f.Run(t.Context(), "x"); err == nil || started != 1 || len(f.prompts) != 0 || f.exists("STOP") || f.exists("RUNNING") {
		t.Fatal("sent without a record", err, started, len(f.prompts))
	}
}

// What a person reads afterwards, and what the agents must not be told.
func TestProgramRecord(t *testing.T) {
	read := func(f *fakeRelay, name string) string {
		b, err := os.ReadFile(filepath.Join(f.folder, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	f := newRelay(t, []string{"a\nRELAY: READY_FOR_REVIEW {id}"}, []string{"b\nRELAY: APPROVED {id}"})
	f.Sides[claudeSide].Unattended = true
	roles := filepath.Join(f.cases, relayCase, "ROLES.json")
	b, _ := os.ReadFile(roles)
	if err := os.WriteFile(roles, bytes.Replace(b, []byte(`"alternate":true`), []byte(`"alternate":false`), 1), 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.Run(t.Context(), "x"); err != nil {
		t.Fatal(err)
	}
	events, text := read(f, "events.jsonl"), read(f, "transcript.md")
	for _, want := range []string{"Claude Code（CLI・無人モード）、Codex（CLI）", "次はClaude Codeで「実装」：", "次はCodexで「コードレビュー」：", "次は「承認・ラウンド終了」："} {
		if !strings.Contains(text, want) {
			t.Error("transcript lacks", want)
		}
	}
	if !strings.Contains(events, "交互ではないため") || !strings.Contains(events, `"marker":"APPROVED"`) || strings.Contains(text, "\n##  ") {
		t.Error(events, text)
	}
	for _, p := range f.prompts {
		if strings.Contains(p, "## 中継から") || strings.Contains(p, "## 前のラウンド") {
			t.Error("told of nothing", p)
		}
	}
	f = newRelay(t, []string{"a"}, nil)
	if f.Run(t.Context(), "x") == nil || !strings.Contains(read(f, "events.jsonl"), `"marker":null`) {
		t.Error("no mark")
	}
	f = newRelay(t, []string{"a\nRELAY: READY_FOR_REVIEW {id}"}, []string{"b\nRELAY: READY_FOR_REVIEW {id}"})
	if err := f.Run(t.Context(), "x"); err == nil || !strings.Contains(err.Error(), "レビューの返答の印が想定外（READY_FOR_REVIEW）") {
		t.Error(err)
	}
	f = newRelay(t, []string{"a\nRELAY: CHANGES_REQUESTED {id}"}, nil)
	if err := f.Run(t.Context(), "x"); err == nil || !strings.Contains(err.Error(), "実装の返答の印が想定外（CHANGES_REQUESTED）") {
		t.Error(err)
	}
	for _, last := range []string{"RELAY: SOMETHING", "RELAY: APPROVED です"} {
		if body, marker := closing("a\n"+last, "r-1", false); marker != "" || body != "a\n"+last {
			t.Error(last, body, marker)
		}
	}
}

// A stop that arrives between two messages is seen before the next one, and
// before the relay claims for Codex.
func TestProgramStopsBeforeSending(t *testing.T) {
	for _, codex := range []bool{false, true} {
		f := newRelay(t, nil, nil)
		if codex {
			roles := `{"case_id":"` + relayCase + `","plan":"codex-implements","implementer":"Codex","reviewer":"Claude Code","alternate":true,"schema_version":1}`
			if err := os.WriteFile(filepath.Join(f.cases, relayCase, "ROLES.json"), []byte(roles), 0600); err != nil {
				t.Fatal(err)
			}
			f.Codex = &Custody{Claim: func(string, string) error { t.Error("claimed after a stop"); return nil }, Release: func(string) error { return nil }}
		}
		f.Head = func() string {
			if err := SetStop(f.cases, relayCase, true); err != nil {
				t.Error(err)
			}
			return "base123"
		}
		if err := f.Run(t.Context(), "x"); Classify(err) != "user_stop" || strings.Contains(err.Error(), "待つのをやめ") || len(f.prompts) != 0 || !f.exists("STOP") || slices.Contains(f.kinds(), "send") {
			t.Error(codex, err, len(f.prompts))
		}
	}
}
