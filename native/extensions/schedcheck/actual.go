package schedcheck

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"time"
)

// Actual is what one scheduled run really found. Outcome is empty if the
// record does not show it.
type Actual struct {
	Task, Session, Outcome, Item string
	At                           time.Time
	Running                      bool // It may still show its outcome.
}

var (
	scheduled = regexp.MustCompile(`^<scheduled-task name="([a-z0-9-]+)"`)
	beginCall = regexp.MustCompile(`(?s)turn\.(?:exe|py)["']?\s.*\bbegin\s`)
	beginWord = regexp.MustCompile(`(?i)\bbegin\b`)
	answer    = regexp.MustCompile(`(?m)^[ \t]*(?:GO|REST|WAIT|PAUSE)(?:\s|$)`)
)

// eachLine fails on a line that is not JSON, because the record then proves
// nothing. A last line without its end may still be being written.
func eachLine(r io.Reader, use func([]byte) (more bool, err error)) error {
	return lines(r, func(line []byte) (bool, error) {
		if !json.Valid(line) {
			return false, errRecord
		}
		return use(line)
	})
}

func lines(r io.Reader, use func([]byte) (more bool, err error)) error {
	br := bufio.NewReaderSize(r, 1<<16)
	for {
		line, err := br.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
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
	Type, Id, Name, Tool_use_id string
	Text                        *string
	Input, Content              json.RawMessage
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
			all += *b.Text
		}
	}
	return
}

// text is empty for a form that cannot be read. Use it only where that already
// leaves the outcome unknown.
func text(raw json.RawMessage) string {
	s, _, _ := parts(raw)
	return s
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
	return (all != "" || len(blocks) > 0) && !strings.HasPrefix(all, "<scheduled-task")
}

// begins tells whether a block calls the turn command to begin. A command that
// may do so in a form unknown here is an error.
func (b block) begins() (bool, error) {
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
	if beginCall.MatchString(*command) {
		return true, nil
	}
	if beginWord.MatchString(*command) {
		return false, errRecord
	}
	return false, nil
}

