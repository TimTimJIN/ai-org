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
}

var (
	scheduled = regexp.MustCompile(`^<scheduled-task name="([a-z0-9-]+)"`)
	beginCall = regexp.MustCompile(`turn\.(?:exe|py)"?\s.*\bbegin\s`)
)

// eachLine skips what is not JSON, such as a line still being written.
func eachLine(r io.Reader, use func([]byte) bool) error {
	br := bufio.NewReaderSize(r, 1<<16)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 && !use(line) {
			return nil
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
// returns false for every other conversation and keeps no text of it.
func ClaudeRun(r io.Reader) (a Actual, ok bool, err error) {
	call := ""
	err = eachLine(r, func(line []byte) bool {
		var o struct {
			Type, SessionId string
			Timestamp       time.Time
			IsSidechain     bool
			Message         struct{ Content json.RawMessage }
		}
		if json.Unmarshal(line, &o) != nil || o.IsSidechain || o.Type != "user" && o.Type != "assistant" {
			return true
		}
		if !ok {
			m := scheduled.FindStringSubmatch(text(o.Message.Content))
			if m == nil {
				return false
			}
			a, ok = Actual{Task: m[1], Session: o.SessionId, At: o.Timestamp}, true
			return true
		}
		var blocks []struct {
			Type, Id, Tool_use_id string
			Input                 struct{ Command string }
			Content               json.RawMessage
		}
		if json.Unmarshal(o.Message.Content, &blocks) != nil {
			return true
		}
		for _, b := range blocks {
			if b.Type == "tool_use" && call == "" && beginCall.MatchString(b.Input.Command) {
				call, a.At = b.Id, o.Timestamp
			}
			if b.Type == "tool_result" && call != "" && b.Tool_use_id == call {
				a.Outcome, a.Item = outcome(text(b.Content))
				return false
			}
		}
		return true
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

// CodexRun tells whether a conversation of Codex was started by its schedule.
// Its start is the time of the first record. The outcome is not in the record.
func CodexRun(r io.Reader) (a Actual, ok bool, err error) {
	n := 0
	err = eachLine(r, func(line []byte) bool {
		n++
		var o struct {
			Type      string
			Timestamp time.Time
			Payload   struct {
				Id, Type         string
				Turn_attribution struct{ Turn_trigger string }
			}
		}
		if len(line) > 1<<20 || !bytes.Contains(line, []byte(`"payload"`)) || json.Unmarshal(line, &o) != nil {
			return n < 40
		}
		if o.Type == "session_meta" && a.Session == "" {
			a = Actual{Task: CodexTask, Session: o.Payload.Id, At: o.Timestamp}
		}
		if o.Payload.Type == "task_started" {
			ok = a.Session != "" && strings.HasPrefix(o.Payload.Turn_attribution.Turn_trigger, "automation")
			return false
		}
		return n < 40
	})
	return
}

// Work is one start in the ledger of Codex.
type Work struct {
	Item  string
	Start time.Time
}

func Ledger(r io.Reader) (out []Work, err error) {
	err = eachLine(r, func(line []byte) bool {
		var o struct {
			Item, Model, Event string
			At                 time.Time
		}
		if json.Unmarshal(line, &o) == nil && o.Model == "Codex" && o.Event == "start" && !o.At.IsZero() {
			out = append(out, Work{o.Item, o.At})
		}
		return true
	})
	return
}
