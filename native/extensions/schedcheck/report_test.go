package schedcheck

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

func conversation(first, command, result string) string {
	return fmt.Sprintf(`{"type":"mode"}
{"type":"user","sessionId":"s1","timestamp":"2026-12-28T01:00:00Z","message":{"content":%q}}
{"type":"assistant","sessionId":"s1","timestamp":"2026-12-28T01:00:05Z","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":%q}}]}}
{"type":"user","sessionId":"s1","timestamp":"2026-12-28T01:00:06Z","message":{"content":[{"type":"text","text":"GO {}"},{"type":"tool_result","tool_use_id":"t1","content":%s}]}}
`, first, command, result)
}

func claudeRun(r io.Reader) (Actual, bool, error) { return ClaudeRun(r, one) }

func TestClaudeRun(t *testing.T) {
	start, begin := `<scheduled-task name="ai-org-next-case" file="x">`, `"C:/t/turn.exe" --config "c" begin "x" ai-org-next-case`
	for _, x := range []struct{ first, command, result, outcome, item string }{
		{start, begin, `"CRON ai-org-next-case */5 * * * *\nGO {\"item\":\"P2-1\"}\n"`, Go, "P2-1"},
		{start, begin, `[{"type":"text","text":"REST 2026-12-28T18:53:03+09:00 x"}]`, Wait, ""},
		{start, begin, `"WAIT 利用枠 80%"`, Wait, ""},
		{start, begin, `"PAUSE x"`, Hold, ""},
		{start, begin, `"ERROR x"`, "", ""},
	} {
		a, ok, err := claudeRun(strings.NewReader(conversation(x.first, x.command, x.result)))
		if err != nil || !ok || a.Task != one || a.Session != "s1" || a.Outcome != x.outcome || a.Item != x.item {
			t.Fatalf("%+v: %+v %v %v", x, a, ok, err)
		}
	}
	if _, _, err := claudeRun(strings.NewReader("{broken\n" + conversation(start, begin, `"GO {}"`))); err == nil {
		t.Fatal("a broken line proves nothing")
	}
	good := conversation(start, begin, `"GO {}"`)
	for _, x := range [][2]string{
		{`"timestamp":"2026-12-28T01:00:05Z",`, ""}, // The turn command without its time.
		{`"2026-12-28T01:00:05Z"`, "null"},
		{`"2026-12-28T01:00:05Z"`, `"x"`},
		{`"2026-12-28T01:00:05Z"`, `"2025-12-28T01:00:05Z"`}, // Long before the conversation began.
		{`"timestamp":"2026-12-28T01:00:00Z",`, ""},
		{`"2026-12-28T01:00:00Z"`, `"x"`},
		{`"user","sessionId":"s1","timestamp":"2026-12-28T01:00:00Z"`, `"user","timestamp":"2026-12-28T01:00:00Z"`},
	} {
		text := strings.Replace(good, x[0], x[1], 1)
		if _, _, err := claudeRun(strings.NewReader(text)); text == good || err == nil {
			t.Fatal("a run without its time or name must not vanish", x)
		}
	}
	if _, ok, _ := claudeRun(strings.NewReader(conversation("see "+start, begin, `"GO {}"`))); ok {
		t.Fatal("a conversation of the user is no scheduled run")
	}
}