// ClaudeRun reads the first turn command of a scheduled conversation. Its time
// is the launch, because a check would have held that back. It returns false only
// for what is surely another conversation, and keeps no text of it. Everything
// that may hide a run is an error, because the run would fall out of the
// comparison without a trace.
func ClaudeRun(r io.Reader) (a Actual, ok bool, err error) {
	call, began, side, done := "", time.Time{}, false, false
	err = lines(r, func(line []byte) (bool, error) {
		if done {
			return true, startsAgain(line)
		}
		if !json.Valid(line) {
			return false, errRecord
		}
		var kind struct {
			Type, AgentId string
			IsSidechain   bool
		}
		if err := json.Unmarshal(line, &kind); err != nil {
			return false, err
		}
		if kind.Type == "" || kind.IsSidechain && kind.AgentId == "" {
			return false, errRecord
		}
		if kind.Type != "user" && kind.Type != "assistant" {
			return true, nil
		}
		if kind.IsSidechain {
			side = true
			return true, nil
		}
		var o struct {
			SessionId string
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
		if !ok {
			if kind.Type != "user" {
				return false, errRecord
			}
			m := scheduled.FindStringSubmatch(all)
			if m == nil {
				if !ofUser(all, blocks) {
					return false, errRecord
				}
				done = true
				return true, nil
			}
			if o.SessionId == "" || o.Timestamp.IsZero() {
				return false, errRecord
			}
			a, ok = Actual{Task: m[1], Session: o.SessionId, At: o.Timestamp}, true
			return true, nil
		}
		if o.SessionId != a.Session || scheduled.MatchString(all) {
			return false, errRecord
		}
		for _, b := range blocks {
			switch b.Type {
			case "tool_use":
				if kind.Type != "assistant" {
					return false, errRecord
				}
				if call != "" {
					continue // The first begin counts.
				}
				begin, err := b.begins()
				if err != nil {
					return false, err
				}
				if !begin {
					continue
				}
				if o.Timestamp.Before(a.At) { // Also if it is missing.
					return false, errRecord
				}
				call, began = b.Id, o.Timestamp
			case "tool_result":
				if b.Tool_use_id == "" || kind.Type != "user" {
					return false, errRecord
				}
				if call != "" && b.Tool_use_id == call {
					if o.Timestamp.Before(began) {
						return false, errRecord
					}
					// A late answer does not show what was true at the launch.
					if o.Timestamp.Sub(a.At) <= matchTime {
						a.Outcome, a.Item = outcome(text(b.Content))
					}
					done = true
					return true, nil
				}
				if call == "" && answer.MatchString(text(b.Content)) {
					return false, errRecord // A turn began in a way that was not seen.
				}
			}
		}
		return true, nil
	})
	if err == nil && !ok && !side && !done {
		err = errRecord
	}
	return
}

// startsAgain fails on a scheduled start after the part that was read, because
// that run would have no trace. Other lines are of no interest any more.
func startsAgain(line []byte) error {
	if !bytes.Contains(line, []byte("<scheduled-task name=")) {
		return nil
	}
	var o struct {
		Type        string
		IsSidechain bool
		Message     struct{ Content json.RawMessage }
	}
	if err := json.Unmarshal(line, &o); err != nil {
		return err
	}
	if o.Type == "user" && !o.IsSidechain && scheduled.MatchString(strings.TrimSpace(text(o.Message.Content))) {
		return errRecord
	}
	return nil
}

// outcome reads the whole answer of the turn command: lines of CRON, then one
// line. Any other form shows no outcome.
func outcome(out string) (kind, item string) {
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if kind != "" {
			return "", ""
		}
		word, rest, _ := strings.Cut(line, " ")
		rest = strings.TrimSpace(rest)
		switch word {
		case "CRON":
			continue
		case "GO":
			var row struct{ Item string }
			if json.Unmarshal([]byte(rest), &row) != nil || strings.TrimSpace(row.Item) == "" {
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
	mayBe := func(at time.Time) { // The lines need not be in the order of time.
		if at.After(doubt) {
			doubt = at
		}
	}
	err = eachLine(r, func(line []byte) (bool, error) {
		if !bytes.Contains(line, []byte("session_meta")) && !bytes.Contains(line, []byte("task_started")) && !bytes.Contains(line, []byte("automation_run")) {
			return true, nil
		}
		var o struct {
			Type      string
			Timestamp time.Time
			Payload   struct {
				Id, Type, Name   string
				Turn_attribution struct{ Turn_trigger string }
				Output           json.RawMessage
			}
		}
		if err := json.Unmarshal(line, &o); err != nil {
			return false, err
		}
		if o.Type == "session_meta" && a.Session == "" {
			if o.Payload.Id == "" || o.Timestamp.IsZero() {
				return false, errRecord
			}
			a = Actual{Task: CodexTask, Session: o.Payload.Id, At: o.Timestamp}
		}
		if o.Payload.Type == "task_started" {
			if o.Timestamp.IsZero() {
				return false, errRecord
			}
			starts++
			by := o.Payload.Turn_attribution.Turn_trigger
			scheduled := strings.HasPrefix(by, "automation") && !strings.HasPrefix(by, "automation_heartbeat")
			if scheduled {
				runs++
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
			found := automation.FindAllStringSubmatch(text(o.Payload.Output), -1)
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

// Settle takes the outcome of the runs of Codex from the ledger, only if a
// start fits one conversation of all of Codex and nothing else. The ledger does
// not record a wait, so every other run keeps an unknown outcome.
func Settle(all []Session, work []Work) {
	for _, w := range work {
		only := -1
		for i, s := range all {
			if !w.Start.Before(s.At) && !w.Start.After(s.End) {
				if only >= 0 {
					only = -2
					break
				}
				only = i
			}
		}
		if only >= 0 && all[only].Task == CodexTask && strings.TrimSpace(w.Item) != "" {
			all[only].Outcome, all[only].Item = Go, w.Item
		}
	}
}
