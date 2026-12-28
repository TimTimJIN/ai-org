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
	beginCall = regexp.MustCompile(`turn\.(?:exe|py)"?\s.*\bbegin\s`)
)

// eachLine fails on a line that is not JSON, because the record then proves
// nothing. A last line without its end may still be being written.
func eachLine(r io.Reader, use func([]byte) (more bool, err error)) error {
	br := bufio.NewReaderSize(r, 1<<16)
	for {
		line, err := br.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			if !json.Valid(line) {
				return errRecord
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

func text(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct{ Text string }
	json.Unmarshal(raw, &parts)
	for _, p := range parts {
		s += p.Text
	}
	return s
}

// ClaudeRun reads the first turn command of a scheduled conversation. It
// returns false for every other conversation and keeps no text of it. A run
// without a usable time or name is an error, because it would fall out of the
// comparison without a trace.
func ClaudeRun(r io.Reader) (a Actual, ok bool, err error) {
	call := ""
	err = eachLine(r, func(line []byte) (bool, error) {
		var kind struct {
			Type        string
			IsSidechain bool
		}
		if err := json.Unmarshal(line, &kind); err != nil {
			return false, err
		}
		if kind.IsSidechain || kind.Type != "user" && kind.Type != "assistant" {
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
		if !ok {
			m := scheduled.FindStringSubmatch(text(o.Message.Content))
			if m == nil {
				return false, nil
			}
			if o.SessionId == "" || o.Timestamp.IsZero() {
				return false, errRecord
			}
			a, ok = Actual{Task: m[1], Session: o.SessionId, At: o.Timestamp}, true
			return true, nil
		}
		var blocks []struct {
			Type, Id, Tool_use_id string
			Input                 struct{ Command string }
			Content               json.RawMessage
		}
		if json.Unmarshal(o.Message.Content, &blocks) != nil {
			return true, nil
		}
		for _, b := range blocks {
			if b.Type == "tool_use" && call == "" && beginCall.MatchString(b.Input.Command) {
				if o.Timestamp.Before(a.At.Add(-time.Minute)) { // Also if it is missing.
					return false, errRecord
				}
				call, a.At = b.Id, o.Timestamp
			}
			if b.Type == "tool_result" && call != "" && b.Tool_use_id == call {
				a.Outcome, a.Item = outcome(text(b.Content))
				return false, nil
			}
		}
		return true, nil
	})
	return
}

func outcome(out string) (kind, item string) {
	for line := range strings.Lines(out) {
		word, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch word {
		case "CRON", "":
			continue
		case "GO":
			var row struct{ Item string }
			json.Unmarshal([]byte(rest), &row)
			return Go, row.Item
		case "REST", "WAIT":
			return Wait, ""
		case "PAUSE":
			return Hold, ""
		}
		return "", ""
	}
	return "", ""
}

var automation = regexp.MustCompile(`(?m)^Automation ID: ([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})\r?$`)

// CodexRun gives the start of any conversation of Codex, and which automation
// started it. The name is empty for a conversation that no automation started,
// and "?" if the record does not show what started it or names no single one.
func CodexRun(r io.Reader) (a Actual, by string, err error) {
	n, manual := 0, false
	by = "?"
	err = eachLine(r, func(line []byte) (bool, error) {
		n++
		var o struct {
			Type      string
			Timestamp time.Time
			Payload   struct {
				Id, Type, Name, Namespace string
				Turn_attribution          struct{ Turn_trigger string }
				Output                    json.RawMessage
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
			if by := o.Payload.Turn_attribution.Turn_trigger; by != "" && !strings.HasPrefix(by, "automation") {
				manual = true
				return false, nil
			}
		}
		if o.Type == "response_item" && o.Payload.Type == "function_call_output" && o.Payload.Name == "automation_run" && o.Payload.Namespace == "agent" {
			for i, m := range automation.FindAllStringSubmatch(text(o.Payload.Output), -1) {
				if i == 0 {
					by = m[1]
				} else if by != m[1] {
					by = "?"
					break
				}
			}
			return false, nil
		}
		return n < 200, nil
	})
	if manual {
		by = ""
	}
	if err == nil && a.Session == "" {
		err = errRecord
	}
	return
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
		if only >= 0 && all[only].Task == CodexTask {
			all[only].Outcome, all[only].Item = Go, w.Item
		}
	}
}