// Whatever is not surely another conversation must be an error, not a silence.
func TestClaudeRunHidesNothing(t *testing.T) {
	line := func(kind, more, content string) string {
		return fmt.Sprintf(`{"type":%s,"sessionId":"s1","timestamp":"2026-12-28T01:00:00Z"%s,"message":{"content":%s}}`+"\n", kind, more, content)
	}
	user, assistant := `"user"`, `"assistant"`
	head := line(user, "", `"<scheduled-task name=\"ai-org-next-case\" file=\"x\">"`)
	use := func(id, name, input string) string {
		return line(assistant, "", fmt.Sprintf(`[{"type":"tool_use","id":%s,"name":%s,"input":%s}]`, id, name, input))
	}
	answer := func(id, text string) string {
		raw, _ := json.Marshal(text)
		return line(user, "", fmt.Sprintf(`[{"type":"tool_result","tool_use_id":%s,"content":%s}]`, id, raw))
	}
	const command = `{"command":"turn.exe begin x ai-org-next-case"}`
	next := use(`"n"`, `"Bash"`, `{"command":"./next.sh"}`) // It may begin a turn inside.
	bare := line(user, "", `[{"type":"tool_result","tool_use_id":"n"}]`)
	rest := answer(`"a"`, "REST 2026-12-28T18:53:03+09:00 x")
	begin2 := use(`"a"`, `"Bash"`, `{"command":"turn.exe begin x"}`)
	begin, found := use(`"a"`, `"Bash"`, command), answer(`"a"`, `GO {"item":"P1"}`)
	second := use(`"b"`, `"Bash"`, command) + answer(`"b"`, "REST 2026-12-28T18:53:03+09:00 x")
	for _, x := range []struct{ name, log string }{
		{"empty file", ""},
		{"no message", `{"type":"mode"}` + "\n"},
		{"null start", line(user, "", "null") + begin + found},
		{"start without its content", `{"type":"user","sessionId":"s1","timestamp":"2026-12-28T01:00:00Z"}` + "\n" + begin + found},
		{"number as start", line(user, "", "5") + begin + found},
		{"empty start", line(user, "", `""`) + begin + found},
		{"empty blocks", line(user, "", "[]") + begin + found},
		{"null block", line(user, "", "[null]") + begin + found},
		{"null text", line(user, "", `[{"type":"text","text":null}]`) + begin + found},
		{"empty text", line(user, "", `[{"type":"text","text":""}]`) + begin + found},
		{"blank text", line(user, "", `" \n"`) + begin + found},
		{"empty text with a picture", line(user, "", `[{"type":"text","text":""},{"type":"image"}]`) + begin + found},
		{"schedule after a space", line(user, "", `" <scheduled-task name=\"ai-org-next-case\">"`) + begin + found},
		{"empty command", head + use(`"a"`, `"Bash"`, `{"command":""}`) + found + second},
		{"blank command with another result", head + use(`"a"`, `"Bash"`, `{"command":" "}`) + answer(`"a"`, "x") + second},
		{"begin in a form that nobody knows", head + use(`"a"`, `"PowerShell"`, `{"command":"& $t --config c begin x first"}`) + answer(`"a"`, "x") + second},
		{"another command gave a turn", head + use(`"a"`, `"Bash"`, `{"command":"./next.sh"}`) + answer(`"a"`, "CRON x\nGO {}") + second},
		{"block without its kind", line(user, "", `[{"text":"x"}]`) + begin + found},
		{"start is lost", begin + found},
		{"start of an unknown kind", line("null", "", `"x"`) + begin + found},
		{"schedule without a name", line(user, "", `"<scheduled-task file=\"x\">"`) + begin + found},
		{"begin without its ID", head + use("null", `"Bash"`, command) + found + second},
		{"begin without its tool", head + use(`"a"`, "null", command) + found + second},
		{"begin without its command", head + use(`"a"`, `"Bash"`, `{"command":null}`) + found + second},
		{"begin without its input", head + use(`"a"`, `"PowerShell"`, "null") + found + second},
		{"null content before a begin", head + line(assistant, "", "null") + second},
		{"null block before a begin", head + line(assistant, "", "[null]") + second},
		{"line without its kind before a begin", head + line("null", "", "[]") + second},
		{"start is lost before a result", line(user, "", `[{"type":"tool_result","tool_use_id":"a","content":"GO {\"item\":\"P1\"}"}]`)},
		{"unknown block as start", line(user, "", `[{"type":"x"}]`) + begin + found},
		{"side conversation without its agent", line(user, `,"isSidechain":true`, `"x"`)},
		{"text of the assistant as start", line(assistant, "", `"<scheduled-task name=\"ai-org-next-case\">"`) + begin + found},
		{"begin of another conversation", head + strings.Replace(begin, "s1", "s2", 1) + found},
		{"result of another conversation", head + begin + strings.Replace(second, "s1", "s2", -1)},
		{"result for another conversation with the same ID", head + begin + strings.Replace(answer(`"a"`, "WAIT 利用枠 80%"), "s1", "s2", 1)},
		{"line without its conversation", head + strings.Replace(begin, `"sessionId":"s1",`, "", 1) + found},
		{"begin said by the user", head + strings.Replace(begin, "assistant", "user", 1) + found},
		{"result said by the assistant", head + begin + strings.Replace(found, `"user"`, `"assistant"`, 1)},
		{"result without its time", head + begin + strings.Replace(found, `"timestamp":"2026-12-28T01:00:00Z",`, "", 1)},
		{"result before its begin", head + begin + strings.Replace(found, "T01:00:00Z", "T00:59:00Z", 1)},
		{"a turn after other lines", head + use(`"a"`, `"Bash"`, `{"command":"./next.sh"}`) + answer(`"a"`, "warning\nGO {}") + second},
		{"the same result twice", head + begin + found + found},
		{"the same result twice in one message", head + begin + line(user, "", `[{"type":"tool_result","tool_use_id":"a","content":"WAIT 利用枠 80%"},{"type":"tool_result","tool_use_id":"a","content":"GO {\"item\":\"P1\"}"}]`)},
		{"a second scheduled start with escapes", head + begin + found + strings.ReplaceAll(head, "<", `\u003c`) + second},
		{"a scheduled start with escapes after the user", line(user, "", `"x"`) + strings.ReplaceAll(head, "<", `\u003c`) + begin + found},
		{"a second scheduled start without a name", head + begin + found + line(user, "", `"<scheduled-task>"`)},
		{"broken line after the outcome", head + begin + found + "{x\n"},
		{"broken line after the user", line(user, "", `"x"`) + "{x\n"},
		{"echo of a begin", head + use(`"a"`, `"Bash"`, `{"command":"echo 'turn.exe begin x'"}`) + answer(`"a"`, "WAIT 利用枠 80%") + second},
		{"begin inside a longer command", head + use(`"a"`, `"Bash"`, `{"command":"turn.exe begin x || true"}`) + found},
		{"begin after another command", head + use(`"a"`, `"Bash"`, `{"command":"ls; turn.exe begin x"}`) + found},
		{"begin with a changed output", head + use(`"a"`, `"Bash"`, `{"command":"turn.exe begin x | head"}`) + found},
		{"begin in a substitution", head + use(`"a"`, `"Bash"`, `{"command":"turn.exe begin \"$(./next.sh)\""}`) + found},
		{"begin of another program", head + use(`"a"`, `"Bash"`, `{"command":"./return.exe begin x"}`) + found},
		{"begin of another schedule", head + use(`"a"`, `"Bash"`, `{"command":"turn.exe begin x ai-org-next-case-2"}`) + found},
		{"begin as a comment", head + use(`"a"`, `"Bash"`, `{"command":"# turn.exe begin x"}`) + found},
		{"unreadable result before a begin", head + use(`"a"`, `"Bash"`, `{"command":"ls"}`) + line(user, "", `[{"type":"tool_result","tool_use_id":"a","content":[null]}]`) + second},
		{"a lost result in the scheduled start", line(user, "", `[{"type":"text","text":"<scheduled-task name=\"ai-org-next-case\">"},{"type":"tool_result","tool_use_id":"z","content":"GO {\"item\":\"P1\"}"}]`) + second},
		{"a picture in the scheduled start", line(user, "", `[{"type":"text","text":"<scheduled-task name=\"ai-org-next-case\">"},{"type":"image"}]`) + second},
		{"result without its command after the begin", head + begin + answer(`"z"`, `GO {"item":"P1"}`) + answer(`"a"`, "REST 2026-12-28T18:53:03+09:00 x")},
		{"result without its command before the begin", head + answer(`"z"`, "x") + begin + found},
		{"result without its command after the outcome", head + begin + found + answer(`"z"`, "x")},
		{"another result twice", head + use(`"c"`, `"Bash"`, `{"command":"ls"}`) + answer(`"c"`, "x") + answer(`"c"`, "x") + begin + found},
		{"a call of an unknown kind", head + line(assistant, "", `[{"type":"x_tool_use","id":"z"}]`) + begin + found},
		{"the review: an earlier call answers after the begin", head + next + begin + answer(`"n"`, `GO {"item":"P1"}`) + rest},
		{"an earlier call answers after the outcome", head + next + begin + rest + answer(`"n"`, `GO {"item":"P1"}`)},
		{"an earlier call never answers", head + next + begin + rest},
		{"an earlier call answers without content", head + next + bare + begin + rest},
		{"an earlier call answers without content, late", head + next + begin + bare + rest},
		{"an earlier call answers null", head + next + strings.Replace(bare, `"n"}`, `"n","content":null}`, 1) + begin + rest},
		{"a wide space before the answer", head + next + answer(`"n"`, "\u3000GO {}") + begin + rest},
		{"a wide space after the answer", head + next + answer(`"n"`, "GO\u3000{}") + begin + rest},
		{"a wide space before a wait", head + next + answer(`"n"`, "\u3000WAIT x") + begin + found},
		{"a wide space after a wait", head + next + answer(`"n"`, "WAIT\u3000x") + begin + found},
		{"an earlier wait after the begin", head + next + begin + answer(`"n"`, "WAIT x") + found},
		{"a mark before the answer", head + next + answer(`"n"`, "\ufeff> GO {}") + begin + rest},
		{"an earlier call in the message of the begin", head + line(assistant, "", `[{"type":"tool_use","id":"n","name":"Bash","input":{"command":"./next.sh"}},{"type":"tool_use","id":"a","name":"Bash","input":`+command+`}]`) + rest + answer(`"n"`, "GO {}")},
		{"work after a wait", head + begin + rest + next + answer(`"n"`, `GO {"item":"P1"}`)},
		{"work from a later call before the wait", head + begin + next + answer(`"n"`, `GO {"item":"P1"}`) + rest},
		{"an earlier call with a harmless answer", head + next + answer(`"n"`, "x") + begin + found},
		{"an earlier call of another tool", head + use(`"n"`, `"x"`, `{}`) + answer(`"n"`, "x") + begin + found},
		{"the review: work after other words", head + next + answer(`"n"`, `結果: GO {"item":"P1"}`) + begin + rest},
		{"the review: work in color", head + next + answer(`"n"`, "\x1b[32mGO\x1b[0m {}") + begin + rest},
		{"work after other words after a wait", head + begin + rest + next + answer(`"n"`, `結果: GO {"item":"P1"}`)},
		{"work in color after a wait", head + begin + rest + next + answer(`"n"`, "\x1b[32mGO\x1b[0m {}")},
		{"the review: a later begin never answers", head + begin + rest + use(`"b"`, `"Bash"`, command)},
		{"a later begin after a wait", head + begin + rest + use(`"b"`, `"Bash"`, command) + answer(`"b"`, "x")},
		{"a later begin in an unknown form", head + begin + rest + use(`"b"`, `"Bash"`, `{"command":"$t begin x"}`) + answer(`"b"`, "x")},
		{"a second begin after two minutes", head + begin + rest + strings.ReplaceAll(second, "T01:00:00Z", "T01:02:00Z")},
		{"an early call with a late answer", head + begin + rest + next + strings.ReplaceAll(answer(`"n"`, "GO {}"), "T01:00:00Z", "T01:09:00Z")},
		{"a second begin without its time", head + begin + rest + strings.ReplaceAll(second, `"timestamp":"2026-12-28T01:00:00Z",`, "")},
		{"a later begin after a stop", head + begin + answer(`"a"`, "PAUSE x") + use(`"b"`, `"Bash"`, command) + answer(`"b"`, "x")},
		{"a later begin before the wait", head + begin + use(`"b"`, `"Bash"`, command) + rest + answer(`"b"`, "x")},
		{"a later command never answers after a wait", head + begin + rest + next},
		{"the review: a mark before the start", line(user, "", `"\ufeff<scheduled-task name=\"ai-org-next-case\">"`) + begin + found},
		{"a word before the start", line(user, "", `"x <scheduled-task name=\"ai-org-next-case\">"`) + begin + found},
		{"color before the start", line(user, "", `"\u001b[1m<scheduled-task name=\"ai-org-next-case\">"`) + begin + found},
		{"a mark before a second start", head + begin + found + line(user, "", `"\ufeff<scheduled-task name=\"ai-org-next-case\">"`)},
		{"a mark before a start after the user", line(user, "", `"x"`) + line(user, "", `"\u200b<scheduled-task name=\"ai-org-next-case\">"`)},
		{"the review: work right after a letter", head + begin + rest + next + answer(`"n"`, `xGO {"item":"P1"}`)},
		{"work after a digit and marks", head + begin + rest + next + answer(`"n"`, `1GO => {"item":"P1"}`)},
		{"the review: an empty answer after a wait", head + begin + rest + next + answer(`"n"`, "")},
		{"a blank answer after a wait", head + begin + rest + next + answer(`"n"`, " \n\u3000")},
		{"no blocks as answer after a wait", head + begin + rest + next + strings.Replace(bare, `"n"}`, `"n","content":[]}`, 1)},
		{"a picture as answer after a wait", head + begin + rest + next + strings.Replace(bare, `"n"}`, `"n","content":[{"type":"text","text":"x"},{"type":"image"}]}`, 1)},
		{"the review: color before a start after the user", line(user, "", `"x"`) + line(user, "", `"\u001b[1m<scheduled-task name=\"ai-org-next-case\">"`) + begin + found},
		{"the user quotes a start later", line(user, "", `"x"`) + line(user, "", `"see <scheduled-task name="`)},
		{"a start inside the text of a start", line(user, "", `"<scheduled-task name=\"ai-org-next-case\"> x <scheduled-task name=\"ai-org-next-case-2\">"`) + begin + found},
		{"the review: a result before its call", head + begin + rest + strings.ReplaceAll(next, "T01:00:00Z", "T01:02:01Z") + strings.ReplaceAll(answer(`"n"`, `GO {"item":"P1"}`), "T01:00:00Z", "T01:01:00Z")},
		{"a result without its time", head + begin + rest + next + strings.Replace(answer(`"n"`, "x"), `"timestamp":"2026-12-28T01:00:00Z",`, "", 1)},
		{"a later call without its time", head + begin + rest + strings.Replace(next, `"timestamp":"2026-12-28T01:00:00Z",`, "", 1) + answer(`"n"`, "x")},
		{"a later call before the launch", head + begin + rest + strings.Replace(next, "T01:00:00Z", "T00:59:00Z", 1) + answer(`"n"`, "x")},
		{"the review: only color after a wait", head + begin + rest + next + answer(`"n"`, "\x1b[0m")},
		{"only marks after a wait", head + begin + rest + next + answer(`"n"`, "\u200b-- \x00")},
		{"a title of the window after a wait", head + begin + rest + next + answer(`"n"`, "\x1b]0;title\x07")},
		{"another command with the ID of the begin", head + begin + use(`"a"`, `"Bash"`, `{"command":"cat x"}`) + answer(`"a"`, "WAIT 利用枠 80%")},
		{"two commands with one ID", head + use(`"c"`, `"Bash"`, `{"command":"ls"}`) + use(`"c"`, `"Bash"`, `{"command":"ls"}`) + begin + found},
		{"one ID twice in one message", head + line(assistant, "", `[{"type":"tool_use","id":"a","name":"Bash","input":`+command+`},{"type":"tool_use","id":"a","name":"Bash","input":{"command":"ls"}}]`) + found},
		{"scheduled start after a text", line(user, "", `[{"type":"text","text":"x"},{"type":"text","text":"<scheduled-task name=\"ai-org-next-case\">"}]`) + begin + found},
		{"two scheduled starts in one message", line(user, "", `[{"type":"text","text":"<scheduled-task name=\"ai-org-next-case\">"},{"type":"text","text":"<scheduled-task name=\"ai-org-next-case-2\">"}]`) + begin + found},
		{"a second scheduled start after a text", head + begin + found + line(user, "", `[{"type":"text","text":"x"},{"type":"text","text":" <scheduled-task name=\"ai-org-next-case\">"}]`)},
		{"a scheduled start after a text in a conversation of the user", line(user, "", `"x"`) + line(user, "", `[{"type":"text","text":"x"},{"type":"text","text":"<scheduled-task name=\"ai-org-next-case\">"}]`)},
		{"no name of the second schedule", strings.Replace(head, "next-case", "next-case-2", 1) + begin2 + found},
		{"a second scheduled start before the begin", head + head + begin + found},
		{"a second scheduled start", head + begin + found + head + second},
		{"a second scheduled start that is broken", head + begin + found + `{"type":"user","message":{"content":"<scheduled-task name=`},
		{"a scheduled start after the user", line(user, "", `"x"`) + head + begin + found},
		{"the review: a mark inside work after a wait", head + begin + rest + next + answer(`"n"`, "G\u200bO {\"item\":\"P1\"}")},
		{"the review: work in two blocks after a wait", head + begin + rest + next + strings.Replace(bare, `"n"}`, `"n","content":[{"type":"text","text":"G"},{"type":"text","text":"O {}"}]}`, 1)},
		{"work of another tool in two blocks after a wait", head + begin + rest + use(`"n"`, `"x"`, `{}`) + strings.Replace(bare, `"n"}`, `"n","content":[{"type":"text","text":"GO"},{"type":"text","text":"{}"}]}`, 1)},
		{"an accent inside work after a wait", head + begin + rest + next + answer(`"n"`, "G\u0301O {}")},
		{"work written over after a wait", head + begin + rest + next + answer(`"n"`, "GX\bO {}")},
		{"a command in the background after a wait", head + begin + rest + use(`"n"`, `"Bash"`, `{"command":"./next.sh","run_in_background":true}`) + answer(`"n"`, "started")},
		{"a command in the background before a wait", head + use(`"n"`, `"Bash"`, `{"command":"./next.sh","run_in_background":true}`) + answer(`"n"`, "started") + begin + rest},
		{"a mark inside a start", line(user, "", `"<scheduled\u200b-task name=\"ai-org-next-case\">"`) + begin + found},
		{"a start in two blocks", line(user, "", `[{"type":"text","text":"<scheduled"},{"type":"text","text":"-task name=\"ai-org-next-case\">"}]`) + begin + found},
		{"a mark inside a second start", head + begin + found + line(user, "", `"<sched\u200buled-task name=\"x\">"`)},
		{"the review: a result with its content twice", head + begin + strings.Replace(found, `"content":"GO`, `"content":"WAIT 利用枠 80%","content":"GO`, 1)},
		{"a result with its content twice in another case", head + begin + strings.Replace(found, `"content":"GO`, `"Content":"WAIT 利用枠 80%","content":"GO`, 1)},
		{"a result with its content twice with an escape", head + begin + strings.Replace(found, `"content":"GO`, `"c\u006fntent" : "WAIT 利用枠 80%","content":"GO`, 1)},
		{"an item twice", head + begin + strings.Replace(found, `"timestamp"`, `"TIMESTAMP":"2026-12-28T01:00:00Z","timestamp"`, 1)},
		{"the review: another tool after a wait never answers", head + begin + rest + use(`"n"`, `"x"`, `{}`)},
		{"another tool after a stop never answers", head + begin + answer(`"a"`, "PAUSE x") + use(`"n"`, `"x"`, `{}`)},
		{"another tool before the answer of the begin never answers", head + begin + use(`"n"`, `"x"`, `{}`) + rest},
		{"another agent after a wait", head + begin + rest + use(`"n"`, `"Agent"`, `{"prompt":"x"}`) + answer(`"n"`, "done")},
		{"another tool in the background after a wait", head + begin + rest + use(`"n"`, `"x"`, `{"run_in_background":true}`) + answer(`"n"`, "started")},
		{"nobody knows whether a command is in the background", head + begin + rest + use(`"n"`, `"Bash"`, `{"command":"./next.sh","run_in_background":null}`) + answer(`"n"`, "started")},
		{"a slow command goes to the background after a wait", head + begin + rest + next + answer(`"n"`, "Command running in background with ID: x")},
		{"the review: nobody knows whether the begin failed", head + begin + strings.Replace(found, `"tool_use_id"`, `"is_error":null,"tool_use_id"`, 1)},
		{"nobody knows whether another command failed", head + begin + rest + next + strings.Replace(answer(`"n"`, "x"), `"tool_use_id"`, `"is_error":null,"tool_use_id"`, 1)},
		{"nobody knows whether it is a side conversation", line(user, `,"isSidechain":null`, `"x"`)},
		{"a null agent", line(user, `,"agentId":null`, `"x"`)},
		{"a null conversation after the user", line(user, "", `"x"`) + `{"type":"user","sessionId":null,"message":{"content":"x"}}` + "\n"},
		{"a null kind of another line", head + begin + found + `{"type":null}` + "\n"},
		{"a null tool", head + begin + rest + use(`"n"`, "null", `{}`) + answer(`"n"`, "x")},
		{"the review: the begin itself in the background", head + strings.Replace(begin, `ai-org-next-case"}`, `ai-org-next-case","run_in_background":true}`, 1) + rest},
		{"the review: nobody knows whether the begin is in the background", head + strings.Replace(begin, `ai-org-next-case"}`, `ai-org-next-case","run_in_background":null}`, 1) + rest},
		{"the begin in the background stops", head + strings.Replace(begin, `ai-org-next-case"}`, `ai-org-next-case","run_in_background":"x"}`, 1) + answer(`"a"`, "PAUSE x")},
		{"the begin itself goes to the background", head + begin + answer(`"a"`, "PAUSE x, still running in the background")},
		{"the review: a later call and its work in lines of an unknown kind", head + begin + rest + strings.ReplaceAll(strings.ReplaceAll(next+answer(`"n"`, `GO {"item":"P1"}`), assistant, `"x"`), user, `"y"`)},
		{"a later call in a line of an unknown kind", head + begin + rest + strings.Replace(next, assistant, `"x"`, 1)},
		{"a result in a line of an unknown kind", head + begin + rest + strings.Replace(answer(`"n"`, "x"), user, `"x"`, 1)},
		{"a message of an unknown kind", head + begin + rest + line(`"x"`, "", `"x"`)},
		{"a call deep in a line of an unknown kind", head + begin + rest + `{"type":"x","y":[{"Type":"server_tool_\u0075se"}]}` + "\n"},
		{"the ID of a call in a line of an unknown kind", head + begin + rest + `{"type":"x","y":{"Tool_use_id":"n"}}` + "\n"},
		{"a second start in a line of an unknown kind", head + begin + found + `{"type":"x","y":"<sched\u200buled-task name="}` + "\n"},
		{"a start in a line of an unknown kind after the user", line(user, "", `"x"`) + strings.Replace(head, user, `"x"`, 1)},
		{"a call of another case of the kind", head + begin + rest + strings.Replace(next, assistant, `"Assistant"`, 1)},
		{"a side conversation inside a run that waited", head + begin + rest + line(assistant, `,"isSidechain":true,"agentId":"a"`, `[{"type":"tool_use","id":"n","name":"Bash","input":{}}]`)},
		{"result without its ID", head + begin + answer("null", `GO {}`) + second},
	} {
		if a, ok, err := claudeRun(strings.NewReader(x.log)); err == nil {
			t.Errorf("%s: %+v %v", x.name, a, ok)
		}
	}
	for _, x := range []struct {
		name, log, outcome string
		ok                 bool
	}{
		{"the first begin counts", head + begin + found + second, Go, true},
		{"no name of the first schedule", head + begin2 + found, Go, true},
		{"work after work", head + begin + found + next + answer(`"n"`, `GO {"item":"P2"}`), Go, true},
		{"a wait after work", head + begin + found + next + answer(`"n"`, "WAIT x"), Go, true},
		{"another tool is called too late to matter", head + begin + rest + strings.ReplaceAll(use(`"n"`, `"Agent"`, `{}`), "T01:00:00Z", "T01:02:01Z"), Wait, true},
		{"another tool after work never answers", head + begin + found + use(`"n"`, `"x"`, `{}`), Go, true},
		{"a call that says it is not in the background", head + begin + rest + use(`"n"`, `"Bash"`, `{"command":"ls","run_in_background":false}`) + answer(`"n"`, "x"), Wait, true},
		{"another tool tells about the background", head + begin + rest + use(`"n"`, `"x"`, `{}`) + answer(`"n"`, "runs in the background"), Wait, true},
		{"a command that says it did not fail", head + begin + strings.Replace(found, `"tool_use_id"`, `"is_error":false,"tool_use_id"`, 1), Go, true},
		{"the user goes on with the conversation later", head + begin + rest + strings.ReplaceAll(line(user, "", `"x"`)+second+next, "T01:00:00Z", "T01:02:01Z") + strings.ReplaceAll(answer(`"n"`, "GO {}"), "T01:00:00Z", "T01:03:00Z"), Wait, true},
		{"another tool answers with nothing", head + begin + rest + use(`"n"`, `"x"`, `{}`) + answer(`"n"`, ""), Wait, true},
		{"a harmless command after a wait", head + begin + rest + next + answer(`"n"`, "GOOD {}"), Wait, true},
		{"a begin after work never answers", head + begin + found + use(`"b"`, `"Bash"`, command), Go, true},
		{"the begin says it is not in the background", head + strings.Replace(begin, `ai-org-next-case"}`, `ai-org-next-case","run_in_background":false}`, 1) + rest, Wait, true},
		{"the begin in the background found work", head + strings.Replace(begin, `ai-org-next-case"}`, `ai-org-next-case","run_in_background":true}`, 1) + found, Go, true},
		{"a harmless line of an unknown kind", head + begin + rest + `{"type":"x","y":["tool_use",null,1,{"type":"text"}]}` + "\n", Wait, true},
		{"lines that repeat a message", head + begin + rest + `{"type":"api-request-blob","message":{"content":[{"type":"tool_use","id":"n"}]}}` + "\n" + `{"type":"data-flow-records","records":[{"tool_use_id":"n"}]}` + "\n" + `{"type":"queue-operation","content":"<scheduled-task name="}` + "\n" + `{"type":"call-started","input":{"type":"tool_use"}}` + "\n", Wait, true},
		{"a message of an unknown kind to the user", line(user, "", `"x"`) + line(`"x"`, "", `"x"`), "", false},
		{"no begin", head + use(`"a"`, `"Bash"`, `{"command":"ls"}`) + answer(`"a"`, "x"), "", true},
		{"single quotes", head + use(`"a"`, `"PowerShell"`, `{"command":"& 'C:/t/turn.exe' --config c begin x ai-org-next-case"}`) + found + second, Go, true},
		{"several lines", head + use(`"a"`, `"Bash"`, `{"command":"C:/t/turn.exe --config c \\\n begin x ai-org-next-case"}`) + found + second, Go, true},
		{"the first begin has no result", head + begin + second, "", true},
		{"text of the user", line(user, "", `"x"`) + begin + found, "", false},
		{"picture of the user", line(user, "", `[{"type":"image"}]`) + begin + found, "", false},
		{"late result", head + begin + strings.Replace(found, "T01:00:00Z", "T01:02:01Z", 1), "", true},
		{"the schedule is only quoted later", head + begin + found + use(`"z"`, `"Bash"`, `{"command":"cat x"}`) + answer(`"z"`, "<scheduled-task name="), Go, true},
		{"python", head + use(`"a"`, `"Bash"`, `{"command":"PYTHONUTF8=1 python \"C:/a b/turn.py\" begin k7m2q9xd"}`) + found, Go, true},
		{"session from a variable", head + use(`"a"`, `"Bash"`, `{"command":"\"C:/t/turn.exe\" --config \"C:/t/config.json\" begin \"${CLAUDE_CODE_SESSION_ID:0:8}\" ai-org-next-case"}`) + found, Go, true},
		{"two blocks as result", head + begin + line(user, "", `[{"type":"tool_result","tool_use_id":"a","content":[{"type":"text","text":"WAIT 利用枠 80%"},{"type":"text","text":"GO {\"item\":\"P1\"}"}]}]`), "", true},
		{"result with a picture", head + begin + line(user, "", `[{"type":"tool_result","tool_use_id":"a","content":[{"type":"text","text":"WAIT 利用枠 80%"},{"type":"image"}]}]`), "", true},
		{"block of an unknown kind as result", head + begin + line(user, "", `[{"type":"tool_result","tool_use_id":"a","content":[{"type":"x","text":"WAIT 利用枠 80%"}]}]`), "", true},
		{"failed command", head + begin + strings.Replace(found, `"tool_use_id"`, `"is_error":true,"tool_use_id"`, 1), "", true},
		{"side conversation", line(user, `,"isSidechain":true,"agentId":"a"`, "null"), "", false},
	} {
		a, ok, err := claudeRun(strings.NewReader(x.log))
		if err != nil || ok != x.ok || a.Outcome != x.outcome {
			t.Errorf("%s: %+v %v %v", x.name, a, ok, err)
		}
	}
}

