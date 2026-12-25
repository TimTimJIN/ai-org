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
		Tool: func(string) string { return "ai-org" }, Finish: func(string) string { return "ai-org finish" }}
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
		{"claude-code: ", "<<<\nここが違う\n>>>", "重大な指摘を直す"},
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
	if f.Run(t.Context(), "x") == nil || len(f.prompts) != 4 {
		t.Error("used twice")
	}
}

func TestProgramRoundsAlternate(t *testing.T) {
	f := newRelay(t, []string{"a\nRELAY: READY_FOR_REVIEW {id}", "b\nRELAY: APPROVED {id}"}, []string{"c\nRELAY: APPROVED {id}", "d\nRELAY: READY_FOR_REVIEW {id}"})
	f.Rounds = 2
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
		{"no mark", []string{"印なし"}, nil, nil, "error", "印", 1, false},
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
		{"pause", "user_stop", "一時停止", func(f *fakeRelay, _ context.CancelFunc) {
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
		{"RELAY: APPROVED\n追記", "", ""},
		{"最後の行に RELAY: BLOCKED r-1 と書く", "", ""},
		{"RELAY: SOMETHING r-1", "", ""},
		{"", "", ""},
	} {
		body, marker := closing(x[0], "r-1")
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
