package autopilot

import (
	"bytes"
	"encoding/json"
	"os"
	"time"
)

// SavePending claims one ready step. No runner may start without the exact
// persisted position. A lost response leaves an interrupted queue.
func SavePending(root *os.Root, id, run string, owner int, want Plan, now func() time.Time, available func(string) bool) (Position, error) {
	check := func(staging bool) bool { return validPending(root, id, run, owner, want, now, available, staging, "") }
	if !check(false) {
		return Position{}, ErrBlocked
	}
	return savePosition(root, id, Position{Digest: want.Digest, Next: want.Next, Pending: run}, func() bool { return check(true) })
}

// VerifyPending checks the saved reservation before the host records a start.
// It never permits a missing reservation or a run already in the journal.
func VerifyPending(root *os.Root, id, run string, owner int, want Plan, now func() time.Time, available func(string) bool) (Position, error) {
	if !validPending(root, id, run, owner, want, now, available, false, run) {
		return Position{}, ErrBlocked
	}
	return Position{Digest: want.Digest, Next: want.Next, Pending: run}, nil
}

func validPending(root *os.Root, id, run string, owner int, want Plan, now func() time.Time, available func(string) bool, staging bool, expectedPending string) bool {
	if !caseID.MatchString(id) || !stepID.MatchString(run) || owner <= 0 || want.State != "ready" || now == nil || available == nil {
		return false
	}
	want.Project = "" // Project is derived only from the digest-checked queue.

	at := now()
	plan, err := inspect(root, id, at, staging, expectedPending)
	if err != nil || plan.State != "ready" {
		return false
	}
	project := plan.Project
	plan.Project = ""
	if plan != want || !LockedBy(root, id, run) || !available(project) {
		return false
	}
	at = now()
	latest, err := inspect(root, id, at, staging, expectedPending)
	plan.Project = project
	if err != nil || latest != plan || present(root, "results/"+run+".json") {
		return false
	}
	lock, e := read(root, "LOCK", "")
	var l struct {
		PID       int
		Day, Case string
		Run       string `json:"run_id"`
	}
	if e != nil || !uniqueObject(lock) || json.Unmarshal(lock, &l) != nil || l.PID != owner || l.Case != id || l.Run != run || l.Day != at.Format("2006-01-02") {
		return false
	}
	data, e := read(root, "runs/"+l.Day+".jsonl", "")
	if e != nil {
		return false
	}
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var row record
		if !uniqueObject(line) || json.Unmarshal(line, &row) != nil || row.Run == run {
			return false
		}
	}
	return true
}