// Only a whole answer of the turn command shows an outcome.
func TestOutcome(t *testing.T) {
	const cron, work = "CRON a */5 * * * *", `GO {"item":"P1"}`
	for _, out := range []string{ // The review: work inside another answer.
		"CRON x " + work + "\nWAIT 利用枠 80%", "PAUSE x " + work, "WAIT 利用枠 " + work, "REST 2026-12-28T18:53:03+09:00 x" + work,
		cron + " " + work + "\nPAUSE x", "CRON a\nPAUSE x", "CRON a * * * *\nPAUSE x", "CRON a x * * * *\nPAUSE x", "CRON\nPAUSE x",
		"PAUSE \x1b[1mx", "PAUSE x\x00", "PAUSE x\rGO",
	} {
		if got, _ := outcome(out); got != "" {
			t.Errorf("%q: %q", out, got)
		}
	}
	for _, out := range []string{cron + "\nPAUSE x", "CRON ai-org-next-case-2 2-59/5 1,2 * * 0\r\nPAUSE x\r\n"} {
		if got, _ := outcome(out); got != Hold {
			t.Errorf("%q: %q", out, got)
		}
	}
	// These answers do not tell whether there was work.
	for _, out := range []string{"WAIT すでに担当中", "WAIT 順番表が使用中", `WAIT 知らない定期実行 ["x"]`, "WAIT この会話の番ではない", "WAIT x"} {
		if got, _ := outcome(out); got != "" {
			t.Errorf("%q: %q", out, got)
		}
	}
	for out, kind := range map[string]string{
		"CRON a * * * * *\nCRON b * * * * *\nGO {\"item\":\"P1\"}\n\n": Go,
		"REST 2026-12-28T18:53:03+09:00 x":                             Wait,
		"WAIT 利用枠 80%":                                                 Wait,
		"PAUSE x":                                                      Hold,
		"":                                                             "", "x": "", "CRON a": "", "GO": "", "GO {": "", "GO {}": "", "GO null": "", "GO []": "", `GO {"item":5}`: "", `GO {"item":" "}`: "",
		`GO {"item":"P1"} x`: "", `GO {"item":"P1"}` + "\nWAIT 利用枠 80%": "", "WAIT 利用枠 80%\n" + `GO {"item":"P1"}`: "", "WAIT 利用枠 80%\nCRON a": "", "WAIT 利用枠 80%\ny": "",
		"warning\nWAIT 利用枠 80%": "", "WAIT": "", "PAUSE": "", "REST": "", "REST x": "", "REST 2026-12-28T18:53:03+09:00": "", "WAITING x": "", "wait x": "",
	} {
		if got, item := outcome(out); got != kind || (item != "") != (kind == Go) {
			t.Errorf("%q: %q %q", out, got, item)
		}
	}
}

