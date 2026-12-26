// Package autopilot predicts a tick without activating the scheduler or changing case data.
package autopilot

import (
	"ai-org/native/internal/policy"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"slices"
	"sort"
	"time"
	"unicode/utf8"
)

type window struct {
	Start string `json:"start"`
	End   string `json:"end"`
	Mode  string `json:"mode"`
}
type limits struct {
	Windows []window `json:"windows"`
	Runs    int      `json:"max_runs_per_day"`
	Minutes int      `json:"max_minutes_per_day"`
	PerCase int      `json:"max_runs_per_case_per_day"`
	Run     int      `json:"run_minutes"`
	Turn    int      `json:"turn_minutes"`
	Reviews int      `json:"max_reviews"`
	// Parallel is how many cases may run at once.
	Parallel int `json:"max_parallel"`
}
type entry struct {
	Case    string  `json:"case"`
	Project string  `json:"project"`
	Task    *string `json:"task"`
	Mode    string  `json:"mode"`
	Rounds  int     `json:"rounds"`
	Enabled bool    `json:"enabled"`
}
type record struct {
	Event, Case, Day string
	Run              string `json:"run_id"`
	Minutes          *int
}
type Decision struct {
	Action  string   `json:"action"`
	Why     string   `json:"why,omitempty"`
	Case    string   `json:"case,omitempty"`
	Mode    string   `json:"mode,omitempty"`
	Minutes int      `json:"minutes,omitempty"`
	Skipped []string `json:"skipped,omitempty"`
	Until   string   `json:"until,omitempty"` // Only with why usage.
}

var invalid = errors.New("autopilot: invalid schedule, limits or history")
var caseID = regexp.MustCompile("^case-[0-9a-f]{32}$")

func validMode(s string) bool { return s == "unattended" || s == "watch" }
func decode(b []byte, x any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if !utf8.Valid(b) || dec.Decode(x) != nil || dec.Decode(new(any)) != io.EOF {
		return invalid
	}
	return nil
}
func parseLimits(b []byte) (limits, error) {
	l := limits{[]window{{"23:00", "07:00", "unattended"}}, 6, 360, 3, 60, 30, 3, 1}
	if len(b) > 0 {
		var obj map[string]json.RawMessage
		if !configObject(b) || json.Unmarshal(b, &obj) != nil || obj == nil {
			return l, invalid
		}
		for _, raw := range obj {
			if string(raw) == "null" {
				return l, invalid
			}
		}
		// Unmarshal must not reuse a default window for a partially specified item.
		if raw, ok := obj["windows"]; ok {
			var windows []json.RawMessage
			if json.Unmarshal(raw, &windows) != nil || len(windows) > 12 {
				return l, invalid
			}
			for _, w := range windows {
				if !configObject(w) {
					return l, invalid
				}
			}
			l.Windows = nil
		}
		if decode(b, &l) != nil {
			return l, invalid
		}
	}
	if l.Windows == nil || len(l.Windows) > 12 || l.Parallel < 1 || l.Parallel > len(slots) || l.Runs < 0 || l.Runs > 48*l.Parallel || l.PerCase < 0 || l.PerCase > 48 || l.Minutes < 0 || l.Minutes > 1440*l.Parallel || l.Run < 5 || l.Run > 240 || l.Turn < 5 || l.Turn > 120 || l.Reviews < 1 || l.Reviews > 10 {
		return l, invalid
	}
	for _, w := range l.Windows {
		if !validMode(w.Mode) || w.Start == w.End {
			return l, invalid
		}
		for _, v := range []string{w.Start, w.End} {
			if _, err := time.Parse("15:04", v); err != nil || len(v) != 5 {
				return l, invalid
			}
		}
	}
	return l, nil
}
func (l limits) mode(at time.Time) string {
	v := at.Format("15:04")
	for _, w := range l.Windows {
		if w.Start < w.End && w.Start <= v && v < w.End || w.Start > w.End && (v >= w.Start || v < w.End) {
			return w.Mode
		}
	}
	return ""
}

