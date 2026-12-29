// Package schedcheck predicts what a scheduled run would find, without a model
// and without taking a turn. It only reads. When it cannot tell, it says
// UNKNOWN, and the run must start as before.
package schedcheck

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	Go      = "GO"
	Wait    = "WAIT" // Only with a recorded time at which the reason ends.
	Unknown = "UNKNOWN"
	Hold    = "HOLD" // A stop or a decision of the user. Not a predicted wait.

	turnLife  = 30 * time.Minute // The same limits as in the turn command.
	orderLife = 5 * time.Hour
	keptRuns  = 20
	recheck   = 30 * time.Minute
)

type Row struct {
	Item, Case, Area, Lead, State, Since, Wait string
	Tries                                      int64
	Held, Finished                             bool
}

type Turn struct {
	Item, Case, Area, Task string
	At                     time.Time
}

type Result struct{ Task, Bad string }

type State struct {
	Now          time.Time
	Stops        []string // Stops that cover every case, by short name.
	Runs         []Result
	FailStop     string
	Paused       []string
	Percent      float64
	Reset, Open  time.Time
	Turns        []Turn // Also those that ran out.
	Queue        []Row
	GeminiUsable bool
	// GeminiUnchecked means that nobody can tell whether the app is open.
	GeminiUnchecked bool
	GeminiUntil     time.Time // Zero if no time is recorded.
	EditHeld        string    // Who holds the parent case: Claude Code, Codex or other.
}

type Verdict struct {
	Task    string `json:"task"`
	Verdict string `json:"verdict"`
	Reason  string `json:"reason"`
	Item    string `json:"item,omitempty"`
	// Until is when the recorded reason ends, Recheck when to look again at the latest.
	Until   *time.Time `json:"until,omitempty"`
	Recheck *time.Time `json:"recheck,omitempty"`
	// Launch is the proposal. Only WAIT, HOLD and a second schedule without a second case say no.
	Launch bool `json:"launch"`
	// Key changes when the facts behind the reason change.
	Key string `json:"key"`
	// EditHeld warns that the run may not get the edit right. The run checks it again.
	EditHeld string `json:"edit_held,omitempty"`
}

func (s State) key(reason string) string {
	facts := []string{reason, s.FailStop}
	facts = append(facts, s.Stops...)
	for _, t := range s.Turns {
		// The time of a turn moves with every sign of life, so it is left out.
		facts = append(facts, fmt.Sprint("turn ", t.Item, t.Case, t.Area, s.Now.Sub(t.At) >= turnLife))
	}
	for _, r := range s.Queue {
		facts = append(facts, fmt.Sprint("row ", r.Item, r.Case, r.Area, r.Lead, r.State, r.Wait, r.Tries > 1, r.Held, r.Finished))
	}
	facts = append(facts, fmt.Sprint(s.Now.Before(s.Reset), s.Percent, s.GeminiUsable, s.GeminiUnchecked))
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(facts, "\n"))))[:12]
}

func (s State) verdict(task, kind, reason, item string, until time.Time) Verdict {
	v := Verdict{Task: task, Verdict: kind, Reason: reason, Item: item, Launch: kind == Go || kind == Unknown, Key: s.key(reason), EditHeld: s.EditHeld}
	if kind == Wait {
		if !until.After(s.Now) { // Never a wait without a clear end.
			v.Verdict, v.Launch, v.Reason = Unknown, true, reason+"_no_deadline"
			return v
		}
		next := s.Now.Add(recheck)
		if until.Before(next) {
			next = until
		}
		v.Until, v.Recheck = &until, &next
	}
	return v
}

func twice(runs []Result) bool {
	n := len(runs)
	return n >= 2 && runs[n-2].Bad != "" && runs[n-1].Bad != ""
}

// failed tells whether two failures in a row stop the schedules. A turn that
// ran out counts as one. A schedule that was off was resumed by the user.
func (s State) failed(task string) bool {
	if slices.Contains(s.Paused, task) {
		return false
	}
	stop, runs := s.FailStop != "", slices.Clone(s.Runs)
	for _, t := range s.Turns {
		if s.Now.Sub(t.At) < turnLife {
			continue
		}
		runs = append(runs, Result{t.Task, t.Item})
		runs = runs[max(0, len(runs)-keptRuns):]
		own := slices.DeleteFunc(slices.Clone(runs), func(r Result) bool { return r.Task != t.Task })
		stop = stop || twice(runs) || twice(own)
	}
	return stop
}

