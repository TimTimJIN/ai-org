package autopilot

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

type Work struct {
	OffReviewCommit                                     string `json:",omitempty"`
	Observation                                         string `json:",omitempty"`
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
	Reconciled *Resolution `json:",omitempty"`
	Revision   int
	Owner      string
	Pending    string
	Items      []Work
}

// Resolution records which pending checkpoint was inspected. It is never
// permission to clear a hold or release a change.
type Resolution struct {
	Revision     int
	ID, Evidence string
}

// An identifier alone cannot clear an interrupted operation. Verify the
// local reconciliation record, never interpreting its text as a command.
func (r Resolution) supported(dir, owner string) bool {
	prior, err := os.Lstat(boardPath(dir, r.Revision))
	if err != nil || !prior.Mode().IsRegular() {
		return false
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer root.Close()
	name := "resolution-" + r.Evidence + ".json"
	st, err := root.Lstat(name)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 32768 {
		return false
	}
	raw, err := root.ReadFile(name)
	var receipt struct {
		Revision           int
		ID, Owner, Summary string
		Checked            time.Time
	}
	return err == nil && decodeCheckpoint(raw, &receipt) == nil && receipt.Revision == r.Revision && receipt.ID == r.ID && receipt.Owner == owner && strings.TrimSpace(receipt.Summary) != "" && !receipt.Checked.Before(prior.ModTime()) && !receipt.Checked.After(time.Now())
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
	if w.Failure != "" && (strings.TrimSpace(w.Correction) == "" || at.Before(w.RetryAfter)) {
		return "retry_wait"
	}
	if w.Observation != "" {
		return "measuring"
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
	if !w.Claude || (!w.Gemini && !w.HasOffReview()) {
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
		if items[w.ID].ID != "" || !w.valid() {
			return Selection{}, invalid
		}
		items[w.ID] = w
	}
	// A completed intermediate item cannot mask a newly blocked prerequisite.
	visiting, done := map[string]bool{}, map[string]bool{}
	dependenciesReady := map[string]bool{}
	var valid func(string) bool
	valid = func(id string) bool {
		if visiting[id] || items[id].ID == "" {
			return false
		}
		if done[id] {
			return true
		}
		visiting[id] = true
		dependenciesReady[id] = true
		for _, dep := range items[id].Requires {
			if !valid(dep) {
				return false
			}
			if !dependenciesReady[dep] || !slices.Contains([]string{"release_pending", "acceptance_pending", "accepted"}, items[dep].Stage(at)) {
				dependenciesReady[id] = false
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
		if dependenciesReady[w.ID] && (best.ID == "" || w.Priority < best.Priority) {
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
	if b.Revision == 1 && b.Reconciled != nil {
		return ErrBlocked
	}
	if b.Revision > 1 {
		prior, e := LoadBoard(dir, b.Revision-1)
		if e != nil || prior.Owner != owner {
			return ErrBlocked
		}
		if prior.Pending != "" && prior.Pending != b.Pending {
			r := b.Reconciled
			if r == nil || r.Revision != prior.Revision || r.ID != prior.Pending || !stepID.MatchString(r.Evidence) || b.Pending != "" || !r.supported(dir, owner) {
				return ErrBlocked
			}
		} else if b.Reconciled != nil {
			return ErrBlocked
		}
		for _, old := range prior.Items {
			i := slices.IndexFunc(b.Items, func(w Work) bool { return w.ID == old.ID })
			if i < 0 || old.Block != "" && b.Items[i].Block != old.Block {
				return ErrBlocked
			}
			// A test or hold can mask a retry delay in Stage.
			if old.Failure != "" && (strings.TrimSpace(old.Correction) == "" || time.Now().Before(old.RetryAfter)) {
				next := b.Items[i]
				if next.Failure != old.Failure || next.RetryAfter.Before(old.RetryAfter) {
					return ErrBlocked
				}
			}
			// Inspect the previous test before clearing or replacing it.
			// A non-pending test must first be made the pending checkpoint.
			if !old.TestingUntil.IsZero() && !old.TestingUntil.Equal(b.Items[i].TestingUntil) {
				if prior.Pending != old.ID || b.Pending != "" {
					return ErrBlocked
				}
			}
			if old.Commit != "" && b.Items[i].Commit != old.Commit {
				// A new commit must be registered before release or acceptance.
				w := b.Items[i]
				if w.Accepted || w.Released {
					return ErrBlocked
				}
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

func (w Work) HasOffReview() bool {
	return !w.Gemini && len(w.OffReviewCommit) == 40 && revisionID.MatchString(w.OffReviewCommit) && w.Commit == w.OffReviewCommit
}
func (w Work) valid() bool {
	if w.OffReviewCommit != "" && (!w.HasOffReview() || !w.Claude || !w.Tests || !w.Criteria) {
		return false
	}
	if !stepID.MatchString(w.ID) || w.Priority < 0 || w.EstimateMinutes < 0 {
		return false
	}
	if w.Observation != "" && (!stepID.MatchString(w.Observation) || w.Accepted) {
		return false
	}
	if w.Commit != "" && !revisionID.MatchString(w.Commit) {
		return false
	}
	if !w.Released {
		return !w.Accepted
	}
	return w.Criteria && w.Tests && w.Claude && (w.Gemini || w.HasOffReview()) && w.Commit != ""
}
