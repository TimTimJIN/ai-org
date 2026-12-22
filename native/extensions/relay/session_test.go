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