// Claude predicts the turn command for one schedule. Second is true for every
// schedule but the first.
func (s State) Claude(task string, second bool) Verdict {
	if len(s.Stops) > 0 {
		return s.verdict(task, Hold, "stop", "", time.Time{})
	}
	if s.failed(task) {
		return s.verdict(task, Hold, "failures", "", time.Time{})
	}
	percent := s.Percent
	if !s.Now.Before(s.Reset) {
		percent = 0
	}
	most := 70.0
	if s.Now.Before(s.Open) {
		most = 90
	}
	if percent >= most {
		return s.verdict(task, Wait, "limit", "", s.Reset.Add(time.Minute))
	}
	live := s.live()
	slots := 3
	if percent >= 60 {
		slots = 1
	} else if percent >= 40 {
		slots = 2
	}
	if len(live) >= slots {
		return s.verdict(task, Wait, "slots", "", ends(live))
	}
	var ready []Row // Independent of each other and of the live turns.
	hidden := false
	given := map[int]bool{} // Cases that go to the user after two broken runs.
	busy := func(r Row) bool {
		return slices.ContainsFunc(live, func(t Turn) bool { return t.Case == r.Case || t.Area == r.Area }) ||
			slices.ContainsFunc(ready, func(o Row) bool { return o.Case == r.Case || o.Area == r.Area })
	}
	for i, r := range s.Queue {
		if r.Lead != "claude" || r.Held || busy(r) || r.State != "ready" && !(r.State == "autopilot" && r.Finished) {
			continue
		}
		gemini := r.State == "ready" && r.Wait == "gemini"
		if gemini && s.GeminiUnchecked {
			return s.verdict(task, Unknown, "gemini_unchecked", "", time.Time{})
		}
		if gemini && !s.GeminiUsable {
			hidden = true
		} else if r.Tries >= 2 {
			given[i] = true
		} else {
			ready = append(ready, r)
		}
	}
	if len(ready) > 0 {
		v := s.verdict(task, Go, "ready", ready[0].Item, time.Time{})
		if second && len(live)+len(ready) < 2 {
			v.Launch, v.Reason = false, "second_needs_two"
		}
		return v
	}
	if hidden {
		return s.verdict(task, Wait, "gemini", "", s.GeminiUntil)
	}
	if len(live) > 0 {
		return s.verdict(task, Wait, "busy", "", ends(live))
	}
	var until time.Time
	ordered := false
	for i, r := range s.Queue {
		if r.State != "autopilot" || r.Held || given[i] {
			continue
		}
		ordered = true
		if at := clock(r.Since, s.Now.Location()); !at.IsZero() && (until.IsZero() || at.Add(orderLife).Before(until)) {
			until = at.Add(orderLife)
		}
	}
	if ordered {
		return s.verdict(task, Wait, "autopilot", "", until)
	}
	return s.verdict(task, Hold, "no_candidate", "", time.Time{})
}

// Codex also chooses cases outside the list, so an empty list proves nothing.
func (s State) Codex(task string) Verdict {
	if len(s.Stops) > 0 {
		return s.verdict(task, Hold, "stop", "", time.Time{})
	}
	live := s.live()
	for _, r := range s.Queue {
		if r.Lead == "codex" && r.State == "ready" && !r.Held && !slices.ContainsFunc(live, func(t Turn) bool { return t.Case == r.Case || t.Area == r.Area }) {
			return s.verdict(task, Go, "ready", r.Item, time.Time{})
		}
	}
	return s.verdict(task, Unknown, "outside_list", "", time.Time{})
}

func (s State) live() []Turn {
	return slices.DeleteFunc(slices.Clone(s.Turns), func(t Turn) bool { return s.Now.Sub(t.At) >= turnLife })
}

// ends is when the first turn runs out if it gives no more sign of life.
func ends(turns []Turn) time.Time {
	return slices.MinFunc(turns, func(a, b Turn) int { return cmp.Compare(a.At.UnixNano(), b.At.UnixNano()) }).At.Add(turnLife)
}

func clock(s string, zone *time.Location) time.Time {
	s = strings.Replace(s, " ", "T", 1)
	for _, layout := range []string{"2006-01-02T15:04:05Z07:00", "2006-01-02T15:04Z07:00", "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, zone); err == nil {
			return t
		}
	}
	return time.Time{}
}
