package autopilot

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"unicode/utf8"
)

const scheduleFile, noSchedule = "schedule.json", `{"entries":[]}`

// AddEntry returns raw with an enabled entry for id placed last, replacing any
// existing entry with the same id. An empty task means continue from STATUS.md.
func AddEntry(raw []byte, id, project, task, mode string, rounds int) ([]byte, error) {
	// Marshal would silently alter invalid UTF-8.
	if !filepath.IsAbs(project) || !utf8.ValidString(project) || !utf8.ValidString(task) {
		return nil, ErrBlocked
	}
	kept, _, err := scheduleWithout(raw, id)
	if err != nil {
		return nil, err
	}
	e := entry{Case: id, Project: project, Mode: mode, Rounds: rounds, Enabled: true}
	if task != "" {
		e.Task = &task
	}
	return renderSchedule(append(kept, e))
}

// RemoveEntry returns raw without the entry for id, or ErrNothing if it is absent.
func RemoveEntry(raw []byte, id string) ([]byte, error) {
	kept, found, err := scheduleWithout(raw, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNothing
	}
	return renderSchedule(kept)
}

func scheduleWithout(raw []byte, id string) (kept []entry, found bool, err error) {
	all, err := schedule(raw)
	if err != nil {
		return nil, false, ErrBlocked
	}
	kept = slices.DeleteFunc(all, func(e entry) bool { return e.Case == id })
	return kept, len(kept) != len(all), nil
}

// renderSchedule never returns anything that schedule would refuse to run.
func renderSchedule(entries []entry) ([]byte, error) {
	data, err := json.MarshalIndent(map[string]any{"entries": append([]entry{}, entries...)}, "", " ")
	if err != nil {
		return nil, ErrBlocked
	}
	if _, err = schedule(data); err != nil {
		return nil, ErrBlocked
	}
	return data, nil
}

// ShowSchedule returns every entry with its defaults. A nil root has no file.
func ShowSchedule(root *os.Root) (any, error) {
	raw := []byte(noSchedule)
	var err error
	if root != nil {
		if raw, err = read(root, scheduleFile, noSchedule); err != nil {
			return nil, ErrBlocked
		}
	}
	all, err := schedule(raw)
	if err != nil {
		return nil, ErrBlocked
	}
	return append([]entry{}, all...), nil
}

// AddSchedule saves an entry and returns it as written.
func AddSchedule(root *os.Root, id, project, task, mode string, rounds int) (any, error) {
	data, err := changeFile(root, scheduleFile, noSchedule, func(old []byte) ([]byte, error) {
		return AddEntry(old, id, project, task, mode, rounds)
	})
	if err != nil {
		return nil, err
	}
	all, err := schedule(data)
	if err != nil {
		return nil, err
	}
	return all[len(all)-1], nil
}

// RemoveSchedule deletes the entry of a case. The case itself is not touched.
func RemoveSchedule(root *os.Root, id string) error {
	if root == nil {
		return ErrNothing
	}
	_, err := changeFile(root, scheduleFile, noSchedule, func(old []byte) ([]byte, error) { return RemoveEntry(old, id) })
	return err
}