func schedule(b []byte) ([]entry, error) {
	var data struct{ Entries []json.RawMessage }
	if !configObject(b) || decode(b, &data) != nil || data.Entries == nil {
		return nil, invalid
	}
	var all []entry
	seen := map[string]bool{}
	for _, row := range data.Entries {
		e := entry{Enabled: true, Mode: "auto", Rounds: 1}
		var obj map[string]json.RawMessage
		if !configObject(row) || json.Unmarshal(row, &obj) != nil {
			return nil, invalid
		}
		for k, v := range obj {
			if k != "task" && string(v) == "null" {
				return nil, invalid
			}
		}
		if decode(row, &e) != nil || !caseID.MatchString(e.Case) || seen[e.Case] || e.Project == "" || e.Rounds < 1 || e.Rounds > 5 || e.Mode != "auto" && !validMode(e.Mode) || e.Task != nil && (*e.Task == "" || utf8.RuneCountInString(*e.Task) > 4000) {
			return nil, invalid
		}
		all = append(all, e)
		seen[e.Case] = true
	}
	return all, nil
}

func usage(b []byte, day string, l limits) (runs, minutes int, per map[string]int, err error) {
	per = map[string]int{}
	starts := map[string]string{}
	ended := map[string]bool{}
	for _, line := range bytes.Split(b, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var row record
		if !uniqueObject(line) || json.Unmarshal(line, &row) != nil || row.Day != day || !caseID.MatchString(row.Case) {
			return 0, 0, nil, invalid
		}
		if row.Event == "release_hold" {
			continue
		}
		if row.Run == "" {
			return 0, 0, nil, invalid
		}
		switch row.Event {
		case "start":
			if starts[row.Run] != "" {
				return 0, 0, nil, invalid
			}
			starts[row.Run] = row.Case
			runs++
			per[row.Case]++
			minutes += l.Run
		case "end":
			if starts[row.Run] != row.Case || ended[row.Run] || row.Minutes == nil || *row.Minutes < 0 || *row.Minutes > 1440 {
				return 0, 0, nil, invalid
			}
			ended[row.Run] = true
			minutes += *row.Minutes - l.Run
		default:
			return 0, 0, nil, invalid
		}
	}
	return
}

