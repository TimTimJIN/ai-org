package autopilot

import (
	"bytes"
	"encoding/json"
	"os"
	"time"
)

// The host appends its final record before requesting a cursor update.
// A relay result on its own does not establish successful cleanup.
type journalPair struct{ start, end []byte }

func (p *journalPair) matches(cases *os.Root, c Completion, start, end []byte) bool {
	if cases == nil || len(start) == 0 || len(end) == 0 {
		return false
	}
	if p.start != nil && (!bytes.Equal(start, p.start) || !bytes.Equal(end, p.end)) {
		return false
	}
	st, err := cases.Lstat(c.Case)
	if err != nil || !st.IsDir() {
		return false
	}
	folder, err := cases.OpenRoot(c.Case)
	if err != nil {
		return false
	}
	defer folder.Close()
	if !safeJournal(folder, caseJournal) {
		return false
	}
	mirror, err := read(folder, caseJournal, "")
	tail := append(bytes.Clone(end), '\n')
	if err != nil || !bytes.HasSuffix(mirror, tail) || !acceptRecord(bytes.TrimSuffix(mirror, tail), c.Case, c.Run, start) {
		return false
	}
	current, err := cases.Lstat(c.Case)
	opened, e := folder.Stat(".")
	if err != nil || e != nil || !os.SameFile(st, current) || !os.SameFile(st, opened) {
		return false
	}
	p.start, p.end = start, end
	return true
}

func (p *journalPair) recordedCompletion(root, cases *os.Root, c Completion, owner int) bool {
	lock, err := read(root, "LOCK", "")
	var l struct {
		PID  int
		Day  string
		Case string
		Run  string `json:"run_id"`
	}
	if err != nil || owner <= 0 || !uniqueObject(lock) || json.Unmarshal(lock, &l) != nil || l.PID != owner || l.Case != c.Case || l.Run != c.Run {
		return false
	}
	if _, err := time.Parse("2006-01-02", l.Day); err != nil {
		return false
	}
	name := "runs/" + l.Day + ".jsonl"
	if !safeJournal(root, name) {
		return false
	}
	data, err := read(root, name, "")
	if err != nil {
		return false
	}
	var start, end []byte
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var e struct {
			Case, Step, Day, Event, Kind string
			Run                          string `json:"run_id"`
			Relay                        string `json:"relay_run_id"`
			Exit                         *int   `json:"exit_code"`
			Hold                         *bool
		}
		if !uniqueObject(line) || json.Unmarshal(line, &e) != nil {
			return false
		}
		if e.Run != c.Run {
			continue
		}
		if e.Day != l.Day || e.Case != c.Case || e.Step != c.Step {
			return false
		}
		switch e.Event {
		case "start":
			if start != nil {
				return false
			}
			start = line
		case "end":
			if start == nil || end != nil || e.Relay != c.Relay || e.Kind != "done" || e.Exit == nil || *e.Exit != 0 || e.Hold == nil || *e.Hold {
				return false
			}
			end = line
		default:
			return false
		}
	}
	return bytes.HasSuffix(data, append(bytes.Clone(end), '\n')) && p.matches(cases, c, start, end)
}

// SaveCompletion runs under the existing host LOCK. The exclusive staging
// file serializes competing confirmations. A leftover file blocks retry.
func SaveCompletion(root, cases *os.Root, c Completion, owner int, available func() bool) (Position, error) {
	return savePaired(root, cases, c, owner, available, journalPair{})
}
func savePaired(root, cases *os.Root, c Completion, owner int, available func() bool, pair journalPair) (Position, error) {
	pos, err := CompletedCursor(root, c)
	if err != nil || available == nil || !pair.recordedCompletion(root, cases, c, owner) || !available() {
		return Position{}, ErrBlocked
	}
	return savePosition(root, c.Case, pos, func() bool {
		if !available() || !pair.recordedCompletion(root, cases, c, owner) {
			return false
		}
		latest, err := CompletedCursor(root, c)
		return err == nil && latest == pos
	})
}

func savePosition(root *os.Root, id string, pos Position, recheck func() bool) (Position, error) {
	raw, err := json.Marshal(pos)
	if err != nil {
		return Position{}, ErrBlocked
	}
	if err = replaceFile(root, "queue-"+id+".state.json", append(raw, '\n'), recheck); err != nil {
		return Position{}, err
	}
	return pos, nil
}

// changeFile edits a settings file unless someone else changed it meanwhile.
// A hand edit between the last check and the replacement can still be lost.
func changeFile(root *os.Root, name, fallback string, edit func([]byte) ([]byte, error)) ([]byte, error) {
	if root == nil {
		return nil, ErrBlocked
	}
	old, err := read(root, name, fallback)
	if err != nil {
		return nil, ErrBlocked
	}
	data, err := edit(old)
	if err != nil {
		return nil, err
	}
	if err = replaceFile(root, name, data, func() bool {
		now, err := read(root, name, fallback)
		return err == nil && bytes.Equal(now, old)
	}); err != nil {
		return nil, err
	}
	return data, nil
}

// replaceFile publishes data under name in one step, or leaves name as it was.
// recheck runs after staging, immediately before the replacement.
func replaceFile(root *os.Root, name string, data []byte, recheck func() bool) error {
	tmp := name + ".committing"
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return ErrBlocked
	}
	original, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return ErrBlocked
	}
	ownsFile := func() bool {
		st, e := root.Lstat(tmp)
		return e == nil && st.Mode().IsRegular() && os.SameFile(original, st)
	}
	staged := true
	defer func() {
		if staged && ownsFile() {
			_ = root.Remove(tmp)
		}
	}()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return ErrBlocked
	}
	if !recheck() {
		return ErrBlocked
	}
	raw, err := read(root, tmp, "")
	if err != nil || !ownsFile() || !bytes.Equal(raw, data) {
		return ErrBlocked
	}
	if err = root.Rename(tmp, name); err != nil {
		return err
	}
	staged = false
	return nil
}
