package schedcheck

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Actual is what one scheduled run really found. Outcome is empty if the
// record does not show it.
type Actual struct {
	Task, Session, Outcome, Item string
	At                           time.Time
	Cutoff                       time.Time `json:",omitzero"` // Second turn, excluded from the scheduled run.
	Shown                        time.Time // When the record showed the outcome.
	Running                      bool      // It may still show its outcome.
}

const (
	// A scheduled run has it once, at the start of its first message. It is an
	// error anywhere else in the words of a user, whatever stands before it.
	startTag = "<scheduled-task"
	gap      = `(?:[ \t]|\\\r?\n)+`
	word     = `(?:"(?:[^"$` + "`" + `\n]|\$\{[\w:]+\})+"|'[^'\n]+'|[\w:.~\\/-]+)`
)

var (
	scheduled = regexp.MustCompile(`^<scheduled-task name="([a-z0-9-]+)"`)
	// The whole command must be one call of the turn command. Anything more, for
	// example an echo or a pipe, may show something else than its answer.
	beginCall = regexp.MustCompile(`^\s*(?:PYTHONUTF8=1` + gap + `)?(?:&` + gap + `)?(?:python(?:\.exe)?` + gap + `)?` +
		`(?:"(?:[^"$` + "`" + `\n]*[\\/])?turn\.(?:exe|py)"|'(?:[^'\n]*[\\/])?turn\.(?:exe|py)'|(?:[\w:.~\\/-]*[\\/])?turn\.(?:exe|py))` +
		`(?:` + gap + `--config` + gap + word + `)?` + gap + `begin` + gap + word + `(?:` + gap + `["']?([a-z0-9-]+)["']?)?\s*$`)
	// The other answers with WAIT tell that the session or the board was not
	// usable. They do not tell whether there was work.
	waited    = regexp.MustCompile(`^(?:利用枠|並行できる案件なし|他の会話が作業中)`)
	beginWord = regexp.MustCompile(`(?i)\bbegin\b`)
	cronLine  = regexp.MustCompile(`^CRON [a-z0-9-]+(?: [0-9*/,-]+){5}$`)
	hidden    = regexp.MustCompile(`[^\PC\t\n]`) // Control and format characters.
	aWord     = regexp.MustCompile(`[\pL\pN]`)
	color     = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")
	noWork    = regexp.MustCompile(`[^\pL\pN{]+`)
	unseen    = regexp.MustCompile(`[\pC\pZ\pM\s]+`)
	control   = regexp.MustCompile(`[^\P{Cc}\t\r\n]`)
	goesOn    = regexp.MustCompile(`(?i)\b(?:in|to)\s+(?:the\s+)?background\b`) // A command that took too long.
)

// mayWork tells whether a text looks like GO, also if marks or the end of a
// block stand inside the word. What a control character hides is not known.
func mayWork(s string) bool {
	s = color.ReplaceAllString(s, "")
	return control.MatchString(s) || strings.Contains(noWork.ReplaceAllString(s, ""), "GO{")
}

// starts counts the signs of a scheduled start, also with marks inside.
func starts(s string) int {
	return strings.Count(unseen.ReplaceAllString(color.ReplaceAllString(s, ""), ""), startTag)
}

// str and flag are values that a null must not turn into an empty one, because
// a null is not the same as a field that is not there.
type (
	str  string
	flag bool
)

func (s *str) UnmarshalJSON(raw []byte) error  { return notNull(raw, (*string)(s)) }
func (f *flag) UnmarshalJSON(raw []byte) error { return notNull(raw, (*bool)(f)) }

func notNull(raw []byte, into any) error {
	if string(raw) == "null" {
		return errRecord
	}
	return json.Unmarshal(raw, into)
}

// fold gives the form in which the decoder compares keys.
func fold(key string) string { return strings.ToLower(strings.ToUpper(key)) }

