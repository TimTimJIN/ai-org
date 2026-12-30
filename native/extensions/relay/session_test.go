package relay

import (
	"fmt"
	"strings"
	"testing"
)

func TestSession(t *testing.T) {
	const u = "relay-id: abc\n依頼\nrelay-id: abc"
	const a = "回答\nRELAY: APPROVED abc"
	const claude = "{\"type\":\"user\",\"message\":{\"content\":\"relay-id: abc\\n依頼\\nrelay-id: abc\"}}\n{\"type\":\"assistant\",\"message\":{\"content\":\"回答\\nRELAY: APPROVED abc\",\"stop_reason\":\"end_turn\"}}\n"
	var codex strings.Builder
	for i, text := range []string{u, "途中", a} {
		role, phase := "assistant", "final_answer"
		if i == 0 {
			role = "user"
		}
		if i == 1 {
			phase = "commentary"
		}
		fmt.Fprintf(&codex, "{\"type\":\"response_item\",\"payload\":{\"type\":\"message\",\"role\":%q,\"phase\":%q,\"content\":[{\"type\":\"text\",\"text\":%q}]}}\n", role, phase, text)
	}
	complete := codex.String() + "{\"type\":\"event_msg\",\"payload\":{\"type\":\"task_complete\"}}\n"
	for _, tc := range []struct{ ep, src, want string }{
		{"claude-code", claude, a},
		{"claude-code", strings.Replace(claude, "end_turn", "tool_use", 1), ""},
		{"claude-code", strings.Replace(claude, "relay-id", "id", 1), ""},
		{"claude-code", strings.Replace(claude, "relay-id", strings.Repeat("語", 1025)+"relay-id", 1), ""},
		{"codex", complete, a},
		{"codex", codex.String(), ""},
		{"codex", strings.TrimSuffix(complete, "\n"), ""},
		{"codex", strings.ReplaceAll(complete, "final_answer", "commentary"), ""},
		{"codex", "{\"type\":\"session_meta\",\"payload\":{\"source\":{\"subagent\":{}}}}\n" + complete, ""},
	} {
		got, err := ReadSession(tc.ep, "abc", strings.NewReader(tc.src))
		if err != nil || got != tc.want {
			t.Fatal(tc.ep, got, err)
		}
	}
	if _, err := ReadSession("codex", "abc", strings.NewReader(complete), strings.NewReader(complete)); err == nil {
		t.Fatal("ambiguous")
	}
}

func TestSessionNotifications(t *testing.T) {
	const request = "relay-id: abc\nrequest\nrelay-id: abc"
	const answer = "done\nRELAY: APPROVED abc"
	const reminder = "<system-reminder>x</system-reminder>"
	const side = "<side-sessions-event>x</side-sessions-event>"
	const task = "<task-notification>x</task-notification>"
	const agents = "# AGENTS.md instructions for repo\n\n<INSTRUCTIONS>x</INSTRUCTIONS>"
	const env = "<environment_context>x</environment_context>"
	const question = "<send_user_message_question_reply>x</send_user_message_question_reply>"
	for _, tc := range []struct{ ep, body, attr, want string }{
		{"claude-code", reminder, "", answer},
		{"claude-code", reminder + reminder + side, "", answer},
		{"claude-code", strings.Repeat(reminder, 3) + side, "", answer},
		{"claude-code", task + reminder, "", answer},
		{"claude-code", "<relay from=\"a\" session=\"b\" current-time=\"c\">x</relay>", "\"origin\":{\"kind\":\"task-notification\"},", answer},
		{"claude-code", "meta", "\"isMeta\":true,", answer},
		{"claude-code", "summary", "\"isCompactSummary\":true,", answer},
		{"claude-code", reminder, "\"origin\":{\"kind\":\"human\"},", ""},
		{"claude-code", reminder + "new" + task, "", ""},
		{"codex", agents, "a", answer},
		{"codex", strings.Replace(agents, " for repo", "", 1), "a", answer},
		{"codex", agents + env, "a", answer},
		{"codex", env, "a", answer},
		{"codex", question, "a", answer},
		{"codex", question + "new", "a", ""},
		{"codex", agents + "new", "a", ""},
		{"codex", agents, "b", ""},
		{"codex", "new", "a", ""},
	} {
		var src string
		if tc.ep == "codex" {
			const turn = "{\"type\":\"turn_context\",\"payload\":{\"turn_id\":%q}}\n"
			const msg = "{\"type\":\"response_item\",\"payload\":{\"type\":\"message\",\"role\":%q,\"phase\":\"final_answer\",\"content\":%q}}\n"
			src = fmt.Sprintf(turn+msg+"{\"type\":\"response_item\",\"payload\":{\"type\":\"function_call\"}}\n"+turn+msg+msg, "a", "user", request, tc.attr, "user", tc.body, "assistant", answer) + "{\"type\":\"event_msg\",\"payload\":{\"type\":\"task_complete\"}}\n"
		} else {
			const user = "{\"type\":\"user\",%s\"message\":{\"content\":%q}}\n"
			const end = "{\"type\":\"assistant\",\"message\":{\"content\":%q,\"stop_reason\":\"end_turn\"}}\n"
			src = fmt.Sprintf(user+end+user+end, "", request, "waiting", tc.attr, tc.body, answer)
		}
		if got, err := ReadSession(tc.ep, "abc", strings.NewReader(src)); err != nil || got != tc.want {
			t.Errorf("%+v: %q %v", tc, got, err)
		}
	}
}

