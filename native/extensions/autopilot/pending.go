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
	if !caseID.MatchString(id) || !stepID.MatchString(run) || owner <= 0 || want.State != "ready" || now == nil || available == nil {
		return Position{}, ErrBlocked
	}
	want.Project = "" // Project is derived only from the digest-checked queue.
	check := func(staging bool) bool {
		at := now()
		plan, err := inspect(root, id, at, staging)
		if err != nil || plan.State != "ready" {
			return false
		}
		project := plan.Project
		plan.Project = ""
		if plan != want || !LockedBy(root, id, run) || !available(project) {
			return false
		}
		at = now()
		latest, err := inspect(root, id, at, staging)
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
	if !check(false) {
		return Position{}, ErrBlocked
	}
	return savePosition(root, id, Position{Digest: want.Digest, Next: want.Next, Pending: run}, func() bool { return check(true) })
}
