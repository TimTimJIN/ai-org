package autopilot

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// The operator supplies an ordered, finite list. Never interpret prose in STATUS
// or a model response as an instruction to start another job.
type QueueStep struct{ ID, Task string }
type queue struct {
	Case, Project string
	Steps         []QueueStep
}
type cursor struct {
	Digest  string
	Next    *int
	Pending *string
}
type Plan struct {
	State     string `json:"state"`
	Digest    string `json:"digest,omitempty"`
	Next      int    `json:"next"`
	Step      string `json:"step,omitempty"`
	Remaining int    `json:"remaining"`
	Budget    int    `json:"minutes_left"`
	Slots     int    `json:"runs_left"`
	Project   string `json:"-"`
}

var stepID = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$")

// A missing cursor is not initial state: losing it must never replay completed work.
func Inspect(root *os.Root, id string, at time.Time) (Plan, error) {
	return inspect(root, id, at, false, "")
}
func inspect(root *os.Root, id string, at time.Time, staging bool, expectedPending string) (Plan, error) {
	var p Plan
	if !caseID.MatchString(id) {
		return p, invalid
	}
	state := func(s string) (Plan, error) { p.State = s; return p, nil }
	if present(root, "STOP") {
		return state("stopped")
	}
	if held(root, id) {
		return state("held")
	}
	if present(root, "continuous-"+id+".lock") {
		return state("locked")
	}
	b, e := read(root, "limits.json", "{}")
	if e != nil {
		return p, e
	}
	l, e := parseLimits(b)
	if e != nil {
		return p, e
	}
	day := at.Format("2006-01-02")
	b, e = read(root, "runs/"+day+".jsonl", "")
	if e != nil {
		return p, e
	}
	n, m, per, e := usage(b, day, l)
	if e != nil {
		return p, e
	}
	p.Budget = max(0, l.Minutes-m)
	p.Slots = max(0, min(l.Runs-n, l.PerCase-per[id]))
	b, e = read(root, "schedule.json", `{"entries":[]}`)
	if e != nil {
		return p, e
	}
	entries, e := schedule(b)
	if e != nil {
		return p, e
	}
	for _, entry := range entries {
		if entry.Case == id {
			return state("schedule_conflict")
		}
	}
	base := "queue-" + id
	if !staging && present(root, base+".state.json.committing") {
		return state("interrupted")
	}
	b, e = read(root, base+".json", "")
	if e != nil {
		return p, e
	}
	if len(b) == 0 {
		return state("no_queue")
	}
	var q queue
	if decode(b, &q) != nil || !q.validFor(id) {
		return p, invalid
	}
	hash := sha256.Sum256(b)
	p.Digest = hex.EncodeToString(hash[:])
	b, e = read(root, base+".state.json", "")
	if e != nil {
		return p, e
	}
	var c cursor
	if len(b) == 0 {
		return state("uninitialized")
	}
	if !uniqueObject(b) || decode(b, &c) != nil || c.Next == nil || c.Pending == nil || *c.Next < 0 || *c.Next > len(q.Steps) {
		return p, invalid
	}
	if c.Digest != p.Digest {
		return state("changed")
	}
	p.Next = *c.Next
	p.Remaining = len(q.Steps) - p.Next
	if *c.Pending != expectedPending {
		return state("interrupted")
	}
	if p.Remaining == 0 {
		return state("complete")
	}
	if l.mode(at) != "unattended" {
		return state("outside")
	}
	if p.Budget == 0 || p.Slots == 0 {
		return state("limit")
	}
	p.Step = q.Steps[p.Next].ID
	p.Project = q.Project
	return state("ready")
}

// LockedBy is used for the second pass, after the Python host took the existing global lock.
func LockedBy(root *os.Root, id, run string) bool {
	if run == "" {
		return !present(root, "LOCK")
	}
	b, e := read(root, "LOCK", "")
	var lock struct {
		Case string
		Run  string `json:"run_id"`
	}
	return e == nil && uniqueObject(b) && json.Unmarshal(b, &lock) == nil && lock.Case == id && lock.Run == run
}

// Both the host and the native planner must see exactly the same project
// and task. A case-insensitive JSON decoder alone can select a different
// value from a case-sensitive reader.
func (q *queue) UnmarshalJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if !uniqueObject(raw) || json.Unmarshal(raw, &fields) != nil || len(fields) != 3 {
		return invalid
	}
	var steps []json.RawMessage
	if json.Unmarshal(fields["case"], &q.Case) != nil || json.Unmarshal(fields["project"], &q.Project) != nil || json.Unmarshal(fields["steps"], &steps) != nil || len(steps) > 200 {
		return invalid
	}
	q.Steps = make([]QueueStep, len(steps))
	for i, step := range steps {
		var pair map[string]json.RawMessage
		if !uniqueObject(step) || json.Unmarshal(step, &pair) != nil || len(pair) != 2 {
			return invalid
		}
		if json.Unmarshal(pair["id"], &q.Steps[i].ID) != nil || json.Unmarshal(pair["task"], &q.Steps[i].Task) != nil {
			return invalid
		}
	}
	return nil
}

func (q queue) validFor(id string) bool {
	if q.Case != id || q.Project == "" || len(q.Steps) == 0 || len(q.Steps) > 200 {
		return false
	}
	seen := map[string]bool{}
	for _, step := range q.Steps {
		if !stepID.MatchString(step.ID) || seen[step.ID] || strings.TrimSpace(step.Task) == "" || strings.ContainsRune(step.Task, 0) || utf8.RuneCountInString(step.Task) > 4000 {
			return false
		}
		seen[step.ID] = true
	}
	return true
}