// unique fails on an object with two keys that the decoder takes as one, also
// if only their case differs. It would keep the last one and lose the other
// without a trace. Raw must be valid JSON.
func unique(raw []byte) error {
	_, err := inspect(raw)
	return err
}

// inspect is unique, and tells whether there is a null anywhere. It also fails
// on a key that differs from one of the exact ones only in its case.
func inspect(raw []byte, exact ...string) (null bool, err error) {
	var open []map[string]bool // The keys of each open object, nil for a list.
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case 'n': // No other word outside of a text has this letter.
			null = true
		case '{':
			open = append(open, map[string]bool{})
		case '[':
			open = append(open, nil)
		case '}', ']':
			open = open[:len(open)-1]
		case '"':
			from := i
			for i++; raw[i] != '"'; i++ {
				if raw[i] == '\\' {
					i++
				}
			}
			next := i + 1
			for next < len(raw) && strings.IndexByte(" \t\r\n", raw[next]) >= 0 {
				next++
			}
			if next == len(raw) || raw[next] != ':' {
				continue
			}
			var key string
			if err := json.Unmarshal(raw[from:i+1], &key); err != nil {
				return null, err
			}
			keys, same := open[len(open)-1], fold(key)
			if keys[same] || key != same && slices.Contains(exact, same) {
				return null, errRecord
			}
			keys[same] = true
		}
	}
	return
}

