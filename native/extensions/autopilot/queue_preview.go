package autopilot

import (
	"os"
	"time"
)

// PreviewQueue checks a named queue without creating a reservation, pulse,
// journal, or result. The project probe may take time. A prediction is never
// permission to run a step.
func PreviewQueue(root *os.Root, id string, now func() time.Time, eligible func(string) bool) (Decision, error) {
	d := Decision{Action: "none", Case: id}
	if root == nil || now == nil || !caseID.MatchString(id) {
		return Decision{}, invalid
	}
	at := now()
	p, err := Inspect(root, id, at)
	if err != nil {
		return Decision{}, err
	}
	if p.State != "ready" {
		d.Why = p.State
		return d, nil
	}
	if !LockedBy(root, id, "") {
		d.Why = "locked"
		return d, nil
	}
	day := at.Format("2006-01-02")
	inputs := func() ([3]string, error) {
		var data [3]string
		for i, in := range [][2]string{{"limits.json", "{}"}, {"schedule.json", `{"entries":[]}`}, {"runs/" + day + ".jsonl", ""}} {
			b, e := read(root, in[0], in[1])
			if e != nil {
				return data, e
			}
			data[i] = string(b)
		}
		return data, nil
	}
	before, err := inputs()
	if err != nil {
		return Decision{}, err
	}
	limits, err := parseLimits([]byte(before[0]))
	if err != nil {
		return Decision{}, err
	}
	d.Why = "blocked"
	if eligible == nil || !eligible(p.Project) {
		return d, nil
	}
	end := now()
	if end.Format("2006-01-02") != day {
		return d, nil
	}
	after, err := inputs()
	if err != nil || before != after {
		return d, nil
	}
	current, err := Inspect(root, id, end)
	if err != nil || current != p || Blocked(root, id) {
		return d, nil
	}
	return Decision{Action: "would_run", Case: id, Mode: "unattended", Minutes: min(limits.Run, p.Budget)}, nil
}
