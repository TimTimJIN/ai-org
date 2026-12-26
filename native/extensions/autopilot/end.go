package autopilot

import (
	"bytes"
	"encoding/json"
	"os"
	"time"
)

type endRecord struct {
	Case, Event, Day, At, Step, Mode, Kind, Reason string
	Run                                            string `json:"run_id"`
	Relay                                          string `json:"relay_run_id"`
	Dir                                            string `json:"relay_run_dir"`
	Exit                                           *int   `json:"exit_code"`
	Hold                                           *bool
	Minutes                                        *int
	Notes                                          []string
}

// EndPending records failures and stops too. No position advances here.
func EndPending(root, cases *os.Root, id, run string, owner int, data []byte) error {
	return journalTurn(root, func() error { return endPending(root, cases, id, run, owner, data) })
}

func endPending(root, cases *os.Root, id, run string, owner int, data []byte) error {
	var end endRecord
	data = bytes.TrimSpace(data)
	if owner <= 0 || !caseID.MatchString(id) || !stepID.MatchString(run) || !uniqueObject(data) || decode(data, &end) != nil || bytes.ContainsAny(data, "\r\n") {
		return ErrBlocked
	}
	if end.Event != "end" || end.Run != run || end.Case != id || end.Mode != "unattended" || !stepID.MatchString(end.Step) || end.Hold == nil || end.Minutes == nil || *end.Minutes < 0 || *end.Minutes > 1440 || end.Kind == "" {
		return ErrBlocked
	}
	if !*end.Hold && end.Kind != "done" && end.Kind != "time_limit" {
		return ErrBlocked
	}
	if _, err := time.Parse("2006-01-02", end.Day); err != nil {
		return ErrBlocked
	}
	if _, err := time.Parse("2006-01-02T15:04:05", end.At); err != nil {
		return ErrBlocked
	}
	name := "runs/" + end.Day + ".jsonl"
	old, err := read(root, name, "")
	if err != nil || len(old) == 0 || old[len(old)-1] != '\n' || len(old)+len(data)+1 > 8<<20 {
		return ErrBlocked
	}
	start := matchingStart(old, end)
	if start == nil {
		return ErrBlocked
	}
	owned := func() bool {
		lock, e := read(root, "LOCK", "")
		var l struct {
			PID       int
			Case, Day string
			Run       string `json:"run_id"`
		}
		return e == nil && uniqueObject(lock) && json.Unmarshal(lock, &l) == nil && l.PID == owner && l.Case == id && l.Run == run && l.Day == end.Day
	}
	if !owned() {
		return ErrBlocked
	}
	return appendBoth(root, cases, id, run, name, old, append(data, '\n'), start, func() bool {
		current, e := read(root, name, "")
		return e == nil && bytes.Equal(old, current) && owned()
	})
}

func matchingStart(data []byte, end endRecord) []byte {
	var start []byte
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var r struct {
			Case, Day, Event, Step, Mode string
			Run                          string `json:"run_id"`
		}
		if !uniqueObject(line) || json.Unmarshal(line, &r) != nil {
			return nil
		}
		if r.Run != end.Run {
			continue
		}
		if start != nil || r.Event != "start" || r.Case != end.Case || r.Day != end.Day || r.Step != end.Step || r.Mode != end.Mode {
			return nil
		}
		start = line
	}
	return start
}
