package relay

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ReadSession consumes snapshots supplied by the adapter, never scans the user's home.
// Only newline-terminated events count. A partial write is retried on the next snapshot.
func ReadSession(endpoint, id string, snapshots ...io.Reader) (string, error) {
	if (endpoint != "codex" && endpoint != "claude-code") || !regexp.MustCompile("^[a-zA-Z0-9_-]+$").MatchString(id) {
		return "", ErrStopped
	}
	pattern := regexp.MustCompile("(?m)^[ \\t]*relay-id:[ \\t]*" + regexp.QuoteMeta(id) + "[ \\t]*\\\\?[ \\t]*\\r?$")
	found := false
	result := ""
	for _, src := range snapshots {
		active, done := false, false
		last := ""
		r := bufio.NewReaderSize(src, 64*1024)
		for {
			line, err := r.ReadSlice('\n')
			var full []byte
			for err == bufio.ErrBufferFull {
				if len(full) >= 16<<20 {
					return "", invalid
				}
				full = append(full, line...)
				line, err = r.ReadSlice('\n')
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				return "", invalid
			}
			var event map[string]any
			data := append(full, line...)
			if !utf8.Valid(data) || json.Unmarshal(data, &event) != nil {
				return "", invalid
			}
			if event["isSidechain"] == true || event["parent_tool_use_id"] != nil {
				continue
			}
			kind, _ := event["type"].(string)
			msg, _ := event["message"].(map[string]any)
			role := kind
			if endpoint == "codex" {
				msg, _ = event["payload"].(map[string]any)
				if kind == "session_meta" {
					source, _ := msg["source"].(map[string]any)
					if _, sub := source["subagent"]; sub || msg["source"] == "subagent" {
						active = false
						break
					}
				}
				if kind == "event_msg" && msg["type"] == "task_complete" {
					done = active && last != ""
					continue
				}
				if kind != "response_item" || msg["type"] != "message" {
					continue
				}
				role, _ = msg["role"].(string)
				if role == "assistant" {
					phase, ok := msg["phase"]
					if ok && phase != "final_answer" || !ok && msg["channel"] != nil && msg["channel"] != "final" {
						continue
					}
				}
			}
			text := content(msg["content"])
			if role == "user" && text != "" {
				matches := pattern.FindAllStringIndex(text, -1)
				active = len(matches) >= 2 && utf8.RuneCountInString(text[:matches[0][0]]) <= 1024 && utf8.RuneCountInString(text[matches[len(matches)-1][1]:]) <= 1024
				last, done = "", false
				if active {
					if found {
						return "", errors.New("ambiguous relay session")
					}
					found = true
				}
			} else if role == "assistant" && active && text != "" {
				last = text
				done = endpoint == "claude-code" && msg["stop_reason"] == "end_turn"
			}
		}
		if active && done {
			result = last
		}
	}
	if result != "" {
		if _, _, err := parse(result, id); err != nil {
			return "", err
		}
	}
	return result, nil
}

func content(value any) string {
	if s, ok := value.(string); ok {
		return s
	}
	blocks, _ := value.([]any)
	var texts []string
	for _, block := range blocks {
		m, _ := block.(map[string]any)
		switch m["type"] {
		case "text", "input_text", "output_text":
			if s, ok := m["text"].(string); ok {
				texts = append(texts, s)
			}
		}
	}
	return strings.Join(texts, "\n")
}
