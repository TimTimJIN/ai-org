package autopilot

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// slots are the reservations that may exist at the same time. Each belongs to one
// process and one case. A queue run uses the first one only, and only on its own.
var slots = []string{"LOCK", "LOCK-2", "LOCK-3"}

// errNoRoom means that the day is used up and that nothing was written.
var errNoRoom = errors.New("autopilot: the limit of the day is reached")

type slot struct {
	name          string
	raw           []byte
	Case, Project string
	Run           string `json:"run_id"`
	PID           int
}

// taken lists the slots in use. One that cannot be read has no case.
func taken(root *os.Root) (list []slot) {
	for _, name := range slots {
		if !present(root, name) {
			continue
		}
		s := slot{name: name}
		raw, e := read(root, name, "")
		if e != nil || !uniqueObject(raw) || json.Unmarshal(raw, &s) != nil || !caseID.MatchString(s.Case) {
			s = slot{name: name}
		}
		s.raw = raw
		list = append(list, s)
	}
	return list
}

// occupied reports whether another run rules out this one: too many of them, the
// same case, the same or a nested folder, or a run whose folder is not known.
func occupied(others []slot, id, project string, parallel int) bool {
	if len(others) >= parallel {
		return true
	}
	for _, s := range others {
		if s.Case == "" || s.Case == id || s.Project == "" || overlap(s.Project, project) {
			return true
		}
	}
	return false
}

func overlap(a, b string) bool {
	a, b = strings.ToLower(filepath.Clean(a)), strings.ToLower(filepath.Clean(b))
	inside := func(a, b string) bool {
		rel, e := filepath.Rel(a, b)
		return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	return inside(a, b) || inside(b, a)
}

// ownSlot finds the reservation this process made for a case.
func ownSlot(root *os.Root, id string) (slot, error) {
	for _, s := range taken(root) {
		if s.PID == os.Getpid() && s.Case == id && stepID.MatchString(s.Run) {
			return s, nil
		}
	}
	return slot{}, ErrBlocked
}

// Reserved returns the case that run holds a reservation for in process pid.
func Reserved(folder, run string, pid int) (string, error) {
	root, e := os.OpenRoot(folder)
	if e != nil {
		return "", ErrBlocked
	}
	defer root.Close()
	for _, s := range taken(root) {
		if run != "" && s.Run == run && s.PID == pid && s.Case != "" {
			return s.Case, nil
		}
	}
	return "", ErrBlocked
}

func parallelLimit(root *os.Root) (int, error) {
	raw, e := read(root, limitsFile, "{}")
	if e != nil {
		return 0, e
	}
	l, e := parseLimits(raw)
	return l.Parallel, e
}

// room counts the day again while no other run can write its start.
func room(root *os.Root, journal []byte, day string, d Decision) error {
	raw, e := read(root, limitsFile, "{}")
	if e != nil {
		return ErrBlocked
	}
	l, e := parseLimits(raw)
	if e != nil {
		return ErrBlocked
	}
	runs, minutes, per, e := usage(journal, day, l)
	if e != nil {
		return ErrBlocked
	}
	if runs >= l.Runs || per[d.Case] >= l.PerCase || d.Minutes > l.Minutes-minutes {
		return errNoRoom
	}
	return nil
}

// journalTurn lets one writer at a time read and extend the daily journal. The
// system drops the lock when its process ends, so a crash cannot leave it behind.
func journalTurn(root *os.Root, write func() error) error {
	if root == nil {
		return ErrBlocked
	}
	f, e := root.OpenFile("journal.gate", os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return ErrBlocked
	}
	defer f.Close()
	unlock, e := lockGate(f)
	if e != nil {
		return ErrBlocked
	}
	defer unlock()
	return write()
}
