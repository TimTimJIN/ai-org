package relay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
)

type mockHTTP func(*http.Request) (*http.Response, error)

func (f mockHTTP) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func fixture(t *testing.T) (*casestore.Store, string, string) {
	t.Helper()
	root := t.TempDir()
	id := "case-" + strings.Repeat("a", 32)
	dir := filepath.Join(root, id)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "TASK.json"), []byte(fmt.Sprintf(`{"id":"%s","title":"作業","created_at":"t","objective":"o","acceptance":"a","schema_version":1}`, id)), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := casestore.Open(root, id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	token, err := editing.New(s).Acquire("Codex test")
	if err != nil {
		t.Fatal(err)
	}
	return s, token, dir
}
func TestResearch(t *testing.T) {
	const secret = "synthetic-header-only"
	for _, mode := range []string{"ok", "changes", "limit", "lost", "stop", "invalid", "no-key", "no-mode", "wrong-token", "one-call", "redirect", "blocked", "duplicate", "busy", "oversize", "echo"} {
		t.Run(mode, func(t *testing.T) {
			s, token, dir := fixture(t)
			t.Setenv("ANTHROPIC_API_KEY", secret)
			t.Setenv("GEMINI_API_KEY", secret)
			calls := 0
			opt := Research{Mode: "api", Author: Provider{"anthropic", "model-a", "ANTHROPIC_API_KEY"}, Reviewer: Provider{"gemini", "model-b", "GEMINI_API_KEY"}, Reviews: 2, Limits: &Budget{MaxCalls: 4, MaxInputChars: 50000, MaxOutputTokens: 100}}
			switch mode {
			case "limit":
				opt.Limits.MaxInputChars = 1
			case "one-call":
				opt.Limits.MaxCalls = 1
			case "no-mode":
				opt.Mode = ""
			case "wrong-token":
				token = "bad"
			case "no-key":
				t.Setenv("GEMINI_API_KEY", "")
			case "invalid":
				opt.Reviewer.Model = "../abc"
			case "busy":
				if err := s.Create("relay/RUNNING", []byte("other")); err != nil {
					t.Fatal(err)
				}
			}
			opt.transport = mockHTTP(func(req *http.Request) (*http.Response, error) {
				calls++
				files, _ := filepath.Glob(filepath.Join(dir, "relay", "*-attempt-*.md"))
				if len(files) != calls {
					t.Fatal("missing pre-send reservation")
				}
				deadline, ok := req.Context().Deadline()
				if !ok || time.Until(deadline) > 90*time.Second {
					t.Fatal("timeout")
				}
				if mode == "oversize" {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(strings.Repeat("a", maxResponse+1)))}, nil
				}
				if mode == "echo" {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(secret))}, nil
				}
				raw, _ := io.ReadAll(req.Body)
				req.Body.Close()
				if strings.Contains(string(raw), secret) || strings.Contains(req.URL.String(), secret) || strings.Contains(string(raw), token) {
					t.Fatal("leak")
				}
				if mode == "lost" {
					return nil, errors.New(secret)
				}
				if mode == "redirect" {
					return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://invalid.example"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
				}
				if mode == "stop" {
					if err := os.WriteFile(filepath.Join(dir, "relay", "STOP"), nil, 0600); err != nil {
						t.Fatal(err)
					}
					select {
					case <-req.Context().Done():
						return nil, context.Canceled
					case <-time.After(3 * time.Second):
						t.Fatal("no cancellation")
					}
				}
				id := regexp.MustCompile("RESEARCH_BEGIN ([a-f0-9]{32})").FindStringSubmatch(string(raw))[1]
				text := func(body, mark string) string {
					return "RESEARCH_BEGIN " + id + "\n\n" + body + "\n\nRELAY: " + mark + " " + id
				}
				var data any
				if calls%2 == 1 {
					if req.URL.Host != "api.anthropic.com" || req.Header.Get("x-api-key") != secret {
						t.Fatal("provider")
					}
					if calls == 3 && !strings.Contains(string(raw), "指摘事項") {
						t.Fatal("review not passed")
					}
					draft := text(fmt.Sprintf("資料%d", calls), "READY_FOR_REVIEW")
					if mode == "duplicate" {
						draft += draft
					}
					data = map[string]any{"stop_reason": "end_turn", "content": []any{map[string]string{"type": "text", "text": draft}}}
				} else {
					if req.URL.Host != "generativelanguage.googleapis.com" || req.Header.Get("x-goog-api-key") != secret {
						t.Fatal("provider")
					}
					mark, finish := "APPROVED", "STOP"
					if mode == "changes" && calls == 2 {
						mark = "CHANGES_REQUESTED"
					}
					if mode == "blocked" {
						finish = "SAFETY"
					}
					data = map[string]any{"candidates": []any{map[string]any{"finishReason": finish, "content": map[string]any{"parts": []any{map[string]string{"text": text("指摘事項", mark)}}}}}}
				}
				b, _ := json.Marshal(data)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b)))}, nil
			})
			result, err := opt.RunAPI(context.Background(), s, token, "合成依頼")
			if calls != opt.Limits.used {
				t.Fatal("count")
			}
			if mode == "ok" || mode == "changes" {
				if err != nil {
					t.Fatal(err)
				}
				value, e := s.Read(result)
				if e != nil || string(value) != fmt.Sprintf("資料%d\n", calls-1) {
					t.Fatal("output", e)
				}
				if s.Replace(result, nil) == nil || s.Remove(result) == nil || s.Create(result, nil) == nil {
					t.Fatal("mutable")
				}
			} else {
				if err == nil || strings.Contains(err.Error(), secret) || result != "" {
					t.Fatal("failure boundary")
				}
				if files, _ := filepath.Glob(filepath.Join(dir, "outputs", "*")); len(files) != 0 {
					t.Fatal("published")
				}
			}
			if mode == "lost" || mode == "redirect" || mode == "duplicate" || mode == "blocked" {
				if _, e := s.Read("relay/RUNNING"); e != nil {
					t.Fatal("legacy retry possible")
				}
				before := calls
				_, e := opt.RunAPI(context.Background(), s, token, "再送")
				if !errors.Is(e, ErrPending) || before != calls {
					t.Fatal("unsafe retry", e)
				}
			}
			if mode == "one-call" && calls != 1 {
				t.Fatal(calls)
			}
		})
	}
}
