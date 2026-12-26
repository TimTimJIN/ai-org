package autopilot

import (
	"os"
	"time"
)

// QueueHealth reports fixed reason codes only. It never reads prompts from run
// logs, starts workers, clears a hold or mistakes a deliberate STOP for an outage.
type QueueHealth struct {
	Status string `json:"status"`
	Alert  bool   `json:"alert"`
	Age    int    `json:"age_minutes"`
}
type pulse struct {
	At     int64
	Status string
}

func Health(root *os.Root, id string, now time.Time) QueueHealth {
	issue := func(s string) QueueHealth { return QueueHealth{Status: s, Alert: true} }
	if !caseID.MatchString(id) {
		return issue("invalid")
	}
	if present(root, "STOP") {
		return QueueHealth{Status: "stopped"}
	}
	plan, e := Inspect(root, id, now)
	if e != nil {
		return issue("invalid")
	}
	switch plan.State {
	case "complete", "outside", "limit", "stopped":
		return QueueHealth{Status: plan.State}
	case "ready", "interrupted":
	default:
		return issue(plan.State)
	}
	b, e := read(root, "queue-"+id+".pulse.json", "")
	var last pulse
	if e != nil || len(b) == 0 || decode(b, &last) != nil || last.At <= 0 || last.At > now.Unix()+60 {
		return issue("no_heartbeat")
	}
	age := max(0, int((now.Unix()-last.At)/60))
	if plan.State == "interrupted" && last.Status != "running" {
		return issue("interrupted")
	}
	h := QueueHealth{Status: last.Status, Age: age}
	switch last.Status {
	case "running":
		// The relay gets 15 minutes for cleanup. Leave five more for reporting.
		raw, e := read(root, "limits.json", "{}")
		if e != nil {
			return issue("invalid")
		}
		l, e := parseLimits(raw)
		if e != nil {
			return issue("invalid")
		}
		if age >= l.Run+20 {
			h.Status = "overdue"
			h.Alert = true
		} else if age >= 5 && !present(root, "LOCK") {
			h.Status = "worker_lost"
			h.Alert = true
		}
	case "idle", "locked", "starting", "limit", "usage", "outside", "complete", "stopped":
		if age >= 35 {
			h.Status = "missed_ticks"
			h.Alert = true
		}
	case "blocked", "git_changed", "error", "interrupted", "changed", "held":
		h.Alert = true
	default:
		return issue("unknown_status")
	}
	return h
}
