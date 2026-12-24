package relay

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestRoutes(t *testing.T) {
	o := Options{"codex", true, true, true, 2, 50000}
	r := round{Options: o}
	target := r.first()
	for _, step := range []string{"plan claude-chat PLANNED", "implement codex READY_FOR_REVIEW", "review claude-code CONSULT", "consult chatgpt ANSWERED", "review claude-code CHANGES_REQUESTED", "implement codex REPLAN", "plan claude-chat PLANNED", "implement codex CONSULT", "consult claude-chat ANSWERED", "implement codex CONSULT", "implement codex READY_FOR_REVIEW", "review claude-code CHANGES_REQUESTED"} {
		fields := strings.Fields(step)
		if target != (Target{fields[0], fields[1]}) {
			t.Fatal(step, target)
		}
		target = r.next(target, fields[2])
	}
	if target.Step != "stop" || r.next(r.impl, "REPLAN").Step != "stop" || r.next(r.impl, "APPROVED").Step != "stop" {
		t.Fatal(target)
	}
}
func TestRound(t *testing.T) {
	for _, mode := range []string{"ok", "stale", "cancel", "failure", "limit", "blocked", "missing"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			o := Options{Implementer: "claude-code", MaxReviews: 2, MaxInputChars: 50000}
			calls := 0
			prior := ""
			send := func(_ context.Context, target Target, prompt string) (string, error) {
				calls++
				id := strings.Fields(prompt)[3]
				if calls == 2 && (strings.Contains(prompt, prior) || !strings.Contains(prompt, "報告")) {
					t.Fatal("bad handoff")
				}
				marker := "READY_FOR_REVIEW"
				if target.Step == "review" {
					marker = "APPROVED"
				}
				switch mode {
				case "stale":
					if calls == 2 {
						id = prior
					}
				case "cancel":
					if calls == 2 {
						cancel()
					}
				case "failure":
					return "", errors.New("private")
				case "blocked":
					marker = "BLOCKED"
				}
				prior = id
				return fmt.Sprintf("報告\r\nRELAY: %s %s\r\n", marker, id), nil
			}
			ep := map[string]Send{"codex": send, "claude-code": send}
			if mode == "missing" {
				delete(ep, "codex")
			}
			if mode == "limit" {
				o.MaxInputChars = 350
			}
			dir, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			result, err := Run(ctx, dir, o, "実装", ep)
			if mode == "failure" || mode == "stale" || mode == "cancel" || mode == "blocked" {
				if _, retry := Run(context.Background(), dir, o, "実装", ep); retry != ErrPending {
					t.Fatal(retry)
				}
			} else if _, err := dir.Stat(pending); !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			if mode == "ok" {
				if err != nil || !result.Approved || calls != 2 {
					t.Fatal(result, err)
				}
			} else if err == nil || result.Approved || strings.Contains(err.Error(), "private") {
				t.Fatal(result, err)
			}
			if mode == "limit" && err != ErrLimit {
				t.Fatal(err)
			}
			if calls != map[string]int{"ok": 2, "cancel": 2, "stale": 2, "failure": 1, "limit": 1, "blocked": 1, "missing": 0}[mode] {
				t.Fatal(calls)
			}
		})
	}
}

func TestUsage(t *testing.T) {
	lines := []string{`{"kind":"send","text":"秘🗝"}`, `{"kind":"reply","text":"private"}`, `{"kind":"cli_usage","endpoint":"codex","usage":{"input_tokens":12,"private":44}}`, `{"kind":"cli_usage","endpoint":"claude-code","usage":{"input_tokens":3}}`}
	var buf strings.Builder
	err := Command([]string{"usage"}, strings.NewReader(strings.Join(lines, "\n")), &buf)
	if err != nil || strings.Contains(buf.String(), "private") || strings.Contains(buf.String(), "秘") {
		t.Fatal(err)
	}
	for _, key := range []string{`"InputChars":2`, `"ReplyChars":7`, `"input_tokens":12`, `"input_tokens":3`} {
		if !strings.Contains(buf.String(), key) {
			t.Fatal(buf.String())
		}
	}
	for _, line := range []string{"private", strings.Replace(lines[2], "12", "-1", 1), strings.Replace(lines[2], "codex", "private", 1), strings.Replace(lines[2], "12", "9223372036854775807", 1)} {
		buf.Reset()
		if err := Command([]string{"usage"}, strings.NewReader(lines[2]+"\n"+line), &buf); err == nil || buf.Len() > 0 || strings.Contains(err.Error(), "private") {
			t.Fatal(err)
		}
	}
}

// Reopen the receipt directory to model a separate attempt during delivery
// and after a failed review. No real transport or shared relay state is used.
func TestPendingReviewReceipt(t *testing.T) {
	for _, impl := range []string{"codex", "claude-code"} {
		for _, mode := range []string{"stale", "cancel", "error", "trailing"} {
			t.Run(impl+"/"+mode, func(t *testing.T) {
				path := t.TempDir()
				dir, err := os.OpenRoot(path)
				if err != nil {
					t.Fatal(err)
				}
				defer dir.Close()
				o := Options{Implementer: impl, MaxReviews: 2, MaxInputChars: 5000}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				blocked := func() {
					t.Helper()
					other, err := os.OpenRoot(path)
					if err != nil {
						t.Fatal(err)
					}
					defer other.Close()
					unexpected := func(context.Context, Target, string) (string, error) {
						t.Fatal("sent despite pending receipt")
						return "", ErrStopped
					}
					r, err := Run(t.Context(), other, o, "別の合成依頼", map[string]Send{"codex": unexpected, "claude-code": unexpected})
					if err != ErrPending || r != (Result{}) {
						t.Fatal("retry did not stop before delivery")
					}
				}
				var first, receipt string
				calls := 0
				send := func(_ context.Context, target Target, prompt string) (string, error) {
					calls++
					id := strings.Fields(prompt)[3]
					receipt = fmt.Sprintln(target.Step, target.Endpoint, id)
					data, err := dir.ReadFile(pending)
					if err != nil || string(data) != receipt {
						t.Fatal("unexpected receipt before delivery")
					}
					blocked()
					if calls == 1 && target == (Target{"implement", impl}) {
						first = id
						return "合成応答\nRELAY: READY_FOR_REVIEW " + id, nil
					}
					if calls != 2 || target.Step != "review" || target.Endpoint == impl || id == first {
						t.Fatal("unexpected review routing")
					}
					reply := "合成確認\nRELAY: APPROVED " + id
					switch mode {
					case "stale":
						return "合成確認\nRELAY: APPROVED " + first, nil
					case "error":
						return reply, errors.New("synthetic transport detail")
					case "cancel":
						cancel()
					case "trailing":
						reply += "\nextra"
					}
					return reply, nil
				}
				result, err := Run(ctx, dir, o, "合成依頼", map[string]Send{"codex": send, "claude-code": send})
				if err == nil || result.Approved || calls != 2 || result.Sent != 2 || strings.Contains(err.Error(), "synthetic transport detail") {
					t.Fatal("invalid review accepted, retried or disclosed")
				}
				if (mode == "cancel" && err != context.Canceled) ||
					((mode == "trailing" || mode == "stale") && err != ErrStopped) {
					t.Fatal("incorrect stop reason")
				}
				blocked()
				data, err := dir.ReadFile(pending)
				if err != nil || string(data) != receipt {
					t.Fatal("review receipt changed")
				}
			})
		}
	}
}
