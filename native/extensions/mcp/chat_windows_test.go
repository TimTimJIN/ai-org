package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeScreen answers one step after another; the last answer repeats.
type fakeScreen struct {
	t       *testing.T
	at      time.Time
	asked   []screenRequest
	answers []map[string]any
	sleeps  []time.Duration
}

func (f *fakeScreen) desktop() Desktop {
	return Desktop{
		Run: func(dir string, argv []string, input string) ([]byte, error) {
			b, err := os.ReadFile(argv[len(argv)-1])
			if err != nil || !bytes.Equal(b, desktopScript) || filepath.Dir(argv[len(argv)-1]) != dir || !filepath.IsAbs(argv[0]) {
				f.t.Error("not the script", argv, err)
			}
			var r screenRequest
			if err := json.Unmarshal([]byte(input), &r); err != nil {
				f.t.Error(err)
			}
			f.asked = append(f.asked, r)
			a := f.answers[0]
			if len(f.answers) > 1 {
				f.answers = f.answers[1:]
			}
			if a == nil {
				return nil, ErrStorage
			}
			return []byte("\ufeff" + encode(a)), nil
		},
		sleep: func(ctx context.Context, d time.Duration) error {
			f.sleeps = append(f.sleeps, d)
			f.at = f.at.Add(d)
			return ctx.Err()
		},
		now: func() time.Time { return f.at },
	}
}

const chatID = "0123456789abcdef0123456789abcdef"

func chatFrame(body string) string {
	return "RESEARCH_BEGIN " + chatID + "\n\n" + body + "\n\nRELAY: READY_FOR_REVIEW " + chatID
}

func screen(text string, complete, scoped bool) map[string]any {
	return map[string]any{"ok": true, "text": text, "response_complete": complete, "scoped": scoped}
}

func refusal(text string, more ...string) map[string]any {
	m := map[string]any{"ok": false, "error": text}
	for _, k := range more {
		m[k] = true
	}
	return m
}

func (f *fakeScreen) ask() (string, error) {
	return f.desktop().Ask(context.Background(), "gemini", chatID, "依頼")
}

func TestChat(t *testing.T) {
	sent := map[string]any{"ok": true}
	old := "relay-id: " + chatID + "\nRELAY: APPROVED " + chatID + "\nrelay-id: " + chatID
	f := &fakeScreen{t: t, answers: []map[string]any{
		refusal("BUSY: 起動しました", "launched"), refusal("BUSY: 待っています"), refusal("RETRY_INPUT: 空欄", "retry_input"), refusal("PENDING_INPUT: 不明", "input_pending"), sent,
		screen(old, true, false), refusal("BUSY: 操作中"), screen(old+"\nRESEARCH_BEGIN "+chatID+"\n\n本", false, false),
		screen(old+"\r\n"+chatFrame("本文"), true, false),
	}}
	got, err := f.ask()
	if err != nil || got != chatFrame("本文") {
		t.Fatal(got, err)
	}
	first := f.asked[0]
	if first.Action != "send" || first.App != "gemini" || first.Kind != "chat" || !first.Switch || !first.Completion || !first.Create || !first.Launch || first.Nonce != chatID ||
		!strings.HasPrefix(first.Text, "relay-id: "+chatID+"\n依頼\n\n") || !strings.HasSuffix(first.Text, "\nrelay-id: "+chatID) {
		t.Error(first)
	}
	if f.asked[1].Launch || !f.asked[1].LaunchWait || f.asked[2].Launch || f.asked[3].PendingOnly || !f.asked[4].PendingOnly || f.asked[4].Launch || f.asked[4].LaunchWait {
		t.Error("started or written again", f.asked[1:5])
	}
	for i, want := range []time.Duration{5, 5, 3, 3, 2} {
		if f.sleeps[i] != want*time.Second {
			t.Error("pause", i, f.sleeps[i])
		}
	}
	for _, r := range f.asked[5:] {
		if r.Action != "read" || r.Text != "" || r.Create || r.Launch || r.Locate != chatID || r.Verify != chatID || !r.Switch || !r.Completion {
			t.Error("not only a look", r)
		}
	}
}

