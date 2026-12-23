package autopilot

import (
	"bytes"
	"encoding/json"
	"os"
	"time"
)

// The host appends its final record before requesting a cursor update.
// A relay result on its own does not establish successful cleanup.
func recordedCompletion(root *os.Root, c Completion, owner int) bool {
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
	data, err := read(root, "runs/"+l.Day+".jsonl", "")
	if err != nil {
		return false
	}
	started, ended := false, false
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
			if started {
				return false
			}
			started = true
		case "end":
			if !started || ended || e.Relay != c.Relay || e.Kind != "done" || e.Exit == nil || *e.Exit != 0 || e.Hold == nil || *e.Hold {
				return false
			}
			ended = true
		default:
			return false
		}
	}
	return ended
}

// SaveCompletion runs under the existing host LOCK. The exclusive staging
// file serializes competing confirmations. A leftover file blocks retry.
func SaveCompletion(root *os.Root, c Completion, owner int, available func() bool) (Position, error) {
	pos, err := CompletedCursor(root, c)
	if err != nil || available == nil || !recordedCompletion(root, c, owner) || !available() {
		return Position{}, ErrBlocked
	}
	return savePosition(root, c.Case, pos, func() bool {
		if !available() || !recordedCompletion(root, c, owner) {
			return false
		}
		latest, err := CompletedCursor(root, c)
		return err == nil && latest == pos
	})
}

func savePosition(root *os.Root, id string, pos Position, recheck func() bool) (Position, error) {
	name := "queue-" + id + ".state.json"
	tmp := name + ".committing"
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return Position{}, ErrBlocked
	}
	original, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return Position{}, ErrBlocked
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
	expected, err := json.Marshal(pos)
	if err == nil {
		expected = append(expected, '\n')
		_, err = f.Write(expected)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return Position{}, ErrBlocked
	}
	if !recheck() {
		return Position{}, ErrBlocked
	}
	raw, err := read(root, tmp, "")

	if err != nil || !ownsFile() || !bytes.Equal(raw, expected) {
		return Position{}, ErrBlocked
	}
	if err = root.Rename(tmp, name); err != nil {
		return Position{}, err
	}
	staged = false
	return pos, nil
}