// The turn command began later than the conversation. What counts is the start,
// because that is what a check would have held back.
func TestRunBeginsAtItsLaunch(t *testing.T) {
	log := conversation(`<scheduled-task name="ai-org-next-case">`, "turn.exe begin x", `"WAIT 利用枠 80%"`)
	a, ok, err := claudeRun(strings.NewReader(strings.Replace(log, "01:00:05Z", "01:00:06Z", 1)))
	if err != nil || !ok || a.Outcome != Wait || !a.At.Equal(time.Date(2026, 12, 28, 1, 0, 0, 0, time.UTC)) || !a.Shown.Equal(a.At.Add(6*time.Second)) {
		t.Fatalf("%+v %v %v", a, ok, err)
	}
}

const target = "a595a5a5-65d5-4170-a048-13020ede00d1"

func codexLog(trigger, id string) string {
	return fmt.Sprintf(`{"type":"session_meta","timestamp":"2026-12-28T01:00:00Z","payload":{"id":"c1"}}
{"type":"event_msg","timestamp":"2026-12-28T01:00:01Z","payload":{"type":"task_started","turn_attribution":{"turn_trigger":%q}}}
{"type":"response_item","timestamp":"2026-12-28T01:00:01Z","payload":{"type":"message","content":[{"text":"Automation ID: 00000000-0000-0000-0000-000000000000"}]}}
{"type":"response_item","timestamp":"2026-12-28T01:00:01Z","payload":{"type":"function_call_output","name":"automation_run","namespace":"agent","output":%q}}
`, trigger, id)
}

