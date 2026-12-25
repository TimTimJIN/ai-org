package autopilot

import (
	"bytes"
	"encoding/json"
	"os"
)

const limitsFile = "limits.json"

// EditLimits applies integer changes and an optional window replacement to the
// present settings and returns the complete settings. parseLimits stays
// authoritative for both the input and the result.
func EditLimits(raw []byte, changes map[string]int, windows [][3]string) ([]byte, error) {
	if len(changes) == 0 && windows == nil {
		return nil, ErrBlocked
	}
	l, err := parseLimits(raw)
	if err != nil {
		return nil, ErrBlocked
	}
	fields := map[string]*int{"max_runs_per_day": &l.Runs, "max_minutes_per_day": &l.Minutes, "max_runs_per_case_per_day": &l.PerCase,
		"run_minutes": &l.Run, "turn_minutes": &l.Turn, "max_reviews": &l.Reviews}
	for key, value := range changes {
		if fields[key] == nil {
			return nil, ErrBlocked
		}
		*fields[key] = value
	}
	if windows != nil {
		l.Windows = make([]window, 0, len(windows)) // Empty means never run.
		for _, w := range windows {
			l.Windows = append(l.Windows, window{w[0], w[1], w[2]})
		}
	}
	data, err := json.MarshalIndent(l, "", " ")
	if err != nil {
		return nil, ErrBlocked
	}
	if _, err = parseLimits(data); err != nil {
		return nil, ErrBlocked
	}
	return data, nil
}

// ShowLimits returns the complete settings in force. A nil root has no file.
func ShowLimits(root *os.Root) ([]byte, error) {
	raw := []byte("{}")
	var err error
	if root != nil {
		if raw, err = read(root, limitsFile, "{}"); err != nil {
			return nil, ErrBlocked
		}
	}
	l, err := parseLimits(raw)
	if err != nil {
		return nil, ErrBlocked
	}
	return json.MarshalIndent(l, "", " ")
}

// SetLimits changes the settings file unless someone else changed it meanwhile.
// A hand edit between the last check and the replacement can still be lost.
func SetLimits(root *os.Root, changes map[string]int, windows [][3]string) ([]byte, error) {
	if root == nil {
		return nil, ErrBlocked
	}
	old, err := read(root, limitsFile, "{}")
	if err != nil {
		return nil, ErrBlocked
	}
	data, err := EditLimits(old, changes, windows)
	if err != nil {
		return nil, err
	}
	return data, replaceFile(root, limitsFile, data, func() bool {
		now, err := read(root, limitsFile, "{}")
		return err == nil && bytes.Equal(now, old)
	})
}
