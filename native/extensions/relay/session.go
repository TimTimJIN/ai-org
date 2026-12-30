package relay

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var known = []string{"READY_FOR_REVIEW", "BLOCKED", "APPROVED", "CHANGES_REQUESTED", "PLANNED", "ANSWERED", "CONSULT", "REPLAN"}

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
		last, turn, confirmed := "", "", ""
		complete := func() {
			done = active && last != ""
			if done {
				candidate := strings.TrimRight(last, " \t\r\n")
				if _, mark, err := parse(candidate, id); err == nil && slices.Contains(known, mark) {
					confirmed = candidate
				}
			}
		}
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
				if next, _ := msg["turn_id"].(string); next != "" {
					if active && turn != "" && next != turn {
						active, last, done, confirmed = false, "", false, ""
					}
					turn = next
				}
				if kind == "event_msg" && msg["type"] == "turn_aborted" {
					active, last, done, turn, confirmed = false, "", false, "", ""
					continue
				}
				if kind == "session_meta" {
					source, _ := msg["source"].(map[string]any)
					if _, sub := source["subagent"]; sub || msg["source"] == "subagent" {
						active = false
						break
					}
				}
				if kind == "event_msg" && msg["type"] == "task_complete" {
					complete()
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
				if automaticUser(endpoint, event, text, turn) {
					last, done = "", false
					continue
				}
				confirmed = ""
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
				done = false
				if endpoint == "claude-code" && msg["stop_reason"] == "end_turn" {
					complete()
				}
			}
		}
		if active && confirmed != "" {
			result = confirmed
		} else if active && done {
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

var agentsHeader = regexp.MustCompile(`^# AGENTS\.md instructions(?: for [^\r\n]+)?\r?\n\s*<INSTRUCTIONS>`)
var relayHeader = regexp.MustCompile(`^<relay from="[^"]+" session="[^"]+" current-time="[^"]+">`)

// Consume only complete, contiguous automatic blocks, as in session_reply.py.
func automaticUser(endpoint string, event map[string]any, text, turn string) bool {
	tags := []string{"environment_context"}
	header, closeTag := agentsHeader, "</INSTRUCTIONS>"
	if endpoint == "claude-code" {
		origin, _ := event["origin"].(map[string]any)
		source, _ := origin["kind"].(string)
		if source == "human" {
			return false
		}
		if event["isMeta"] == true || event["isCompactSummary"] == true {
			return true
		}
		if event["origin"] != nil && source != "task-notification" {
			return false
		}
		tags = []string{"task-notification", "system-reminder", "side-sessions-event"}
		header, closeTag = nil, "</relay>"
		if source == "task-notification" {
			header = relayHeader
		}
	} else if turn != "" {
		tags = append(tags, "send_user_message_question_reply")
	}
	body := strings.TrimSpace(text)
	for body != "" {
		open, end := "", ""
		if header != nil {
			open = header.FindString(body)
		}
		if open != "" {
			end = closeTag
		} else {
			for _, tag := range tags {
				if strings.HasPrefix(body, "<"+tag+">") {
					open, end = "<"+tag+">", "</"+tag+">"
					break
				}
			}
		}
		if open == "" {
			return false
		}
		_, rest, ok := strings.Cut(body[len(open):], end)
		if !ok {
			return false
		}
		body = strings.TrimSpace(rest)
	}
	return strings.TrimSpace(text) != ""
}