func TestCodexRun(t *testing.T) {
	for _, x := range []struct{ trigger, output, by string }{
		{"automation_cron_scheduled", "Automation: x\nAutomation ID: " + target + "\nAutomation memory: y", target},
		{"automation_cron_scheduled", "x", "?"},
		{"automation_cron_scheduled", "Automation ID: " + strings.Repeat("-", 36), "?"},
		{"automation_cron_scheduled", "Automation ID: " + strings.ReplaceAll(target, "-", "0"), "?"},
		{"automation_cron_scheduled", "Automation ID: " + target + "\nAutomation ID: 00000000-0000-0000-0000-000000000000", "?"},
		{"", "x", "?"}, // Nobody knows what started it.
		{"composer", "x", ""},
	} {
		a, by, _, err := CodexRun(strings.NewReader(codexLog(x.trigger, x.output)))
		if err != nil || by != x.by || a.Session != "c1" || a.Outcome != "" {
			t.Fatal(x, a, by, err)
		}
	}
	for _, bad := range []string{"", "{x\n"} {
		if _, _, _, err := CodexRun(strings.NewReader(bad)); err == nil {
			t.Fatal("no record")
		}
	}
	good := codexLog("automation_cron_scheduled", "Automation ID: "+target)
	for _, x := range [][2]string{
		{`"session_meta","timestamp":"2026-12-28T01:00:00Z"`, `"session_meta"`},
		{`"timestamp":"2026-12-28T01:00:00Z"`, `"timestamp":"x"`},
		{`"turn_attribution":{`, `"turn_attribution":5,"x":{`},
	} {
		text := strings.Replace(good, x[0], x[1], 1)
		if _, _, _, err := CodexRun(strings.NewReader(text)); text == good || err == nil {
			t.Fatal(x)
		}
	}
	if _, by, _, err := CodexRun(strings.NewReader(good[:strings.Index(good, "\n")+1])); by != "?" || err != nil {
		t.Fatal("no start is shown", by, err)
	}
	work, err := Ledger(strings.NewReader(`{"item":"P2-1","model":"Codex","event":"start","at":"2026-12-28T10:00:00+09:00"}
{"item":"P2-1","model":"Codex","event":"end","at":"2026-12-28T10:01:00+09:00"}
{"item":"P2-2","model":"Claude","event":"start","at":"2026-12-28T10:00:00+09:00"}
`))
	if err != nil || len(work) != 1 || work[0].Item != "P2-1" {
		t.Fatal(work, err)
	}
	if _, err := Ledger(strings.NewReader("{x\n")); err == nil {
		t.Fatal("broken ledger")
	}
}

func codexStart(trigger, stamp string) string {
	return fmt.Sprintf(`{"type":"event_msg","timestamp":%q,"payload":{"type":"task_started","turn_attribution":{"turn_trigger":%q}}}`+"\n", stamp, trigger)
}

func codexOutput(text string, stamp ...string) string {
	return fmt.Sprintf(`{"type":"response_item","timestamp":%q,"payload":{"type":"function_call_output","name":"automation_run","namespace":"agent","output":%q}}`+"\n", append(stamp, "2026-12-28T01:00:02Z")[0], text)
}