func TestConfirmed(t *testing.T) {
	const request = "relay-id: abc\nrequest\nrelay-id: abc"
	const answer = "done\nRELAY: APPROVED abc"
	const newer = "updated\nRELAY: BLOCKED abc"
	for _, ep := range []string{"claude-code", "codex"} {
		msg := func(role, text string) string {
			if ep == "codex" {
				return fmt.Sprintf("{\"type\":\"response_item\",\"payload\":{\"type\":\"message\",\"role\":%q,\"content\":%q}}\n", role, text)
			}
			return fmt.Sprintf("{\"type\":%q,\"message\":{\"content\":%q,\"stop_reason\":\"end_turn\"}}\n", role, text)
		}
		done, start := "", ""
		notice := msg("user", "<system-reminder>x</system-reminder>")
		boundaries := []string{msg("user", "new")}
		if ep == "codex" {
			start = "{\"type\":\"turn_context\",\"payload\":{\"turn_id\":\"a\"}}\n"
			done = "{\"type\":\"event_msg\",\"payload\":{\"type\":\"task_complete\"}}\n"
			notice = msg("user", "<environment_context>x</environment_context>")
			boundaries = append(boundaries, strings.Replace(start, "\"a\"", "\"b\"", 1)+msg("user", "new"), "{\"type\":\"event_msg\",\"payload\":{\"type\":\"turn_aborted\"}}\n")
		}
		reply := func(text string) string { return msg("assistant", text) + done }
		head := start + msg("user", request) + reply(answer)
		check := func(src, want string) {
			t.Helper()
			if got, err := ReadSession(ep, "abc", strings.NewReader(src)); err != nil || got != want {
				t.Errorf("%s got %q %v want %q", ep, got, err, want)
			}
		}
		prefix := start + msg("user", request)
		decorated := "done\n**RELAY: APPROVED abc**"
		check(prefix+reply(decorated)+reply("ok"), decorated)
		if ep == "codex" {
			event := func(kind, turn string) string {
				return fmt.Sprintf("{\"type\":\"event_msg\",\"payload\":{\"type\":%q,\"turn_id\":%q}}\n", kind, turn)
			}
			late := event("item_completed", "old")
			final := msg("assistant", answer)
			next := event("task_started", "b")
			check(prefix+late+reply(answer), answer)
			usage := "{\"type\":\"token_usage_record\"}\n{\"type\":\"event_msg\",\"payload\":{\"type\":\"token_count\"}}\n"
			check(prefix+final+late+usage+done, answer)
			check(head+late, answer)
			check(prefix+event("turn_aborted", "old")+reply(answer), answer)
			check(prefix+final+event("task_complete", "old"), "")
			check(prefix+final+event("task_complete", "old")+done, answer)
			check(head+next, answer)
			check(head+strings.Replace(start, "\"a\"", "\"b\"", 1)+reply(newer), answer)
			check(head+next+msg("user", "new"), "")
			check(prefix+final+next+done, "")
		} else {
			queued := "{\"type\":\"attachment\",\"attachment\":{\"type\":\"queued_command\",\"origin\":{\"kind\":\"human\"},\"prompt\":\"new\"}}\n"
			check(prefix+queued+reply(answer), "")
			check(head+queued+reply(newer), "")
			check(head+strings.Replace(queued, "human", "peer", 1), answer)
		}
		for _, split := range []bool{false, true} {
			// Each poll reads a complete snapshot, including the previous prefix.
			if split {
				check(head, answer)
			}
			unfinished := strings.Replace(msg("assistant", newer), "end_turn", "tool_use", 1)
			check(head+unfinished+notice+done, answer)
			check(start+msg("user", request)+unfinished+notice+done, "")
			check(head+notice+reply(strings.Replace(newer, "BLOCKED", "UNKNOWN", 1)), answer)
			check(head+notice+reply(strings.TrimSuffix(newer, " abc")), answer)
			check(head+notice, answer)
			check(head+notice+reply("ok"), answer)
			check(head+reply("ok"), answer)
			check(head+notice+reply(newer), newer)
			check(head+notice+reply(newer+"\nquote"), answer)
			check(head+notice+reply(strings.Replace(newer, "abc", "other", 1)), answer)
			for _, boundary := range boundaries {
				check(head+boundary+reply(newer), "")
			}
		}
	}
}
