package autopilot

import (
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
		"run_minutes": &l.Run, "turn_minutes": &l.Turn, "max_reviews": &l.Reviews, "max_parallel": &l.Parallel}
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

// SetLimits changes the settings file.
func SetLimits(root *os.Root, changes map[string]int, windows [][3]string) ([]byte, error) {
	return changeFile(root, limitsFile, "{}", func(old []byte) ([]byte, error) { return EditLimits(old, changes, windows) })
}