// decode reads JSON from outside, where every key must be unique.
func decode(raw []byte, into any) error {
	if !json.Valid(raw) {
		return errRecord
	}
	if err := unique(raw); err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

// eachLine fails on a line that is not JSON, or has a key twice, because the
// record then proves nothing. A last line without its end may still be being written.
func eachLine(r io.Reader, use func([]byte) (more bool, err error)) error {
	br := bufio.NewReaderSize(r, 1<<16)
	for {
		line, err := br.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			if !json.Valid(line) {
				return errRecord
			}
			if err := unique(line); err != nil {
				return err
			}
			if more, err := use(line); err != nil || !more {
				return err
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

type block struct {
	Type, Id, Name, Tool_use_id str
	Text                        *string
	Input, Content              json.RawMessage
	Is_error                    flag
}

// parts reads a message, which is a text or a list of blocks. Any other form is
// an error, because nobody can tell what it held.
func parts(raw json.RawMessage) (all string, blocks []*block, err error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil, errRecord
	}
	if json.Unmarshal(raw, &all) == nil {
		return
	}
	if err = json.Unmarshal(raw, &blocks); err != nil {
		return
	}
	for _, b := range blocks {
		if b == nil || b.Type == "" || b.Type == "text" && b.Text == nil {
			return "", nil, errRecord
		}
		if b.Text != nil {
			if all != "" {
				all += "\n" // Two blocks must not become one line.
			}
			all += *b.Text
		}
	}
	return
}

// ofUser tells whether a first message is surely one of the user. The result of
// a tool is not, because the start of its conversation is then lost.
func ofUser(all string, blocks []*block) bool {
	for _, b := range blocks {
		if b.Type != "text" && b.Type != "image" && b.Type != "document" || b.Text != nil && strings.TrimSpace(*b.Text) == "" {
			return false
		}
	}
	all = strings.TrimSpace(all)
	return (all != "" || len(blocks) > 0) && starts(all) == 0
}

// background tells whether a call goes on after its result, so that nobody sees
// what it finds. Another agent does so in every form of its call.
func (b block) background() bool {
	var input struct{ Run_in_background json.RawMessage }
	return slices.Contains([]str{"Agent", "Task", "Workflow", "Monitor"}, b.Name) || json.Unmarshal(b.Input, &input) != nil ||
		len(input.Run_in_background) > 0 && string(input.Run_in_background) != "false"
}

// begins tells whether a block calls the turn command to begin for a task. A
// call without a name is one for the first task. A command that may begin in a
// form unknown here is an error.
func (b block) begins(task, first string) (bool, error) {
	if b.Id == "" || b.Name == "" {
		return false, errRecord
	}
	var input struct{ Command json.RawMessage }
	var command *string
	err := json.Unmarshal(b.Input, &input)
	if err == nil && len(input.Command) > 0 {
		err = json.Unmarshal(input.Command, &command)
	}
	if err != nil || command == nil || strings.TrimSpace(*command) == "" {
		if b.Name == "Bash" || b.Name == "PowerShell" {
			return false, errRecord
		}
		return false, nil // Another tool may use the word for something else.
	}
	if m := beginCall.FindStringSubmatch(*command); m != nil && (b.Name == "Bash" || b.Name == "PowerShell") {
		if m[1] != task && (m[1] != "" || task != first) {
			return false, errRecord
		}
		return true, nil
	}
	if beginWord.MatchString(*command) {
		return false, errRecord
	}
	return false, nil
}

// answer reads the result of a command. Only one text of a command that did not
// fail shows an outcome. Work tells whether anything in
// it looks like GO, moved whether the command still goes on, and empty whether
// it holds less than a whole text. A
// command without output still says so in words.
func (b block) answer() (kind, item string, work, moved, empty bool, err error) {
	all, blocks, err := parts(b.Content) // An error also if there is none.
	if err != nil {
		return
	}
	work, moved = mayWork(all), goesOn.MatchString(all)
	all = color.ReplaceAllString(all, "")
	empty = !aWord.MatchString(all) || strings.Contains(all, "\x1b") || slices.ContainsFunc(blocks, func(b *block) bool { return b.Type != "text" })
	if !b.Is_error && (len(blocks) == 0 || len(blocks) == 1 && blocks[0].Type == "text") {
		kind, item = outcome(all)
	}
	return
}

// copies are the kinds of lines that repeat a message, or a part of it, which
// also has a line of its own.
var copies = []string{"api-request-blob", "call-started", "data-flow-records", "queue-operation"}

// signs tells whether a line of an unknown kind has a message, a call or a
// result, and whether it has a scheduled start. The keys count in every case.
func signs(line []byte) (turn, start bool, err error) {
	var all map[string]any
	if err = json.Unmarshal(line, &all); err != nil {
		return
	}
	var look func(any)
	look = func(v any) {
		switch v := v.(type) {
		case string:
			start = start || starts(v) > 0
		case []any:
			for _, v := range v {
				look(v)
			}
		case map[string]any:
			for key, v := range v {
				kind, _ := v.(string)
				turn = turn || fold(key) == "tool_use_id" || fold(key) == "type" && (strings.Contains(kind, "tool_use") || strings.Contains(kind, "tool_result"))
				look(v)
			}
		}
	}
	look(all)
	for key := range all {
		turn = turn || fold(key) == "message"
	}
	return
}

// ClaudeRun reads the first turn command of a scheduled conversation. Its time
// is the launch, because a check would have held that back. It returns false only
// for what is surely another conversation, and keeps no text of it. Everything
// that may hide a run is an error, because the run would fall out of the
// comparison without a trace. So it reads to the end, where a second run may be.
// First is the first schedule in the settings of the turn command.
func ClaudeRun(r io.Reader, first string) (a Actual, ok bool, err error) {
	call, side, other := str(""), false, false
	open := map[str]bool{} // By ID of a call, false after its result.
	called := map[str]time.Time{}
	soon := map[str]bool{}  // The calls so near to the launch that they show what was true then.
	shell := map[str]bool{} // Those of them that may begin a turn.
	early := false          // There was a call before the first begin.
	again := false          // Something may have found work after the first answer, or in another call.
	err = eachLine(r, func(line []byte) (bool, error) {
		var kind struct {
			Type, AgentId str
			IsSidechain   flag
		}
		if err := json.Unmarshal(line, &kind); err != nil {
			return false, err
		}
		if kind.Type == "" || kind.IsSidechain && kind.AgentId == "" {
			return false, errRecord
		}
		if kind.Type != "user" && kind.Type != "assistant" {
			if slices.Contains(copies, string(kind.Type)) {
				return true, nil
			}
			turn, start, err := signs(line)
			if err == nil && (start || turn && ok) {
				err = errRecord // Its kind is lost, or nobody knows it.
			}
			return err == nil, err
		}
		if kind.IsSidechain {
			side = true
			again = again || ok // Another agent worked for this run.
			return true, nil
		}
		var o struct {
			SessionId str
			Timestamp time.Time
			Message   struct{ Content json.RawMessage }
		}
		if err := json.Unmarshal(line, &o); err != nil {
			return false, err
		}
		all, blocks, err := parts(o.Message.Content)
		if err != nil {
			return false, err
		}
		start := kind.Type == "user" && starts(all) > 0
		if other {
			if start {
				return false, errRecord
			}
			return true, nil
		}
		if !ok {
			if kind.Type != "user" {
				return false, errRecord
			}
			m := scheduled.FindStringSubmatch(all)
			if m == nil {
				if other = ofUser(all, blocks); !other {
					return false, errRecord
				}
				return true, nil
			}
			// Anything but text in this line may be the rest of a lost one.
			if slices.ContainsFunc(blocks, func(b *block) bool { return b.Type != "text" }) {
				return false, errRecord
			}
			if o.SessionId == "" || o.Timestamp.IsZero() || starts(all) > 1 {
				return false, errRecord
			}
			a, ok = Actual{Task: m[1], Session: string(o.SessionId), At: o.Timestamp}, true
			return true, nil
		}
		if string(o.SessionId) != a.Session || start {
			return false, errRecord
		}
		for _, b := range blocks {
			switch b.Type {
			case "tool_use":
				if kind.Type != "assistant" || b.Id == "" {
					return false, errRecord
				}
				if _, twice := open[b.Id]; twice { // Its result would fit two commands.
					return false, errRecord
				}
				if o.Timestamp.Before(a.At) { // Also if it is missing.
					return false, errRecord
				}
				called[b.Id] = o.Timestamp
				open[b.Id], soon[b.Id] = true, o.Timestamp.Sub(a.At) <= matchTime
				shell[b.Id] = soon[b.Id] && (b.Name == "Bash" || b.Name == "PowerShell")
				begin, err := b.begins(a.Task, first)
				if call != "" { // The first begin counts.
					again = again || soon[b.Id] && (begin || err != nil || b.background())
					continue
				}
				if err != nil {
					return false, err
				}
				if !begin {
					early = true
					continue
				}
				// Every run begins with this call. One before it may have begun a
				// turn in a way that nobody sees.
				if early {
					return false, errRecord
				}
				call, again = b.Id, again || b.background()
			case "tool_result":
				if !open[b.Tool_use_id] || kind.Type != "user" { // The call is lost, or this is its second result.
					return false, errRecord
				}
				if o.Timestamp.Before(called[b.Tool_use_id]) {
					return false, errRecord
				}
				open[b.Tool_use_id] = false
				kind, item, work, moved, empty, err := b.answer()
				if err != nil {
					return false, err
				}
				if b.Tool_use_id != call {
					again = again || work && soon[b.Tool_use_id] || (empty || moved) && shell[b.Tool_use_id]
					continue
				}
				again = again || moved
				// A late answer does not show what was true at the launch.
				if o.Timestamp.Sub(a.At) <= matchTime {
					a.Outcome, a.Item, a.Shown = kind, item, o.Timestamp
				}
			case "text", "thinking", "redacted_thinking", "image", "document":
			default:
				return false, errRecord // It may be a call.
			}
		}
		return true, nil
	})
	if err == nil && !ok && !side && !other {
		err = errRecord
	}
	if err == nil && (a.Outcome == Wait || a.Outcome == Hold) {
		for id := range open {
			again = again || open[id] && soon[id] // Nobody saw its result, or not yet.
		}
		if again {
			err = errRecord // The run waited and may still have found work.
		}
	}
	return
}

// outcome reads the whole answer of the turn command: lines of CRON, then one
// line. Any other form shows no outcome.
func outcome(out string) (kind, item string) {
	if hidden.MatchString(strings.ReplaceAll(out, "\r\n", "\n")) {
		return "", ""
	}
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if kind != "" {
			return "", ""
		}
		if cronLine.MatchString(line) {
			continue
		}
		word, rest, _ := strings.Cut(line, " ")
		rest = strings.TrimSpace(rest)
		switch word {
		case "GO":
			var row struct{ Item string }
			if decode([]byte(rest), &row) != nil || strings.TrimSpace(row.Item) == "" {
				return "", ""
			}
			kind, item = Go, row.Item
		case "REST":
			until, why, _ := strings.Cut(rest, " ")
			if _, err := time.Parse(time.RFC3339, until); err != nil || why == "" {
				return "", ""
			}
			kind = Wait
		case "WAIT":
			if !waited.MatchString(rest) {
				return "", ""
			}
			kind = Wait
		case "PAUSE":
			kind = Hold
		default:
			return "", ""
		}
		if rest == "" {
			return "", ""
		}
	}
	if kind != Go && mayWork(out) {
		return "", ""
	}
	return
}

var automation = regexp.MustCompile(`(?m)^Automation ID: ([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})\r?$`)

// CodexRun gives the start of any conversation of Codex, and which automation
// started it. The name is empty for a conversation without a scheduled start,
// where a heartbeat may still have written. It is "?" for every form other than
// one scheduled start, at the beginning, with one output that names one
// automation. Doubt is then the last time that may belong to a run.
func CodexRun(r io.Reader) (a Actual, by string, doubt time.Time, err error) {
	starts, runs, outputs, strange := 0, 0, 0, false
	names := map[string]bool{}
	var began, lastStart, outputAt time.Time
	mayBe := func(at time.Time) { // The lines need not be in the order of time.
		if at.After(doubt) {
			doubt = at
		}
	}
	err = eachLine(r, func(line []byte) (bool, error) {
		if !bytes.Contains(line, []byte("session_meta")) && !bytes.Contains(line, []byte("task_started")) && !bytes.Contains(line, []byte("utomation")) && !bytes.Contains(line, []byte("turn_attribution")) && !bytes.Contains(line, []byte(`\u00`)) {
			return true, nil
		}
		var o struct {
			Type      str
			Timestamp time.Time
			Payload   struct {
				Id, Name         str
				Type             string // A null counts as a kind that nobody knows.
				Turn_attribution *struct{ Turn_trigger str }
				Output           json.RawMessage
			}
		}
		if err := json.Unmarshal(line, &o); err != nil {
			return false, err
		}
		if o.Type == "session_meta" {
			if a.Session != "" {
				strange = true
				mayBe(o.Timestamp)
				return true, nil
			}
			if o.Payload.Id == "" || o.Timestamp.IsZero() {
				return false, errRecord
			}
			a = Actual{Task: CodexTask, Session: string(o.Payload.Id), At: o.Timestamp}
		}
		if o.Payload.Type == "task_started" || o.Payload.Turn_attribution != nil { // A lost kind must not hide a start.
			if o.Timestamp.IsZero() {
				return false, errRecord
			}
			starts++
			if starts == 2 {
				a.Cutoff = o.Timestamp
			}
			if o.Timestamp.Before(lastStart) || a.Session == "" {
				strange = true
				mayBe(lastStart)
			}
			lastStart = o.Timestamp
			by := ""
			if o.Payload.Turn_attribution != nil {
				by = string(o.Payload.Turn_attribution.Turn_trigger)
			}
			scheduled := strings.HasPrefix(by, "automation") && !strings.HasPrefix(by, "automation_heartbeat")
			if scheduled {
				runs++
				began = o.Timestamp
			}
			strange = strange || by == "" || scheduled && starts > 1
			if by == "" || scheduled {
				mayBe(o.Timestamp)
			}
		}
		if o.Payload.Name == "automation_run" && o.Payload.Type != "function_call" {
			if o.Timestamp.IsZero() {
				return false, errRecord
			}
			outputs++
			outputAt = o.Timestamp
			if starts != 1 && (runs > 0 || starts == 0) {
				strange = true
			}
			all, _, err := parts(o.Payload.Output)
			found := automation.FindAllStringSubmatch(all, -1)
			// A name that cannot be read may be the one.
			if err != nil || strings.Count(unseen.ReplaceAllString(all, ""), "AutomationID") > len(found) {
				strange = true
				mayBe(o.Timestamp)
			}
			for _, m := range found {
				names[m[1]] = true
			}
			if len(found) > 0 || runs > 0 {
				mayBe(o.Timestamp)
			}
		}
		return true, nil
	})
	if err == nil && a.Session == "" {
		err = errRecord
	}
	if err != nil {
		return
	}
	if runs > 0 && (outputs == 1 && outputAt.Before(began) || !a.Cutoff.IsZero() && !outputAt.Before(a.Cutoff)) {
		strange = true
	}
	if runs > 0 && (began.Before(a.At) || began.Sub(a.At) > matchTime) {
		strange = true // The start of the conversation is not the launch.
	}
	switch {
	case starts > 0 && !strange && runs == 0 && len(names) == 0:
		return a, "", time.Time{}, nil
	case !strange && runs == 1 && outputs == 1 && len(names) == 1:
		for by = range names {
		}
		return a, by, time.Time{}, nil
	}
	if doubt.Before(a.At) {
		doubt = a.At
	}
	return a, "?", doubt, nil
}

// Work is one start in the ledger of Codex.
type Work struct {
	Item  string
	Start time.Time
}

func Ledger(r io.Reader) (out []Work, err error) {
	err = eachLine(r, func(line []byte) (bool, error) {
		var o struct {
			Item, Model, Event string
			At                 time.Time
		}
		if json.Unmarshal(line, &o) == nil && o.Model == "Codex" && o.Event == "start" && !o.At.IsZero() {
			out = append(out, Work{o.Item, o.At})
		}
		return true, nil
	})
	return
}

// InRun excludes later turns. Their intervals still block ambiguous legacy matches.
func (s Session) InRun(at time.Time) bool {
	return !at.Before(s.At) && !at.After(s.End) && (s.Cutoff.IsZero() || at.Before(s.Cutoff))
}

// Timely uses the same launch window as Claude's non-work outcomes.
func (a Actual) Timely(at time.Time) bool { return !at.Before(a.At) && at.Sub(a.At) <= matchTime }

// Settle matches legacy starts only. Identified outcomes are resolved separately.
// Return every in-run overlap, including starts shared with another session.
func Settle(all []Session, work []Work) []int {
	overlaps := make([]int, len(all))
	for _, w := range work {
		only, may := -1, 0
		for i, s := range all {
			if w.Start.Before(s.At) {
				continue
			}
			if s.InRun(w.Start) {
				overlaps[i]++
			}
			if !w.Start.After(s.End) {
				only = i
				may++
			} else if s.Running { // Its end is not known yet.
				may++
			}
		}
		if may == 1 && only >= 0 && all[only].InRun(w.Start) && all[only].Task == CodexTask && strings.TrimSpace(w.Item) != "" {
			all[only].Outcome, all[only].Item, all[only].Shown = Go, w.Item, w.Start
		}
	}
	for i, n := range overlaps {
		if n > 1 {
			all[i].Outcome, all[i].Item, all[i].Shown = "", "", time.Time{}
		}
	}
	return overlaps
}
