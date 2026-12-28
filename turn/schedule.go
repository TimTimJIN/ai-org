package turn

import (
	"encoding/json"
	"slices"
	"strings"
)

// A Schedule opens conversations. Several of them share one board.
// The first one in the configuration stands for older records without a name.
type Schedule struct {
	Name string `json:"name"`
	Cron string `json:"cron"`
}

func (c Config) schedule(name string) int {
	return slices.IndexFunc(c.Schedules, func(s Schedule) bool { return s.Name == name })
}

// task is the schedule a turn belongs to.
func (b *board) task(turn row) string {
	if s := turn.str("task"); s != "" {
		return s
	}
	return b.Schedules[0].Name
}

// cron asks to put the schedules that match back to their usual times.
func (b *board) cron(rests map[string]row, match func(row) bool) string {
	var out strings.Builder
	for _, s := range b.Schedules {
		if r, ok := rests[s.Name]; ok && match(r) {
			out.WriteString("CRON " + s.Name + " " + s.Cron + "\n")
		}
	}
	return out.String()
}

func always(row) bool { return true }

// rests reads which schedules sleep. The older form is one record for the first schedule.
func (b *board) rests() (map[string]row, error) {
	all := row{}
	if err := b.load(b.path("rest.json"), &all); err != nil {
		return nil, err
	}
	if all == nil {
		return nil, invalid
	}
	if _, old := all["kind"]; old {
		return map[string]row{b.Schedules[0].Name: all}, nil
	}
	rests := map[string]row{}
	for name, v := range all {
		r, ok := v.(map[string]any)
		if !ok {
			return nil, invalid
		}
		rests[name] = r
	}
	return rests, nil
}

type result struct {
	Task string `json:"task"`
	Bad  string `json:"bad"`
}

// failures holds the last results, why the schedules stopped, and which of them are off.
// Left are those still off when another schedule was resumed. Why is the kind of
// each schedule's last PAUSE, the second word of the output.
type failures struct {
	Runs   []result          `json:"runs"`
	Stop   string            `json:"stop"`
	Paused []string          `json:"paused"`
	Left   []string          `json:"left"`
	Why    map[string]string `json:"why"`
}

func (b *board) fails() (failures, error) {
	f := failures{Runs: []result{}, Paused: []string{}, Left: []string{}, Why: map[string]string{}}
	var raw json.RawMessage
	if err := b.load(b.path("fails.json"), &raw); err != nil || len(raw) == 0 {
		return f, err
	}
	if raw[0] == '[' {
		var old []string
		if err := decode(raw, &old); err != nil {
			return f, err
		}
		for _, bad := range old {
			f.Runs = append(f.Runs, result{b.Schedules[0].Name, bad})
		}
		return f, nil
	}
	f = failures{}
	if err := decode(raw, &f); err != nil {
		return f, err
	}
	if f.Runs == nil || f.Paused == nil {
		return f, invalid
	}
	if f.Left == nil {
		f.Left = []string{}
	}
	if f.Why == nil {
		f.Why = map[string]string{}
	}
	return f, nil
}

// ran adds a result; bad is empty for a success. Two failures in a row, in one
// schedule or in all, stop every schedule. A later success does not cancel that.
func (f *failures) ran(task, bad string) {
	f.Runs = append(f.Runs, result{task, bad})
	f.Runs = f.Runs[max(0, len(f.Runs)-20):]
	var own []result
	for _, r := range f.Runs {
		if r.Task == task {
			own = append(own, r)
		}
	}
	for _, runs := range [][]result{f.Runs, own} {
		n := len(runs)
		if f.Stop == "" && n >= 2 && runs[n-2].Bad != "" && runs[n-1].Bad != "" {
			f.Stop = runs[n-2].Bad + " / " + runs[n-1].Bad
		}
	}
}

// commit saves the changes together with those that waited for this command to succeed.
func (b *board) commit(changes ...change) error {
	err := b.save("", nil, append(b.waiting, changes...)...)
	if err == nil {
		b.waiting = nil
	}
	return err
}

// without returns the names other than the one, sorted and without repeats.
func without(names []string, name string) []string {
	kept := []string{}
	for _, n := range names {
		if n != name {
			kept = append(kept, n)
		}
	}
	slices.Sort(kept)
	return slices.Compact(kept)
}

// start gives the session a case. A schedule that was off and runs again was resumed by the user:
// that clears the stop. One that comes back after another was resumed keeps a stop set since then,
// and the user is told of it.
func (b *board) start(session, task string) (string, error) {
	fails, err := b.fails()
	if err != nil {
		return "", err
	}
	rests, err := b.rests()
	if err != nil {
		return "", err
	}
	back, late := false, false
	if slices.Contains(fails.Paused, task) {
		back = true
		fails = failures{Runs: []result{}, Paused: []string{}, Left: without(slices.Concat(fails.Paused, fails.Left), task), Why: map[string]string{}}
		b.waiting = []change{{b.path("fails.json"), fails}}
	} else if slices.Contains(fails.Left, task) {
		late = true
		fails.Left = without(fails.Left, task)
		b.waiting = []change{{b.path("fails.json"), fails}}
	}
	out, err := b.begin(session, task, fails.Stop, rests)
	if err == nil && strings.HasPrefix(out, "PAUSE") {
		// Told only when a schedule that is off (it sent the notice first) stopped for the same kind of reason.
		why := strings.Split(out, " ")[1]
		told := slices.ContainsFunc(fails.Paused, func(t string) bool { return fails.Why[t] == why })
		fails.Why[task] = why
		if told && !late {
			out = strings.Replace(out, "PAUSE", "PAUSE 連絡済み", 1)
		}
		b.waiting = []change{{b.path("fails.json"), fails}}
		if !back && !late && b.commit() != nil {
			b.waiting = nil // Without the reason the user is told once more; the PAUSE must not be lost.
		}
	}
	if err == nil && len(b.waiting) > 0 {
		err = b.commit()
	}
	if err != nil {
		return "", err
	}
	if r, ok := rests[task]; ok && !strings.HasPrefix(out, "REST") {
		out = b.cron(map[string]row{task: r}, always) + out
	}
	return out, nil
}