// Only the exact form of a scheduled conversation names its automation.
func TestCodexRunNamesOneAutomation(t *testing.T) {
	const meta, cron = `{"type":"session_meta","timestamp":"2026-12-28T01:00:00Z","payload":{"id":"c1"}}` + "\n", "automation_cron_scheduled"
	const early, late, named = "2026-12-28T01:00:01Z", "2026-12-29T01:00:00Z", "2026-12-28T01:00:02Z"
	id, foreign := codexOutput("Automation ID: "+target), codexOutput("Automation ID: 00000000-0000-0000-0000-000000000000")
	filler := strings.Repeat(`{"type":"response_item","payload":{"type":"message"}}`+"\n", 300)
	start := codexStart(cron, early)
	for _, x := range []struct{ name, log, by, doubt string }{
		{"scheduled", start + id, target, ""},
		{"scheduled, then used by the user", start + id + codexStart("composer", late), target, ""},
		{"user", codexStart("composer", early), "", ""},
		{"heartbeat in a conversation of the user", codexStart("composer", early) + codexStart("automation_heartbeat_scheduled", late) + codexOutput("x"), "", ""},
		{"no start", "", "?", "2026-12-28T01:00:00Z"},
		{"start without its kind", codexStart("", early) + id, "?", named},
		{"no start but a name", id, "?", "2026-12-28T01:00:02Z"},
		{"no name", start, "?", early},
		{"two names on two lines", start + id + foreign, "?", named},
		{"two names, far apart", start + id + filler + foreign, "?", named},
		{"names in a conversation of the user, the last one late", codexStart("composer", early) + id + codexOutput("Automation ID: 00000000-0000-0000-0000-000000000000", late), "?", late},
		{"times out of order", codexStart("composer", early) + codexOutput("Automation ID: "+target, late) + foreign, "?", late},
		{"starts out of order", codexStart(cron, late) + codexStart("", early), "?", late},
		{"output of an unknown kind", start + strings.Replace(id, `"function_call_output"`, "null", 1) + id, "?", named},
		{"a later start without its kind", start + id + filler + codexStart("", late), "?", late},
		{"the same automation twice", start + id + codexStart(cron, late) + codexOutput("Automation ID: "+target, late), "?", late},
		{"scheduled inside a conversation of the user", codexStart("composer", early) + codexStart(cron, late) + codexOutput("Automation ID: "+target, late), "?", late},
		{"a name in a conversation of the user", codexStart("composer", early) + id, "?", "2026-12-28T01:00:02Z"},
		{"second output without a name", start + id + codexOutput("x"), "?", named},
		{"an output that cannot be read in a conversation of the user", codexStart("composer", early) + strings.Replace(codexOutput("x"), `"output":"x"`, `"output":null`, 1), "?", named},
		{"a mark in the name in a conversation of the user", codexStart("composer", early) + codexOutput("Automation\u200b ID: "+target), "?", named},
		{"a start that lost its kind in a conversation of the user", codexStart("composer", early) + strings.Replace(codexStart(cron, late), `"type":"task_started"`, `"x":1`, 1), "?", late},
		{"a start that lost its kind and its trigger", codexStart("composer", early) + strings.NewReplacer(`"type":"task_started"`, `"x":1`, cron, "").Replace(codexStart(cron, late)), "?", late},
		{"scheduled before the conversation", codexStart(cron, "2026-12-28T00:59:59Z") + id, "?", named},
		{"scheduled long after the start", codexStart(cron, "2026-12-28T01:02:01Z") + codexOutput("Automation ID: "+target, late), "?", late},
	} {
		a, by, doubt, err := CodexRun(strings.NewReader(meta + x.log))
		want, _ := time.Parse(time.RFC3339, x.doubt)
		if err != nil || by != x.by || !doubt.Equal(want) || a.At.Format(time.RFC3339) != "2026-12-28T01:00:00Z" {
			t.Errorf("%s: %q %v %+v %v", x.name, by, doubt, a, err)
		}
	}
	if _, _, _, err := CodexRun(strings.NewReader(meta + start + codexOutput("x", "0001-01-01T00:00:00Z"))); err == nil {
		t.Fatal("an output without its time")
	}
	if _, _, _, err := CodexRun(strings.NewReader(meta + codexStart(cron, "0001-01-01T00:00:00Z") + id)); err == nil {
		t.Fatal("a start without its time")
	}
	user := codexStart("composer", early)
	for _, x := range [][2]string{{codexStart(cron, late), `"task_started"`}, {codexStart(cron, late), `"event_msg"`}, {codexStart(cron, late), `"` + cron + `"`}, {id, `"automation_run"`}, {id, `"function_call_output"`}} {
		if _, by, _, err := CodexRun(strings.NewReader(meta + user + strings.Replace(x[0], x[1], "null", 1))); err == nil && by != "?" {
			t.Errorf("null instead of %s", x[1])
		}
	}
}

// An escape in a name must not hide a start of an automation.
func TestCodexRunReadsEscapes(t *testing.T) {
	plain := codexLog("user", target)
	log := plain + strings.ReplaceAll(codexStart("automation_cron_scheduled", "2026-12-28T02:00:00Z"), "task_started", `task\u005fstarted`)
	if _, by, _, err := CodexRun(strings.NewReader(log)); err != nil || by != "?" {
		t.Fatalf("%q %v", by, err)
	}
}

// The decoder would keep only the last of two keys.
func TestUnique(t *testing.T) {
	for raw, ok := range map[string]bool{
		`{"a":1,"b":{"a":1},"c":[{"a":1},{"a":1}],"d":"a","e":"\"a\":"}`: true, `[]`: true, `"a"`: true, `{"a":["a","a"],"":0}`: true,
		`{"a":1,"a":1}`: false, `{"a":1,"A":1}`: false, `{"a":{},"\u0061" :1}`: false, `[{"x":{"a":[],"a":1}}]`: false, `{"k":1,"\u212a":1}`: false, `{"s":1,"ſ":1}`: false,
		`{"a":1,"a"` + strings.Repeat(" ", 99) + `:1}`: false, `{"":1,"":1}`: false, `{"\\":1,"\\":1}`: false,
	} {
		if !json.Valid([]byte(raw)) || (unique([]byte(raw)) == nil) != ok {
			t.Error(raw)
		}
	}
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	raw, _ := json.Marshal(Record{At: at, Verdicts: []Verdict{said(Go, at)}})
	for _, x := range [][2]string{{`"verdict":`, `"verdict":"WAIT","verdict":`}, {`"launch":`, `"Launch":false,"launch":`}, {`"ms":`, `"ms":1,"ms":`}} {
		text := strings.Replace(string(raw), x[0], x[1], 1)
		if _, err := ReadRecord([]byte(text)); err == nil || text == string(raw) {
			t.Error(text)
		}
	}
	if _, err := Ledger(strings.NewReader(`{"item":"P2-1","model":"Codex","event":"end","event":"start","at":"2026-12-28T10:00:00+09:00"}`)); err == nil {
		t.Error("ledger")
	}
	if kind, _ := outcome(`GO {"item":"P1","item":"P2"}`); kind != "" {
		t.Error("the answer of the turn command")
	}
}

// Nobody knows yet whether a conversation that still moves ran at that time.
func TestSettleWaitsForMovingConversations(t *testing.T) {
	at := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	for _, moving := range []bool{false, true} {
		all := []Session{{Actual: Actual{Task: CodexTask, At: at}, End: at.Add(time.Hour)}, {Actual: Actual{At: at, Running: moving}, End: at.Add(time.Minute)}}
		Settle(all, []Work{{"P1", at.Add(2 * time.Minute)}})
		if (all[0].Outcome == Go) == moving || !moving && !all[0].Shown.Equal(at.Add(2*time.Minute)) {
			t.Errorf("%v: %+v", moving, all[0])
		}
	}
	all := []Session{{Actual: Actual{Task: CodexTask, At: at, Running: true}, End: at.Add(time.Minute)}}
	if Settle(all, []Work{{"P1", at.Add(2 * time.Minute)}}); all[0].Outcome != "" {
		t.Error("a start after the last sign of a conversation")
	}
}

func TestSettle(t *testing.T) {
	at := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	part := func(task string, from, to int) Session {
		return Session{Actual: Actual{Task: task, At: at.Add(time.Duration(from) * time.Minute)}, End: at.Add(time.Duration(to) * time.Minute)}
	}
	all := []Session{part(CodexTask, 0, 5), part(CodexTask, 10, 15), part("", 12, 40), part("", 50, 55), part(CodexTask, 60, 65), part("", 70, 80), part(CodexTask, 75, 85), part(CodexTask, 78, 90)}
	Settle(all, []Work{{"P1", at.Add(time.Minute)}, {"P2", at.Add(13 * time.Minute)}, {"P3", at.Add(52 * time.Minute)}, {"P4", at.Add(2 * time.Hour)}, {"P5", at.Add(76 * time.Minute)}, {"P6", at.Add(82 * time.Minute)}})
	if all[0].Outcome != Go || all[0].Item != "P1" {
		t.Fatal("the only conversation at that time")
	}
	for _, s := range all[1:] {
		if s.Outcome != "" {
			t.Fatalf("neither a shared time nor silence shows an outcome: %+v", s)
		}
	}
}

func TestSettleNeedsAnItem(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for item, kind := range map[string]string{"P1": Go, "": "", " ": ""} {
		all := []Session{{Actual: Actual{Task: CodexTask, At: at}, End: at.Add(time.Hour)}}
		if Settle(all, []Work{{item, at.Add(time.Minute)}}); all[0].Outcome != kind {
			t.Errorf("%q: %+v", item, all[0])
		}
	}
}

func said(kind string, at time.Time) Verdict {
	v := Verdict{Task: one, Verdict: kind, Launch: kind == Go || kind == Unknown}
	if kind == Wait {
		until := at.Add(20 * time.Minute)
		v.Until, v.Recheck = &until, &until
	}
	return v
}