func TestChatScoped(t *testing.T) {
	// A quick answer is never seen unfinished, but the script ties it to the request.
	f := &fakeScreen{t: t, answers: []map[string]any{{"ok": true}, screen(chatFrame("本文"), true, true)}}
	if got, err := f.ask(); err != nil || got != chatFrame("本文") || len(f.asked) != 4 {
		t.Error(got, err, len(f.asked))
	}
	// Without that tie, or without the sign of completion, it is not taken.
	for _, s := range []map[string]any{screen(chatFrame("本文"), true, false), screen(chatFrame("本文"), false, true),
		screen(strings.ReplaceAll(chatFrame("本文"), chatID, strings.Repeat("b", 32)), true, true), screen("RESEARCH_BEGIN "+chatID+"\n本文", true, true),
		refusal("BUSY: ロック中")} {
		f = &fakeScreen{t: t, answers: []map[string]any{{"ok": true}, s}}
		if got, err := f.ask(); err == nil || got != "" {
			t.Error(s, got)
		}
		if n := len(f.asked); n < 80 || n > 95 {
			t.Error("not until the limit", n)
		}
	}
	// Unfinished, but nothing of this answer was there yet: an old sign may follow.
	f = &fakeScreen{t: t, answers: []map[string]any{{"ok": true}, screen("前の返答", false, false), screen(chatFrame("本文"), true, false)}}
	if got, err := f.ask(); err == nil {
		t.Error("an old sign of completion", got)
	}
	// A text that still changes is waited for.
	f = &fakeScreen{t: t, answers: []map[string]any{{"ok": true}, screen(chatFrame("一"), true, true), screen(chatFrame("二"), true, true), screen(chatFrame("三"), true, true)}}
	if got, err := f.ask(); err != nil || got != chatFrame("三") {
		t.Error(got, err)
	}
	// Looks in front are rare, and end once the answer is there.
	f = &fakeScreen{t: t, answers: []map[string]any{{"ok": true}, screen("", false, false)}}
	_, _ = f.ask()
	front := 0
	for _, r := range f.asked {
		if r.Foreground {
			front++
		}
	}
	if front < 9 || front > 12 {
		t.Error("looks in front", front, len(f.asked))
	}
	f = &fakeScreen{t: t, answers: []map[string]any{{"ok": true}, screen(chatFrame("本文"), false, false)}}
	_, _ = f.ask()
	for _, r := range f.asked {
		if r.Foreground {
			t.Error("in front of a finished answer")
			break
		}
	}
}

func TestChatEnds(t *testing.T) {
	// Whatever may have been sent is not sent again.
	for why, a := range map[string]map[string]any{
		"no answer": nil, "other": refusal("送信後も入力欄に文が残っています。"), "no reason": {},
		"window lost": refusal("BUSY: x", "restore_failed"), "input, window lost": refusal("RETRY_INPUT: x", "retry_input", "restore_failed"),
	} {
		f := &fakeScreen{t: t, answers: []map[string]any{a, {"ok": true}}}
		if _, err := f.ask(); err == nil || len(f.asked) != 1 {
			t.Error(why, err, len(f.asked))
		}
	}
	// A step that failed is not believed, whatever it printed, nor one that says too much.
	for _, fail := range []error{ErrStorage, nil} {
		f := &fakeScreen{t: t, answers: []map[string]any{{"ok": true}}}
		d := f.desktop()
		d.Run = func(_ string, _ []string, input string) ([]byte, error) {
			f.asked = append(f.asked, screenRequest{})
			raw := []byte(`{"ok":false,"error":"BUSY: x"}`)
			if fail == nil {
				raw = append(raw, bytes.Repeat([]byte(" "), maxModelReply)...)
			}
			return raw, fail
		}
		if _, err := d.Ask(context.Background(), "claude", chatID, "x"); err == nil || len(f.asked) != 1 {
			t.Error("tried again", err, len(f.asked))
		}
	}
	// A look that fails for another reason ends the wait.
	for _, a := range []map[string]any{nil, refusal("会話が見つかりません"), refusal("x", "retry_input")} {
		f := &fakeScreen{t: t, answers: []map[string]any{{"ok": true}, a}}
		if _, err := f.ask(); err == nil || len(f.asked) != 2 {
			t.Error(a, err, len(f.asked))
		}
	}
	// A locked screen: given up without sending.
	f := &fakeScreen{t: t, answers: []map[string]any{refusal("BUSY: 画面がロックされています")}}
	if _, err := f.ask(); err == nil || f.at.Sub(time.Time{}) != chatIdle {
		t.Error(err, f.at)
	}
	for _, r := range f.asked {
		if r.Action != "send" || !r.Launch {
			t.Error(r)
		}
	}
	// A stop before the first step does nothing at all, a later one ends the wait.
	ctx, stop := context.WithCancel(context.Background())
	f = &fakeScreen{t: t, answers: []map[string]any{{"ok": true}, screen("", false, false)}}
	d := f.desktop()
	run := d.Run
	d.Run = func(dir string, argv []string, input string) ([]byte, error) {
		stop()
		return run(dir, argv, input)
	}
	if _, err := d.Ask(ctx, "claude", chatID, "x"); err == nil || len(f.asked) != 1 {
		t.Error(err, len(f.asked))
	}
	d.sleep = nil
	if _, err := d.Ask(ctx, "claude", chatID, "x"); err == nil || len(f.asked) != 1 {
		t.Error("asked after the stop", len(f.asked))
	}
	for _, x := range [][2]string{{"codex", chatID}, {"Claude", chatID}, {"claude", "x"}} {
		if _, err := d.Ask(context.Background(), x[0], x[1], "x"); err != ErrArguments {
			t.Error(x, err)
		}
	}
	if _, err := (Desktop{}).Ask(context.Background(), "claude", chatID, "x"); err != ErrArguments {
		t.Error(err)
	}
}

func TestChatScript(t *testing.T) {
	if !bytes.HasPrefix(desktopScript, []byte("\xef\xbb\xbf")) {
		t.Error("Windows PowerShell would misread the Japanese text")
	}
	plain := func(b []byte) string { return strings.ReplaceAll(string(b), "\r\n", "\n") }
	if relay, err := os.ReadFile(filepath.Join("..", "..", "..", "extensions", "relay", "uia_relay.ps1")); err == nil && plain(relay) != plain(desktopScript) {
		t.Error("the relay uses another script")
	}
}
