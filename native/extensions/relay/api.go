package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const apiContext = "テキスト生成のみ。検索・ファイル操作・コマンド実行の道具はありません。URLを開いた、外部情報を調査済みとは書かず、入力資料と未確認事項を区別してください。"
const maxResponse = 2 << 20

var modelName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$")
var errAPI = errors.New("API request failed or incomplete; no automatic retry")

type Provider struct{ Name, Model, KeyEnv string }
type Budget struct {
	MaxCalls, MaxInputChars, MaxOutputTokens int
	mu                                       sync.Mutex
	used                                     int
}
type api struct {
	provider  Provider
	budget    *Budget
	transport http.RoundTripper
}

func (a api) check() error {
	p, b := a.provider, a.budget
	if b == nil || b.MaxCalls < 1 || b.MaxCalls > 20 || b.MaxInputChars < 1 || b.MaxInputChars > 1000000 || b.MaxOutputTokens < 1 || b.MaxOutputTokens > 8192 || !modelName.MatchString(p.Model) {
		return ErrLimit
	}
	if !(p.Name == "anthropic" && p.KeyEnv == "ANTHROPIC_API_KEY" || p.Name == "gemini" && (p.KeyEnv == "GEMINI_API_KEY" || p.KeyEnv == "JIN_STRATEGY_GEMINI_API_KEY")) {
		return errAPI
	}
	if strings.TrimSpace(os.Getenv(p.KeyEnv)) == "" {
		return errAPI
	}
	return nil
}
func (a api) send(ctx context.Context, prompt string) (string, error) {
	if err := a.check(); err != nil {
		return "", err
	}
	p, b := a.provider, a.budget
	if !utf8.ValidString(prompt) || utf8.RuneCountInString(apiContext+"\n"+prompt) > b.MaxInputChars {
		return "", ErrLimit
	}
	key := strings.TrimSpace(os.Getenv(p.KeyEnv))
	url, header := "https://api.anthropic.com/v1/messages", "x-api-key"
	type obj = map[string]any
	data := obj{"model": p.Model, "max_tokens": b.MaxOutputTokens, "system": apiContext, "messages": []obj{{"role": "user", "content": prompt}}}
	if p.Name == "gemini" {
		url, header = "https://generativelanguage.googleapis.com/v1beta/models/"+p.Model+":generateContent", "x-goog-api-key"
		data = obj{"contents": []obj{{"role": "user", "parts": []obj{{"text": prompt}}}}, "systemInstruction": obj{"parts": []obj{{"text": apiContext}}}, "generationConfig": obj{"maxOutputTokens": b.MaxOutputTokens, "candidateCount": 1}}
	}
	encoded, err := json.Marshal(data)
	if err != nil || key == "" {
		return "", errAPI
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(encoded))
	if err != nil {
		return "", errAPI
	}
	req.GetBody = nil
	req.Header.Set(header, key)
	req.Header.Set("Content-Type", "application/json")
	if p.Name == "anthropic" {
		req.Header.Set("anthropic-version", "2023-06-01")
	}
	client := http.Client{Transport: a.transport, Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if ctx.Err() != nil {
		return "", errAPI
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", errAPI
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", errAPI
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(raw) > maxResponse || ctx.Err() != nil || !utf8.Valid(raw) || bytes.Contains(raw, []byte(key)) {
		return "", errAPI
	}
	text, err := decodeReply(p.Name, raw)
	if err != nil || strings.Contains(text, key) {
		return "", errAPI
	}
	return text, nil
}

func decodeReply(provider string, raw []byte) (string, error) {
	type block struct {
		Type                                                                                      string
		Text                                                                                      *string
		Thought                                                                                   bool
		FunctionCall, FunctionResponse, ExecutableCode, CodeExecutionResult, InlineData, FileData json.RawMessage
	}
	var response struct {
		Stop           string `json:"stop_reason"`
		Content        []block
		PromptFeedback struct{ BlockReason string }
		Candidates     []struct {
			FinishReason string
			Content      struct{ Parts []block }
		}
	}
	if json.Unmarshal(raw, &response) != nil {
		return "", errAPI
	}
	var parts []string
	if provider == "anthropic" {
		if response.Stop != "end_turn" {
			return "", errAPI
		}
		for _, p := range response.Content {
			if p.Type == "thinking" || p.Type == "redacted_thinking" {
				continue
			}
			if p.Type != "text" || p.Text == nil {
				return "", errAPI
			}
			parts = append(parts, *p.Text)
		}
	} else {
		if response.PromptFeedback.BlockReason != "" || len(response.Candidates) != 1 || response.Candidates[0].FinishReason != "STOP" {
			return "", errAPI
		}
		for _, p := range response.Candidates[0].Content.Parts {
			if p.Text == nil || p.FunctionCall != nil || p.FunctionResponse != nil || p.ExecutableCode != nil || p.CodeExecutionResult != nil || p.InlineData != nil || p.FileData != nil {
				return "", errAPI
			}
			if !p.Thought {
				parts = append(parts, *p.Text)
			}
		}
	}
	text := strings.Join(parts, "\n")
	if strings.TrimSpace(text) == "" {
		return "", errAPI
	}
	return text, nil
}