// shadow makes runs with a right prediction each. The last one is just before now.
func shadow(gos, waits int, every time.Duration) (records []Record, runs []Actual, now time.Time) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := range gos + waits {
		kind := Go
		if i >= gos {
			kind = Wait
		}
		records = append(records, Record{At: at, Verdicts: []Verdict{said(kind, at)}})
		runs = append(runs, Actual{Task: one, Session: fmt.Sprint(i), Outcome: kind, At: at.Add(10 * time.Second)})
		now = at.Add(5 * time.Minute)
		at = at.Add(every)
	}
	return
}

func judge(records []Record, runs []Actual, now time.Time, unreadable int, pending ...int) Compared {
	good, h := Examine(records, 0, []string{one}, now)
	return Compare(Evidence{Tasks: []string{one}, Records: good, Health: h, Runs: runs, Unreadable: map[string]int{one: unreadable}, Pending: map[string]int{one: append(pending, 0)[0]}, Now: now})[0]
}

func TestCompare(t *testing.T) {
	type world struct {
		p    []Record
		a    []Actual
		now  time.Time
		bad  int
		wait int
	}
	set := func(w *world, i int, kind string) { w.p[i].Verdicts[0] = said(kind, w.p[i].At) }
	for _, x := range []struct {
		name   string
		pass   bool
		open   string // The only thing that is open.
		change func(*world)
	}{
		{"all met", true, "", func(w *world) {}},
		{"5% unknown", true, "", func(w *world) {
			for i := range 5 {
				set(w, 50+i, Unknown)
			}
		}},
		{"6% unknown", false, "不明が5%超", func(w *world) {
			for i := range 6 {
				set(w, 50+i, Unknown)
			}
		}},
		{"39 with work", false, "実GO 39/40件", func(w *world) { w.p, w.a = w.p[1:], w.a[1:] }},
		{"missed work", false, "見逃し1件", func(w *world) { set(w, 3, Wait) }},
		{"hold instead of work", false, "見逃し1件", func(w *world) { set(w, 3, Hold) }},
		{"work withheld from the second schedule", false, "起動見送り1件", func(w *world) {
			w.p[3].Verdicts[0].Launch, w.p[3].Verdicts[0].Reason = false, "second_needs_two"
		}},
		{"waits said to be work", false, "待機検出が8割未満", func(w *world) {
			for i := range 13 {
				set(w, 50+i, Go)
			}
		}},
		{"one run without a prediction", false, "予測のない回1件", func(w *world) { w.p = append(w.p[:50:50], w.p[51:]...) }},
		{"prediction too old", false, "予測のない回1件", func(w *world) { w.a[50].At = w.a[50].At.Add(3 * time.Minute) }},
		{"wait ended before the run", false, "予測のない回1件", func(w *world) {
			end := w.p[50].At.Add(5 * time.Second)
			w.p[50].Verdicts[0].Until, w.p[50].Verdicts[0].Recheck = &end, &end
		}},
		{"one prediction for two runs", false, "予測のない回1件", func(w *world) {
			extra := w.a[50]
			extra.Session, extra.At = "extra", extra.At.Add(time.Second)
			w.a = append(w.a, extra)
		}},
		{"outcome not shown", false, "結果の分からない回1件", func(w *world) { w.a[70].Outcome = "" }},
		{"still running", false, "確定していない回1件", func(w *world) {
			w.a = append(w.a, Actual{Task: one, Session: "now", Running: true, At: w.now})
		}},
		{"the review: a wait that may still find work", false, "確定していない回1件", func(w *world) { w.now = w.a[99].At.Add(30 * time.Second) }},
		{"a stop that may still find work", false, "確定していない回1件", func(w *world) {
			w.a[99].Outcome, w.now = Hold, w.a[99].At.Add(settleTime)
		}},
		{"a wait after its time", true, "", func(w *world) { w.now = w.a[99].At.Add(settleTime + 1) }},
		{"a wait in a conversation that still moves", true, "", func(w *world) { w.a[60].Running = true }},
		{"the review: a run from the future", false, "確定していない回1件", func(w *world) { w.a[3].At = w.now.Add(1) }},
		{"a result from the future", false, "確定していない回1件", func(w *world) { w.a[3].Shown = w.now.Add(1) }},
		{"a result right now", true, "", func(w *world) { w.a[3].Shown = w.now }},
		{"same conversation twice", false, "重複した実績1件", func(w *world) { w.a = append(w.a, w.a[60]) }},
		{"unreadable run", false, "読めない実績1件", func(w *world) { w.bad = 1 }},
		{"unreadable, but perhaps still being written", false, "確定していない回1件", func(w *world) { w.wait = 1 }},
		{"no run for a day", false, "最後の照合から24時間", func(w *world) {
			w.now = w.now.Add(25 * time.Hour)
			at := w.now.Add(-time.Minute)
			w.p = append(w.p, Record{At: at, Verdicts: []Verdict{said(Go, at)}})
		}},
		{"check silent", false, "予測が1時間以上止まっている", func(w *world) { w.now = w.now.Add(2 * time.Hour) }},
		{"invalid prediction", false, "無効な予測1件", func(w *world) {
			at := w.p[50].At.Add(time.Minute)
			w.p = append(w.p, Record{At: at, Verdicts: []Verdict{{Task: one, Verdict: Wait}}})
		}},
		{"prediction from the future", false, "無効な予測1件", func(w *world) {
			at := w.now.Add(time.Hour)
			w.p = append(w.p, Record{At: at, Verdicts: []Verdict{said(Go, at)}})
		}},
		{"same prediction twice", false, "重複した予測1件", func(w *world) { w.p = append(w.p, w.p[60]) }},
	} {
		w := world{}
		w.p, w.a, w.now = shadow(40, 60, 2*time.Hour)
		x.change(&w)
		c := judge(w.p, w.a, w.now, w.bad, w.wait)
		if c.Passed != x.pass {
			t.Fatalf("%s: %+v", x.name, c)
		}
		if !x.pass && !strings.Contains(strings.Join(c.Open, "\n"), x.open) {
			t.Fatalf("%s: %v", x.name, c.Open)
		}
	}
	if c := judge(shadowAll(40, 60, time.Hour)); c.Passed || c.Open[0] != "7日未満" {
		t.Fatalf("%+v", c)
	}
	if c := judge(nil, nil, time.Now(), 0); c.Passed {
		t.Fatal("no evidence")
	}
}

// Only a prediction that was complete at the launch could have held it back.
func TestPredictionAfterTheLaunch(t *testing.T) {
	for _, x := range []struct {
		name            string
		at              time.Duration // Of the later prediction, from the launch on.
		millis          int64
		missed, missing int
	}{
		{"complete before the launch", -2 * time.Second, 1000, 0, 0},
		{"complete at the launch", -time.Second, 1000, 1, 0},
		{"complete after the launch", -time.Second, 5000, 1, 0},
		{"begun after the launch", time.Second, 1, 1, 0},
	} {
		p, a, now := shadow(needGo, 60, 2*time.Hour)
		p[3].Verdicts[0] = said(Wait, p[3].At)
		at := a[3].At.Add(x.at)
		p = append(p, Record{At: at, Millis: x.millis, Verdicts: []Verdict{said(Go, at)}})
		if c := judge(p, a, now, 0); c.Missed != x.missed || c.Missing != x.missing || c.Passed != (x.missed == 0) {
			t.Errorf("%s: %+v", x.name, c)
		}
	}
	p, a, now := shadow(needGo, 60, 2*time.Hour)
	p[3].Millis = 60000 // The only one of this run.
	if c := judge(p, a, now, 0); c.Passed || c.Missing != 1 {
		t.Errorf("%+v", c)
	}
	for _, millis := range []int64{-1, 1 << 62} {
		p[3].Millis = millis
		if c := judge(p, a, now, 0); c.Passed {
			t.Errorf("%d: %+v", millis, c)
		}
	}
}

// The time is cut nowhere, or a prediction could end after the launch unseen.
func TestCheckEndsInTime(t *testing.T) {
	for part, millis := range map[time.Duration]int64{0: 0, 1: 1, 800 * time.Microsecond: 1, time.Millisecond: 1, time.Millisecond + 1: 2} {
		at, calls := time.Now(), 0
		r := Check(Config{}, func() time.Time {
			if calls++; calls == 1 {
				return at
			}
			return at.Add(part)
		}, closed)
		if r.Millis != millis {
			t.Errorf("%v: %d", part, r.Millis)
		}
		if !(Record{At: at, Millis: r.Millis}).sound(nil, at.Add(part)) {
			t.Errorf("%v: a check that just ended is sound", part)
		}
	}
}

