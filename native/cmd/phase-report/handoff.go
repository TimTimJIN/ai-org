package main

import (
	"ai-org/native/extensions/autopilot"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"
)

// The handoff is a plan, never a release instruction. The recipient must
// reacquire the case, read current controls and repeat the audit before acting.
type handoff struct {
	Revision int
	Head     string
	Steps    []step
	Deferred map[string]string
	State    string
}
type step struct {
	AdjustedMinutes *float64 `json:",omitempty"`
	CalibrationRuns int      `json:",omitempty"`
	ID              string
	Actions         []string
	EstimateMinutes *int
}

func (h *handoff) calibrate(m autopilot.Metrics) {
	for i := range h.Steps {
		s := &h.Steps[i]
		u := m.ByItem[s.ID]
		s.AdjustedMinutes = u.AdjustedMinutes(s.EstimateMinutes)
		s.CalibrationRuns = 0
		if s.AdjustedMinutes != nil {
			s.CalibrationRuns = u.Calibration.Runs
		}
	}
}

// Reject a superseded snapshot, including a partially damaged newer revision.
func current(dir string, revision int) error {
	list, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	found := false
	name := fmt.Sprintf("board-%09d.json", revision)
	for _, entry := range list {
		n := entry.Name()
		if !strings.HasPrefix(n, "board-") {
			continue
		}
		var rev int
		if _, err := fmt.Sscanf(n, "board-%d.json", &rev); err != nil || rev < 1 || fmt.Sprintf("board-%09d.json", rev) != n || rev > revision || !entry.Type().IsRegular() {
			return fmt.Errorf("invalid or superseded board")
		}
		if n == name {
			found = true
		}
	}
	if !found {
		return fmt.Errorf("board not found")
	}
	return nil
}
func split(w autopilot.Work, a audit) []string {
	if w.Commit != "" && a.Stage == "unverified_commit" {
		return []string{"verify_commit"}
	}
	var result []string
	if a.Development != nil {
		for _, kind := range a.Development.MajorOpen {
			result = append(result, "resolve_major_"+kind)
		}
	}
	// Corrections may invalidate other results. Re-audit before planning
	// further actions instead of carrying stale checks across revisions.
	if len(result) > 0 {
		return append(result, "reaudit")
	}
	if w.Commit == "" {
		result = append(result, "implement")
	}
	for _, x := range []struct {
		name string
		done bool
	}{{"criteria", w.Criteria}, {"tests", w.Tests}, {"claude", w.Claude}, {"gemini", w.Gemini}} {
		if x.name == "gemini" && w.HasOffReview() {
			if slices.Contains(a.Missing, "display-off") {
				result = append(result, "verify_display-off")
			}
			continue
		}
		if !x.done {
			result = append(result, x.name)
		} else if slices.Contains(a.Missing, x.name) {
			result = append(result, "verify_"+x.name)
		}
	}
	return result
}
func plan(b autopilot.Board, owner, head string, at time.Time, proof map[string]audit) (handoff, error) {
	h := handoff{Revision: b.Revision, Head: head, Deferred: map[string]string{}, State: "waiting"}
	claimed, e := b.Select(owner, at)
	if e != nil {
		return handoff{}, e
	}
	if b.Pending != "" {
		h.State = claimed.Action
		h.Deferred[b.Pending] = claimed.Action
		return h, nil
	}
	items := slices.Clone(b.Items)
	// Select has already rejected cycles and unknown dependencies.
	index := map[string]autopilot.Work{}
	for _, w := range items {
		index[w.ID] = w
	}
	eligible := map[string]bool{}
	var satisfied func(string) bool
	satisfied = func(id string) bool {
		if v, ok := eligible[id]; ok {
			return v
		}
		p := proof[id]
		eligible[id] = false
		if index[id].Stage(at) != p.Stage || !slices.Contains([]string{"accepted", "release_pending", "acceptance_pending"}, p.Stage) || len(p.Missing) > 0 {
			return false
		}
		for _, dep := range index[id].Requires {
			if !satisfied(dep) {
				return false
			}
		}
		eligible[id] = true
		return true
	}
	slices.SortStableFunc(items, func(a, b autopilot.Work) int { return a.Priority - b.Priority })
	complete := true
	for _, w := range items {
		a, ok := proof[w.ID]
		if !ok {
			return handoff{}, fmt.Errorf("missing audit")
		}
		stage := w.Stage(at)
		if stage != "accepted" || a.Stage != "accepted" || len(a.Missing) > 0 {
			complete = false
		}
		switch stage {
		case "testing", "inspect_test", "blocked", "retry_wait", "measuring":
			h.Deferred[w.ID] = stage
			continue
		}
		blocked := false
		for _, id := range w.Requires {
			if !satisfied(id) {
				blocked = true
				break
			}
		}
		if blocked {
			h.Deferred[w.ID] = "dependency"
			continue
		}
		actions := split(w, a)
		if len(actions) == 0 {
			if len(a.Missing) > 0 {
				h.Deferred[w.ID] = "verify_" + a.Missing[0]
			} else {
				h.Deferred[w.ID] = a.Stage
			}
			continue
		}
		s := step{ID: w.ID, Actions: actions}
		if w.EstimateMinutes > 0 {
			v := w.EstimateMinutes
			s.EstimateMinutes = &v
		}
		h.Steps = append(h.Steps, s)
	}
	if complete {
		h.State = "accepted"
	} else if len(h.Steps) > 0 {
		h.State = "ready"
	}
	return h, nil
}

func currentSnapshot(dir string, initial autopilot.Board) error {
	// Verify logical contents as well as the revision number. This
	// observation does not grant ownership or lock the board for the caller.
	latest, err := autopilot.LoadBoard(dir, initial.Revision)
	if err != nil || !reflect.DeepEqual(initial, latest) {
		return fmt.Errorf("checkpoint changed during audit")
	}
	return current(dir, initial.Revision)
}