// Files are read relative to an already selected scheduler root. No secret files are opened.
func read(root *os.Root, name string, fallback string) ([]byte, error) {
	f, e := root.Open(name)
	if errors.Is(e, os.ErrNotExist) {
		return []byte(fallback), nil
	}
	if e != nil {
		return nil, invalid
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() {
		return nil, invalid
	}
	b, e := io.ReadAll(io.LimitReader(f, 8<<20+1))
	if e != nil || len(b) > 8<<20 || len(b) == 0 && fallback != "" {
		return nil, invalid
	}
	return b, nil
}
func present(root *os.Root, name string) bool {
	_, e := root.Lstat(name)
	return !errors.Is(e, os.ErrNotExist)
}

var ErrBlocked = errors.New("autopilot: candidate blocked")

func held(root *os.Root, id string) bool {
	info, err := root.Lstat("holds")
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	return err != nil || !info.IsDir() || present(root, "holds/"+id+".json")
}

// Controls is a read-only observation. Lock presence never authorizes cleanup.
type Controls struct {
	Stopped    bool `json:"stopped"`
	Held       bool `json:"held"`
	Locked     bool `json:"locked"`
	Continuous bool `json:"continuous_lock"`
}

func ObserveControls(root *os.Root, id string) (Controls, error) {
	if root == nil || !caseID.MatchString(id) {
		return Controls{}, invalid
	}
	return Controls{present(root, "STOP"), held(root, id), len(taken(root)) != 0, present(root, "continuous-"+id+".lock")}, nil
}

// Blocked repeats the scheduler checks after the potentially slow Git check.
func Blocked(root *os.Root, id string) bool {
	c, e := ObserveControls(root, id)
	return e != nil || c.Stopped || c.Held || c.Locked || c.Continuous
}

// Confirm refuses a missing or failed recheck without exposing its details.
func Confirm(d Decision, recheck func() error) Decision {
	if d.Action != "would_run" {
		return d
	}
	why := "blocked"
	if recheck != nil {
		err := recheck()
		if err == nil {
			return d
		}
		if !errors.Is(err, ErrBlocked) {
			why = "git_changed"
		}
	}
	return Decision{Action: "none", Why: why, Case: d.Case, Skipped: d.Skipped}
}

func Preview(root *os.Root, at time.Time, eligible func(string, string) bool) (Decision, error) {
	return preview(root, at, eligible, nil)
}

// PreviewBound binds a prediction to the exact inputs used before probing Git.
// The caller keeps root open and checks stops again after revalidation.
func PreviewBound(root *os.Root, at time.Time, eligible func(string, string) bool) (Decision, func(time.Time) error, error) {
	var verify func(time.Time) error
	d, err := preview(root, at, eligible, &verify)
	return d, verify, err
}

func preview(root *os.Root, at time.Time, eligible func(string, string) bool, verify *func(time.Time) error) (Decision, error) {
	d := Decision{Action: "none"}
	if present(root, "STOP") {
		d.Why = "stop"
		return d, nil
	}
	others := taken(root)
	b, e := read(root, "limits.json", "{}")
	var l limits
	if e == nil {
		l, e = parseLimits(b)
	}
	if len(others) != 0 && (e != nil || len(others) >= l.Parallel || slices.ContainsFunc(others, func(s slot) bool { return s.Case == "" })) {
		d.Why = "lock"
		return d, nil
	}
	if e != nil {
		return d, e
	}
	limitsData := b
	b, e = read(root, "schedule.json", `{"entries":[]}`)
	if e != nil {
		return d, e
	}
	entries, e := schedule(b)
	if e != nil {
		return d, e
	}
	scheduleData := b
	mode := l.mode(at)
	if mode == "" {
		d.Why = "outside"
		return d, nil
	}
	day := at.Format("2006-01-02")
	b, e = read(root, "runs/"+day+".jsonl", "")
	if e != nil {
		return d, e
	}
	runs, minutes, per, e := usage(b, day, l)
	if e != nil {
		return d, e
	}
	if runs >= l.Runs || minutes >= l.Minutes {
		d.Why = "limit"
		return d, nil
	}
	sort.SliceStable(entries, func(i, j int) bool { return per[entries[i].Case] < per[entries[j].Case] })
	for _, item := range entries {
		// The project probe can take time. Re-read stop, hold and occupancy
		// before returning a candidate. Confirm still performs its own check.
		due := mode != "" && per[item.Case] < l.PerCase
		blocked := func() bool {
			c, e := ObserveControls(root, item.Case)
			return e != nil || c.Stopped || c.Held || c.Continuous || occupied(taken(root), item.Case, item.Project, l.Parallel)
		}
		ready := item.Enabled && due && eligible != nil && !blocked() && eligible(item.Case, item.Project)
		if !policy.CanRun(item.Enabled, due, ready, blocked()) {
			d.Skipped = append(d.Skipped, item.Case)
			continue
		}
		if item.Mode != "auto" {
			mode = item.Mode
		}
		d.Action = "would_run"
		d.Case = item.Case
		d.Mode = mode
		d.Minutes = min(l.Run, l.Minutes-minutes)
		if verify != nil {
			*verify = func(now time.Time) error {
				if now.Format("2006-01-02") != day || l.mode(now) != l.mode(at) {
					return ErrBlocked
				}
				for _, input := range []struct {
					name, fallback string
					data           []byte
				}{
					{"limits.json", "{}", limitsData},
					{"schedule.json", `{"entries":[]}`, scheduleData},
					{"runs/" + day + ".jsonl", "", b},
				} {
					current, err := read(root, input.name, input.fallback)
					if err != nil || !bytes.Equal(current, input.data) {
						return ErrBlocked
					}
				}
				return nil
			}
		}
		return d, nil
	}
	d.Why = "no_candidate"
	return d, nil
}