// If two predictions ran at the same time, nobody knows which one a run would
// have used.
func TestPredictionsAtTheSameTime(t *testing.T) {
	for _, x := range []struct {
		name            string
		one, two        string
		from, ms        int64 // Of the second one, from the launch on.
		missed, missing int
	}{
		{"the review: the longer one ends last", Wait, Go, -6000, 1000, 0, 1},
		{"the later one ends last", Wait, Go, -6000, 5500, 0, 1},
		{"they touch", Go, Wait, -1000, 500, 0, 1},
		{"both say the same", Go, Go, -6000, 1000, 0, 0},
		{"apart", Wait, Go, -900, 100, 0, 0},
		{"apart, the last one counts", Go, Wait, -900, 100, 1, 0},
		{"the second one ends after the launch", Wait, Go, -6000, 7000, 1, 0},
	} {
		p, a, now := shadow(needGo, 60, 2*time.Hour)
		a[3].At = p[3].At.Add(11 * time.Second)
		p[3].Millis, p[3].Verdicts[0] = 10000, said(x.one, p[3].At)
		at := a[3].At.Add(time.Duration(x.from) * time.Millisecond)
		p = append(p, Record{At: at, Millis: x.ms, Verdicts: []Verdict{said(x.two, at)}})
		if c := judge(p, a, now, 0); c.Missed != x.missed || c.Missing != x.missing || c.Passed != (x.missed+x.missing == 0) {
			t.Errorf("%s: %+v", x.name, c)
		}
	}
}

// The review: one of two predictions at the same time was too old to use.
func TestPredictionsAtTheSameTimeOfAnotherAge(t *testing.T) {
	for _, x := range []struct {
		one, two time.Duration // The starts before the launch.
		missing  int
	}{{121 * time.Second, 119 * time.Second, 1}, {120 * time.Second, 119 * time.Second, 0}, {123 * time.Second, 121 * time.Second, 1}} {
		p, a, now := shadow(needGo, 60, 2*time.Hour)
		run := &a[50]
		run.At = p[50].At.Add(x.one)
		p[50].Millis = 5000
		at := run.At.Add(-x.two)
		p = append(p, Record{At: at, Millis: 1000, Verdicts: []Verdict{said(Wait, at)}})
		if c := judge(p, a, now, 0); c.Missing != x.missing || c.Passed != (x.missing == 0) {
			t.Errorf("%+v: %+v", x, c)
		}
	}
}

// A run after the end of one of two waits would have used either.
func TestWaitsAtTheSameTimeThatEndApart(t *testing.T) {
	for _, x := range []struct {
		one, two time.Duration // The time to look again, from the launch on.
		missing  int
	}{{-time.Second, time.Minute, 1}, {time.Minute, -time.Second, 1}, {-time.Second, -time.Second, 1}, {time.Minute, time.Hour, 0}} {
		p, a, now := shadow(needGo, 60, 2*time.Hour)
		run := &a[50]
		run.At = p[50].At.Add(11 * time.Second)
		wait := func(at time.Time, d time.Duration) Verdict {
			v, until, again := said(Wait, at), run.At.Add(2*time.Hour), run.At.Add(d)
			v.Until, v.Recheck = &until, &again
			return v
		}
		p[50].Millis, p[50].Verdicts[0] = 5000, wait(p[50].At, x.one)
		at := p[50].At.Add(4 * time.Second)
		p = append(p, Record{At: at, Millis: 3000, Verdicts: []Verdict{wait(at, x.two)}})
		if c := judge(p, a, now, 0); c.Missing != x.missing || c.Passed != (x.missing == 0) {
			t.Errorf("%+v: %+v", x, c)
		}
	}
}

func TestReadRecord(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, kind := range []string{Go, Wait, Hold, Unknown} {
		raw, _ := json.Marshal(Record{At: at, Verdicts: []Verdict{said(kind, at)}})
		if r, err := ReadRecord(raw); err != nil || !r.sound([]string{one}, at) {
			t.Fatalf("%s: %+v %v", raw, r, err)
		}
		for _, null := range []string{`{"error":null,`, `{"x":null,`} {
			if r, err := ReadRecord([]byte(strings.Replace(string(raw), "{", null, 1))); err == nil && r.sound([]string{one}, at) {
				t.Error(null)
			}
		}
		for _, field := range []string{"at", "ms", "verdicts", "task", "verdict", "reason", "launch", "key"} {
			for _, null := range []bool{false, true} {
				var all map[string]any
				json.Unmarshal(raw, &all)
				in := all
				if _, ok := all[field]; !ok {
					in = all["verdicts"].([]any)[0].(map[string]any)
				}
				if in[field] = nil; !null {
					delete(in, field)
				}
				bad, _ := json.Marshal(all)
				if r, err := ReadRecord(bad); err == nil && r.sound([]string{one}, at) {
					t.Errorf("%s", bad)
				}
			}
		}
	}
}

func shadowAll(gos, waits int, every time.Duration) ([]Record, []Actual, time.Time, int) {
	p, a, now := shadow(gos, waits, every)
	return p, a, now, 0
}

// The first review of Codex: 200 hours in steps of 5, 40 runs with work that
// were all held back, and one right wait.
func TestWithheldWorkNeverPasses(t *testing.T) {
	p, a, now := shadow(40, 1, 5*time.Hour)
	if c := judge(p, a, now, 0); !c.Passed {
		t.Fatalf("the same runs with launch must pass: %+v", c)
	}
	for i := range 40 {
		p[i].Verdicts[0].Launch, p[i].Verdicts[0].Reason = false, "second_needs_two"
	}
	if c := judge(p, a, now, 0); c.Passed || c.Withheld != 40 || c.Missed != 0 {
		t.Fatalf("%+v", c)
	}
}

func TestRunWithoutTimeNeverPasses(t *testing.T) {
	records, runs, now := shadow(needGo, 60, 2*time.Hour)
	if c := judge(records, runs, now, 0); !c.Passed {
		t.Fatalf("%+v", c)
	}
	if c := judge(records, append(runs, Actual{Task: one, Session: "x", Outcome: Go}), now, 0); c.Passed || c.Unreadable != 1 {
		t.Fatalf("%+v", c)
	}
}

func TestExamineFailedChecks(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var p []Record
	for i := range 3 {
		if _, h := Examine(p, 0, []string{one}, at.Add(time.Hour)); i > 0 && !h.Working {
			t.Fatalf("%d: %+v", i, h)
		}
		when := at.Add(time.Duration(i) * time.Minute)
		p = append(p, Record{At: when, Error: "unreadable", Verdicts: []Verdict{said(Unknown, when)}})
	}
	if _, h := Examine(p, 0, []string{one}, at.Add(time.Hour)); h.Working || h.Errors != 3 {
		t.Fatalf("%+v", h)
	}
	if _, h := Examine(p[:1], 1, []string{one}, at.Add(time.Hour)); h.Working {
		t.Fatal("unreadable line")
	}
}

func TestSummarize(t *testing.T) {
	at := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	run := func(task, outcome, item string, start, length time.Duration, n int64) Session {
		return Session{Actual{Task: task, Outcome: outcome, Item: item, At: at.Add(start)}, at.Add(start + length), Tokens{n, 2 * n, 3 * n, 4 * n}}
	}
	d := Summarize([]Session{
		run(one, Go, "P1", 0, time.Hour, 10), run(two, Go, "P1", 30*time.Minute, time.Hour, 10),
		run(one, Wait, "", 2*time.Hour, time.Minute, 1), run(one, "", "", 3*time.Hour, 0, 1),
		run(CodexTask, Wait, "", 0, time.Minute, 5),
	}, []Logged{{"P1", "失敗：x", at}, {"P1", "待ち：x", at}, {"P9", "失敗：x", at}}, time.UTC)
	c := d.Days[0]
	if len(d.Days) != 2 || c.Runs != 4 || c.Work != 2 || c.Unknown != 1 || *c.WaitLeast != 0.25 || *c.WaitMost != 0.5 || c.Tokens != (Tokens{22, 44, 66, 88}) || !c.Changed {
		t.Fatalf("%+v", d.Days)
	}
	if x := d.Days[1]; x.PerWork != nil || x.Changed || x.Agent != "Codex" {
		t.Fatalf("%+v", x)
	}
	if g := d.Items; len(g) != 1 || g[0].Runs != 2 || g[0].Overlaps != 1 || g[0].Failed != 1 || g[0].Waited != 1 || g[0].Minutes != 120 {
		t.Fatalf("%+v", g)
	}
}
