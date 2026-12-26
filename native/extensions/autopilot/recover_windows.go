package autopilot

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"time"
)

type leftover struct {
	Case, At string
	Run      string `json:"run_id"`
	PID      int
	Started  json.RawMessage
}

// relayAlive reports whether the relay that wrote RUNNING may still work.
// An unreadable record cannot name a process, so the hold covers that case.
func relayAlive(folder *os.Root) bool {
	var r struct {
		PID int
		At  string
	}
	raw, e := read(folder, "relay/RUNNING", "")
	if e != nil || !uniqueObject(raw) || json.Unmarshal(raw, &r) != nil {
		return false
	}
	created, alive := processCreated(r.PID)
	if !alive || created.IsZero() {
		return alive
	}
	at, e := time.Parse(time.RFC3339, r.At)
	if e != nil {
		at, e = time.ParseInLocation(stampLayout, r.At, time.Local)
	}
	return e != nil || !created.After(at.Add(5*time.Second))
}

// RecoverStale settles a run whose scheduler vanished without an end record.
// The case is held first, and LOCK is removed last and only if it is still the
// same file. tidy receives the finished relay's run ID, or "", and cleans up
// what that relay alone left behind. Any failure keeps LOCK, which stops
// further runs until a person has looked. Nothing is ever restarted here.
func RecoverStale(root, cases *os.Root, now func() time.Time, tidy func(id, relay string) ([]string, error)) (string, error) {
	if root == nil || cases == nil || now == nil || tidy == nil {
		return "", ErrBlocked
	}
	result := "none"
	for _, name := range slots {
		action, e := recoverSlot(root, cases, name, now, tidy)
		if e != nil || action == "recover" {
			return action, e // One thing at a time. The next turn looks again.
		}
		if action != "none" {
			result = action
		}
	}
	return result, nil
}

func recoverSlot(root, cases *os.Root, name string, now func() time.Time, tidy func(id, relay string) ([]string, error)) (string, error) {
	st, e := root.Lstat(name)
	if errors.Is(e, os.ErrNotExist) {
		return "none", nil
	}
	if e != nil || !st.Mode().IsRegular() {
		return "review", ErrBlocked
	}
	raw, e := read(root, name, "")
	if e != nil {
		return "review", ErrBlocked
	}
	var l leftover
	alive, busy := false, false
	if json.Unmarshal(raw, &l) == nil {
		alive = lockAlive(l.PID, l.Started)
		if caseID.MatchString(l.Case) {
			folder, e := cases.OpenRoot(l.Case)
			if e != nil {
				return "review", ErrBlocked
			}
			busy = relayAlive(folder)
			folder.Close()
		}
	}
	data := raw
	if len(data) == 0 {
		data = []byte(" ") // Present but empty: half written, not absent.
	}
	action, id, run, day := RecoverPlan(data, now().Sub(st.ModTime()), alive, busy)
	if action == "review" {
		return action, ErrBlocked
	}
	if action != "recover" {
		return action, nil
	}
	h := QueueHost{Root: root, Case: id, Now: now}
	if e = h.hold(Invocation{Case: id, Run: run}); e != nil {
		return "review", e
	}
	// Only the result file this run was given may name its relay.
	var result struct {
		Run string `json:"run_id"`
	}
	b, e := read(root, "results/"+run+".json", "")
	if e != nil || !uniqueObject(b) || json.Unmarshal(b, &result) != nil || !stepID.MatchString(result.Run) {
		result.Run = ""
	}
	notes, e := tidy(id, result.Run)
	if e != nil {
		return "review", e
	}
	if e = journalTurn(root, func() error { return endStale(root, cases, name, id, run, day, raw, notes, now()) }); e != nil {
		return "review", e
	}
	if !releaseSlot(root, name, st, raw) {
		return "review", ErrBlocked
	}
	return action, nil
}

// endStale closes the start record if there is one. A run that never recorded
// its start gets no end either: an unmatched end would invalidate the history.
func endStale(root, cases *os.Root, slot, id, run, day string, lock []byte, notes []string, at time.Time) error {
	name := "runs/" + day + ".jsonl"
	old, e := read(root, name, "")
	if e != nil || len(old) > 0 && old[len(old)-1] != '\n' {
		return ErrBlocked
	}
	var start, ended []byte
	var s struct {
		Step, Mode, At string
		Cap            int `json:"minutes_cap"`
	}
	for _, line := range bytes.Split(old, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var r record
		if !uniqueObject(line) || json.Unmarshal(line, &r) != nil {
			return ErrBlocked
		}
		if r.Run != run {
			continue
		}
		if r.Case != id || r.Day != day {
			return ErrBlocked
		}
		if r.Event == "end" && start != nil && ended == nil {
			ended = bytes.TrimSpace(line)
			continue
		}
		if r.Event != "start" || start != nil || json.Unmarshal(line, &s) != nil {
			return ErrBlocked
		}
		start = bytes.TrimSpace(line)
	}
	// The two journals are written one after the other. If only one of them has
	// a record, neither a second end nor a silent release may hide that.
	if !sameRecords(cases, id, run, start, ended) {
		return ErrBlocked
	}
	if start == nil || ended != nil {
		return nil // Never begun, or ended just before the crash.
	}
	// The real duration is unknown. Count what elapsed, up to the granted cap,
	// so a crash can never hand time back to the daily limit.
	minutes := s.Cap
	if begun, e := time.ParseInLocation(stampLayout, s.At, at.Location()); e == nil && !begun.After(at) {
		minutes = min(minutes, int((at.Sub(begun)+time.Minute-1)/time.Minute))
	}
	end := map[string]any{"event": "end", "day": day, "at": at.Format(stampLayout), "run_id": run, "case": id, "mode": s.Mode, "exit_code": nil, "kind": "crash", "reason": "", "minutes": min(1440, max(0, minutes)), "relay_run_id": nil, "notes": append([]string{"前の自動運転の実行が終わりの記録なしで止まっていました。"}, notes...), "hold": true}
	if s.Step != "" {
		end["step"] = s.Step
	}
	row, e := json.Marshal(end)
	if e != nil || len(old)+len(row)+1 > 8<<20 {
		return ErrBlocked
	}
	return appendBoth(root, cases, id, run, name, old, append(row, '\n'), start, func() bool {
		b, e := read(root, name, "")
		l, le := read(root, slot, "")
		return e == nil && le == nil && bytes.Equal(b, old) && bytes.Equal(l, lock)
	})
}

// sameRecords reports whether the case journal holds exactly these rows of run.
func sameRecords(cases *os.Root, id, run string, want ...[]byte) bool {
	raw, e := read(cases, id+"/"+caseJournal, "")
	if e != nil {
		return false
	}
	want = slices.DeleteFunc(want, func(b []byte) bool { return b == nil })
	for _, line := range bytes.Split(raw, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var r record
		if !uniqueObject(line) || json.Unmarshal(line, &r) != nil {
			return false
		}
		if r.Run != run {
			continue
		}
		if len(want) == 0 || !bytes.Equal(line, want[0]) {
			return false
		}
		want = want[1:]
	}
	return len(want) == 0
}
