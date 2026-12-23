package autopilot

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"time"
)

type Work struct {
	ID                                                  string
	Priority, EstimateMinutes                           int
	Requires                                            []string
	Commit                                              string
	Criteria, Tests, Claude, Gemini, Released, Accepted bool
	Block                                               string
	TestingUntil, RetryAfter                            time.Time
	Failure, Correction                                 string
}
type Board struct {
	Revision int
	Owner    string
	Pending  string
	Items    []Work
}
type Selection struct {
	ID, Action      string
	EstimateMinutes int
}

var revisionID = regexp.MustCompile("^[a-f0-9]{7,40}$")

// Stage separates local evidence, release and actual acceptance.
func (w Work) Stage(at time.Time) string {
	if w.Block != "" {
		return "blocked"
	}
	if !w.TestingUntil.IsZero() {
		if at.Before(w.TestingUntil) {
			return "testing"
		}
		return "inspect_test"
	}
	if w.Failure != "" && (w.Correction == "" || at.Before(w.RetryAfter)) {
		return "retry_wait"
	}
	if w.Commit == "" {
		return "implement"
	}
	if !w.Criteria {
		return "criteria"
	}
	if !w.Tests {
		return "test"
	}
	if !w.Claude || !w.Gemini {
		return "review"
	}
	if !w.Released {
		return "release_pending"
	}
	if !w.Accepted {
		return "acceptance_pending"
	}
	return "accepted"
}

func (b Board) Select(owner string, at time.Time) (Selection, error) {
	if b.Owner == "" || owner != b.Owner || b.Revision < 1 || len(b.Items) == 0 {
		return Selection{}, ErrBlocked
	}
	items := map[string]Work{}
	for _, w := range b.Items {
		if !stepID.MatchString(w.ID) || items[w.ID].ID != "" || w.Priority < 0 || w.EstimateMinutes < 0 || w.Commit != "" && !revisionID.MatchString(w.Commit) || w.Accepted && !w.Released || w.Released && (!w.Criteria || !w.Tests || !w.Claude || !w.Gemini || w.Commit == "") {
			return Selection{}, invalid
		}
		items[w.ID] = w
	}
	visiting, done := map[string]bool{}, map[string]bool{}
	var valid func(string) bool
	valid = func(id string) bool {
		if visiting[id] || items[id].ID == "" {
			return false
		}
		if done[id] {
			return true
		}
		visiting[id] = true
		for _, dep := range items[id].Requires {
			if !valid(dep) {
				return false
			}
		}
		visiting[id] = false
		done[id] = true
		return true
	}
	for _, w := range b.Items {
		if !valid(w.ID) {
			return Selection{}, invalid
		}
	}
	if b.Pending != "" {
		w, ok := items[b.Pending]
		if !ok {
			return Selection{}, invalid
		}
		action := w.Stage(at)
		switch action {
		case "testing", "inspect_test", "blocked", "retry_wait":
		default:
			action = "reconcile"
		}
		return Selection{w.ID, action, w.EstimateMinutes}, nil
	}
	ready := func(w Work) bool {
		switch w.Stage(at) {
		case "implement", "criteria", "test", "review":
			return true
		}
		return false
	}
	var best Work
	all := true
	for _, w := range b.Items {
		if w.Stage(at) != "accepted" {
			all = false
		}
		if !ready(w) {
			continue
		}
		ok := true
		for _, dep := range w.Requires {
			if !slices.Contains([]string{"release_pending", "acceptance_pending", "accepted"}, items[dep].Stage(at)) {
				ok = false
				break
			}
		}
		if ok && (best.ID == "" || w.Priority < best.Priority) {
			best = w
		}
	}
	if best.ID != "" {
		return Selection{best.ID, best.Stage(at), best.EstimateMinutes}, nil
	}
	if all {
		return Selection{Action: "accepted"}, nil
	}
	return Selection{Action: "waiting"}, nil
}

// Snapshots are immutable. Link publishes the fully synced file only if
// no other writer won this revision. A missing/invalid predecessor blocks.
func SaveBoard(dir, owner string, b Board) error {
	if _, e := b.Select(owner, time.Now()); e != nil {
		return e
	}
	if b.Revision > 1 {
		prior, e := LoadBoard(dir, b.Revision-1)
		if e != nil || prior.Owner != owner {
			return ErrBlocked
		}
		for _, old := range prior.Items {
			i := slices.IndexFunc(b.Items, func(w Work) bool { return w.ID == old.ID })
			if i < 0 || old.Block != "" && b.Items[i].Block != old.Block {
				return ErrBlocked
			}
		}
	}
	f, e := os.CreateTemp(dir, ".checkpoint-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(b)
	if e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	return os.Link(f.Name(), boardPath(dir, b.Revision))
}
func boardPath(dir string, revision int) string {
	return fmt.Sprintf("%s/board-%09d.json", dir, revision)
}
func LoadBoard(dir string, revision int) (Board, error) {
	var b Board
	raw, e := os.ReadFile(boardPath(dir, revision))
	if e != nil || decode(raw, &b) != nil || b.Revision != revision {
		return Board{}, invalid
	}
	_, e = b.Select(b.Owner, time.Now())
	return b, e
}
