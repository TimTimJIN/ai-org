package autopilot

import (
	"bytes"
	"encoding/json"
	"os"
	"time"
)

// ScheduledJournal writes the ordinary scheduler's start, end and hold in the
// layout shared with queue runs. The callbacks serve one held reservation and
// are not safe for concurrent use. Nothing is dispatched here. outcome is read
// when the run ends and may be nil for a simulation.
func ScheduledJournal(root, cases *os.Root, d Decision, project string, outcome *Outcome, now func() time.Time) (begin func() error, end func(bool, time.Duration) error, hold func() error) {
	var held slot
	var start []byte
	var l struct {
		Day, At, Case string
		Run           string `json:"run_id"`
		PID           int
	}
	name := func() string { return "runs/" + l.Day + ".jsonl" }
	// The reservation itself is identity-checked by its guard. This binds the
	// records to the same bytes, so a replaced LOCK is never written for.
	owned := func() bool {
		if held.name == "" {
			return false
		}
		b, e := read(root, held.name, "")
		return e == nil && bytes.Equal(b, held.raw)
	}
	write := func(old, row, start []byte, check func() bool) error {
		return appendBoth(root, cases, d.Case, l.Run, name(), old, append(row, '\n'), start, func() bool {
			b, e := read(root, name(), "")
			return e == nil && bytes.Equal(b, old) && owned() && check()
		})
	}
	beginRow := func() error {
		if root == nil || cases == nil || now == nil || start != nil || project == "" || !validMode(d.Mode) || d.Minutes < 1 || d.Minutes > 240 {
			return ErrBlocked
		}
		own, e := ownSlot(root, d.Case)
		if e != nil || json.Unmarshal(own.raw, &l) != nil {
			return ErrBlocked
		}
		today := func() bool { return now().Format("2006-01-02") == l.Day }
		if at, e := time.Parse("2006-01-02T15:04:05", l.At); e != nil || at.Format("2006-01-02") != l.Day || !today() {
			return ErrBlocked
		}
		held = own
		old, e := read(root, name(), "")
		if e != nil || len(old) > 0 && old[len(old)-1] != '\n' {
			return ErrBlocked
		}
		if e = room(root, old, l.Day, d); e != nil {
			return e // Another run began since this one was chosen.
		}
		row, e := json.Marshal(map[string]any{"event": "start", "day": l.Day, "at": l.At, "run_id": l.Run, "case": d.Case, "project": project, "mode": d.Mode, "minutes_cap": d.Minutes, "skipped": append([]string{}, d.Skipped...)})
		if e != nil || len(old)+len(row)+1 > 8<<20 || root.MkdirAll("runs", 0700) != nil {
			return ErrBlocked
		}
		if st, e := root.Lstat("runs"); e != nil || !st.IsDir() {
			return ErrBlocked
		}
		if e = write(old, bytes.Clone(row), nil, today); e != nil {
			return e
		}
		start = row
		return nil
	}
	endRow := func(ok bool, elapsed time.Duration) error {
		if start == nil || elapsed < 0 {
			return ErrBlocked
		}
		old, e := read(root, name(), "")
		if e != nil || !bytes.Equal(matchingStart(old, endRecord{Case: d.Case, Run: l.Run, Day: l.Day, Mode: d.Mode}), start) {
			return ErrBlocked
		}
		o := Outcome{Kind: "done", Exit: new(int)}
		if outcome != nil {
			o = *outcome
		} else if !ok {
			*o.Exit = 1
		}
		if !ok && (o.Continue || o.Kind == "" || outcome == nil) {
			o.Kind = "interrupted" // The run itself was fine, but it lost its ground.
		}
		if ok && !o.Continue && outcome != nil {
			return ErrBlocked
		}
		// The day is that of the start, even past midnight.
		row, e := json.Marshal(map[string]any{"event": "end", "day": l.Day, "at": now().Format("2006-01-02T15:04:05"), "run_id": l.Run, "case": d.Case, "mode": d.Mode, "exit_code": o.Exit, "kind": o.Kind, "reason": clip(o.Reason, 2000), "minutes": min(1440, int(elapsed.Round(time.Minute)/time.Minute)), "relay_run_id": orNull(o.Relay), "relay_run_dir": orNull(o.Dir), "notes": append([]string{}, o.Notes...), "hold": !ok})
		if e != nil || len(old)+len(row)+1 > 8<<20 {
			return ErrBlocked
		}
		return write(old, row, start, func() bool { return true })
	}
	begin = func() error { return journalTurn(root, beginRow) }
	end = func(ok bool, elapsed time.Duration) error {
		return journalTurn(root, func() error { return endRow(ok, elapsed) })
	}
	hold = func() error {
		job := Invocation{Case: d.Case, Run: l.Run}
		h := QueueHost{Root: root, Case: d.Case, Now: now}
		if outcome == nil || outcome.Continue || outcome.Kind == "" {
			return h.hold(job)
		}
		return h.holdFor(job, outcome.Kind, clip(outcome.Reason, 2000))
	}
	return
}

// A pre-existing hold also prevents a retry, but it is not evidence that
// this run's hold was recorded. Never replace a different operator's record.
func ConfirmScheduledHold(root *os.Root, id, run string) error {
	if root == nil || !validCaseID(id) || run == "" {
		return ErrBlocked
	}
	var row struct {
		Case string
		Run  string `json:"run_id"`
		Kind string
	}
	b, err := read(root, "holds/"+id+".json", "")
	if err != nil || json.Unmarshal(b, &row) != nil || row.Case != id || row.Run != run || row.Kind != "blocked" {
		return ErrBlocked
	}
	return nil
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func orNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}
