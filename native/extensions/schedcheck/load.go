package schedcheck

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Config is the settings of the turn command, with the same rules.
type Config struct {
	Data      string `json:"data"`
	Local     string `json:"local"`
	RootCase  string `json:"root_case"`
	ChildCase string `json:"child_case"`
	CodexHold string `json:"codex_hold"`
	Thread    string `json:"thread"`
	Schedules []struct {
		Name string `json:"name"`
		Cron string `json:"cron"`
	} `json:"schedules"`
}

var (
	caseID     = regexp.MustCompile(`^case-[0-9a-f]{32}$`)
	uuid       = regexp.MustCompile(`(?i)^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)
	taskName   = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	cronText   = regexp.MustCompile(`^[0-9*/,-]+( [0-9*/,-]+){4}$`)
	errRecord  = errors.New("invalid record")
	errMoving  = errors.New("the records keep changing")
	boardFiles = []string{"queue.json", "turn.json", "usage.json", "fails.json", "rest.json", "gemini.skip"}
	// The turn command knows these keys only in this form. In another case one
	// means nothing to it, but the decoder here would take it.
	configKeys = []string{"data", "local", "root_case", "child_case", "codex_hold", "thread", "schedules", "name", "cron"}
	boardKeys  = []string{"item", "case", "area", "lead", "next", "since", "state", "tries", "wait", "at", "session", "task", "start",
		"percent", "reset", "open", "runs", "stop", "paused", "left", "why", "bad", "kind", "until", "event", "agent"}
)

func ReadConfig(path string) (c Config, err error) {
	raw, err := os.ReadFile(path)
	if err == nil {
		err = plain(raw, configKeys)
	}
	if err == nil {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		err = d.Decode(&c)
	}
	if err == nil && (!filepath.IsAbs(c.Data) || !filepath.IsAbs(c.Local) || strings.ContainsRune(c.Data+c.Local, 0) || !caseID.MatchString(c.RootCase) || !caseID.MatchString(c.ChildCase) || !uuid.MatchString(c.CodexHold) || !uuid.MatchString(c.Thread) || len(c.Schedules) == 0) {
		err = errRecord
	}
	names := map[string]bool{CodexTask: true}
	for _, s := range c.Schedules {
		if err == nil && (names[s.Name] || !taskName.MatchString(s.Name) || !cronText.MatchString(s.Cron)) {
			err = errRecord
		}
		names[s.Name] = true
	}
	return
}

func (c Config) Folder() string {
	return filepath.Join(c.Data, "cases", c.RootCase, "outputs", "run")
}

// present is true unless the file is surely absent, like in the turn command.
func present(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

func (c Config) held(id string) bool {
	return present(filepath.Join(c.Data, "autopilot", "holds", id+".json")) || present(filepath.Join(c.Data, "cases", id, "relay", "STOP"))
}

func (c Config) stamp() (out [6][2]int64) {
	for i, name := range boardFiles {
		if info, err := os.Stat(filepath.Join(c.Folder(), name)); err == nil {
			out[i] = [2]int64{info.ModTime().UnixNano(), info.Size()}
		}
	}
	return
}

// Load reads the board without its lock and without writing. It reads again if
// a file changed meanwhile. GeminiOpen is asked only if a case waits for the app.
func (c Config) Load(now func() time.Time, geminiOpen func() (bool, error)) (State, error) {
	err := errMoving
	for i := range 4 {
		if i > 0 {
			time.Sleep(100 * time.Millisecond)
		}
		before := c.stamp()
		s, e := c.load(now(), geminiOpen)
		if c.stamp() == before {
			if err = e; e == nil {
				return s, nil
			}
		}
	}
	return State{}, err
}

// plain accepts only JSON that means the same here and to the turn command: no
// null, no key twice, and no known key in another case.
func plain(raw []byte, keys []string) error {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return errRecord
	}
	if null, err := inspect(raw, keys...); err != nil || null {
		return errRecord
	}
	return nil
}

func read(path string, into any, needed bool) error {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) && !needed && !present(path) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = plain(raw, boardKeys); err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

// unix refuses a time that no clock shows, because it does not fit the type.
func unix(at float64) (time.Time, error) {
	if math.Abs(at) > 1e11 {
		return time.Time{}, errRecord
	}
	return time.UnixMicro(int64(at * 1e6)), nil
}

func (c Config) load(now time.Time, geminiOpen func() (bool, error)) (State, error) {
	s := State{Now: now, GeminiUsable: true}
	for _, p := range []struct{ name, path string }{
		{"lead", filepath.Join(c.Local, "claude-lead", "STOP")},
		{"codex_hold", filepath.Join(c.Local, "codex-watch", c.CodexHold+".hold")},
		{"all", filepath.Join(c.Data, "autopilot", "STOP")},
		{"parent_hold", filepath.Join(c.Data, "autopilot", "holds", c.RootCase+".json")},
		{"parent_relay", filepath.Join(c.Data, "cases", c.RootCase, "relay", "STOP")},
	} {
		if present(p.path) {
			s.Stops = append(s.Stops, p.name)
		}
	}
	dir := c.Folder()
	var queue []struct {
		Item, Case, State, Since, Wait, Next string
		Area, Lead                           *string
		Tries                                int64
	}
	// Without the list nothing can be told, although the turn command takes it as empty.
	if err := read(filepath.Join(dir, "queue.json"), &queue, true); err != nil {
		return s, err
	}
	gemini := false
	for _, q := range queue {
		if q.Item == "" || q.State == "" || !caseID.MatchString(q.Case) || q.Tries < 0 || q.Tries == math.MaxInt64 {
			return s, errRecord
		}
		r := Row{Item: q.Item, Case: q.Case, Area: q.Item, Lead: "claude", State: q.State, Since: q.Since, Wait: q.Wait, Tries: q.Tries, Held: c.held(q.Case)}
		if q.Area != nil {
			r.Area = *q.Area
		}
		if q.Lead != nil {
			r.Lead = *q.Lead
		}
		if r.State == "autopilot" {
			var err error
			if r.Finished, err = c.finished(r, now); err != nil {
				return s, err
			}
		}
		gemini = gemini || r.State == "ready" && r.Wait == "gemini"
		s.Queue = append(s.Queue, r)
	}
	var turns []struct {
		At                                     float64
		Session, Item, Case, Task, Start, Area string
	}
	if err := read(filepath.Join(dir, "turn.json"), &turns, false); err != nil {
		return s, err
	}
	for _, t := range turns {
		if t.Session == "" || t.Item == "" || !caseID.MatchString(t.Case) || t.At <= 0 {
			return s, errRecord
		}
		at, err := unix(t.At)
		if err != nil {
			return s, err
		}
		// Unlike in the list, an area that is not there is none.
		o := Turn{Item: t.Item, Case: t.Case, Area: t.Area, Task: t.Task, At: at}
		if o.Task == "" {
			o.Task = c.Schedules[0].Name
		}
		s.Turns = append(s.Turns, o)
	}
	// Like in the turn command, a missing number is zero.
	var u map[string]float64
	if err := read(filepath.Join(dir, "usage.json"), &u, false); err != nil {
		return s, err
	}
	var err1, err2 error
	s.Percent = u["percent"]
	s.Reset, err1 = unix(u["reset"])
	s.Open, err2 = unix(u["open"])
	if err := errors.Join(err1, err2, c.rests()); err != nil {
		return s, err
	}
	var f struct {
		Runs         []struct{ Task, Bad *string }
		Stop         *string
		Paused, Left []string
		Why          map[string]string
	}
	fails := filepath.Join(dir, "fails.json")
	if err := read(fails, &f, false); err != nil {
		return s, err
	}
	if present(fails) && (f.Runs == nil || f.Paused == nil || f.Stop == nil) {
		return s, errRecord
	}
	for _, r := range f.Runs {
		if r.Task == nil || r.Bad == nil {
			return s, errRecord
		}
		s.Runs = append(s.Runs, Result{*r.Task, *r.Bad})
	}
	s.Paused = f.Paused
	if f.Stop != nil {
		s.FailStop = *f.Stop
	}
	if gemini {
		s.GeminiUsable = false
		info, err := os.Lstat(filepath.Join(dir, "gemini.skip"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			s.GeminiUnchecked = true
		} else if err == nil && now.Sub(info.ModTime()) >= 0 && now.Sub(info.ModTime()) < 25*time.Minute {
			s.GeminiUntil = info.ModTime().Add(25 * time.Minute)
		} else if open, err := geminiOpen(); err != nil {
			s.GeminiUnchecked = true
		} else {
			s.GeminiUsable = open
		}
	}
	return s, c.owner(&s)
}

// rests fails where the turn command would. What it holds changes no verdict.
func (c Config) rests() error {
	var all map[string]any
	if err := read(filepath.Join(c.Folder(), "rest.json"), &all, false); err != nil || all["kind"] != nil {
		return err // The older form is one record.
	}
	for _, v := range all {
		if _, ok := v.(map[string]any); !ok {
			return errRecord
		}
	}
	return nil
}

func (c Config) owner(s *State) error {
	var o struct{ Agent string }
	path := filepath.Join(c.Data, "cases", c.RootCase, ".editing", "owner.json")
	if err := read(path, &o, false); err != nil {
		return err
	}
	if o.Agent == "" && present(path) {
		return errRecord
	}
	if o.Agent != "" {
		s.EditHeld = "other"
		for _, name := range []string{"Claude Code", "Codex"} {
			if strings.HasPrefix(o.Agent, name) {
				s.EditHeld = name
			}
		}
	}
	return nil
}

// finished takes a line that is no JSON as no end, like the turn command, but a
// line that both may read in another way proves neither.
func (c Config) finished(r Row, now time.Time) (bool, error) {
	if at := clock(r.Since, now.Location()); !at.IsZero() && now.Sub(at) > orderLife {
		return true, nil
	}
	raw, err := os.ReadFile(filepath.Join(c.Data, "cases", r.Case, "autopilot.jsonl"))
	if err != nil {
		return false, nil
	}
	raw = bytes.TrimRight(raw, "\r\n")
	raw = raw[bytes.LastIndexByte(raw, '\n')+1:]
	var last struct{ Event, At string }
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return false, nil
	}
	if _, err := inspect(raw, boardKeys...); err != nil {
		return false, err
	}
	if json.Unmarshal(raw, &last) != nil {
		return false, nil
	}
	return last.Event == "end" && last.At != "" && last.At >= r.Since, nil
}

// Record is one line of the log of predictions. It holds no text of a case.
type Record struct {
	At       time.Time `json:"at"`
	Millis   int64     `json:"ms"`
	Error    string    `json:"error,omitempty"`
	Verdicts []Verdict `json:"verdicts"`
}

// ReadRecord reads one line of the log. A field that is missing or null would
// look like a value, for example like a launch that was not proposed, so such a
// record keeps only its time and is not sound.
func ReadRecord(line []byte) (r Record, err error) {
	if err = decode(line, &r); err != nil {
		return
	}
	type fields = map[string]json.RawMessage
	var top fields
	var verdicts []fields
	if err = json.Unmarshal(line, &top); err != nil {
		return
	}
	has := func(in fields, names ...string) bool {
		return !slices.ContainsFunc(names, func(n string) bool { return len(in[n]) == 0 || string(in[n]) == "null" })
	}
	null, _ := inspect(line)
	whole := !null && has(top, "at", "ms", "verdicts") && json.Unmarshal(top["verdicts"], &verdicts) == nil
	for _, v := range verdicts {
		whole = whole && has(v, "task", "verdict", "reason", "launch", "key")
	}
	if !whole {
		r.Verdicts = nil
	}
	return
}

// done is when the prediction was complete. Before that, nothing could use it.
func (r Record) done() time.Time { return r.At.Add(time.Duration(r.Millis) * time.Millisecond) }

const CodexTask = "codex"

// Check always gives a verdict for every schedule. A failure of the check
// itself is UNKNOWN, never a wait.
func Check(c Config, now func() time.Time, geminiOpen func() (bool, error)) (r Record) {
	start := now()
	r.At = start
	defer func() {
		if p := recover(); p != nil {
			r.Error, r.Verdicts = "panic", c.unknown()
		}
		r.Millis = int64((now().Sub(start) + time.Millisecond - 1) / time.Millisecond) // Rounded up: never before the end.
	}()
	s, err := c.Load(now, geminiOpen)
	if err != nil {
		r.Error, r.Verdicts = "unreadable", c.unknown()
		if errors.Is(err, errMoving) {
			r.Error = "changing"
		}
		return
	}
	for i, task := range c.Schedules {
		r.Verdicts = append(r.Verdicts, s.Claude(task.Name, i > 0))
	}
	r.Verdicts = append(r.Verdicts, s.Codex(CodexTask))
	return
}

func (c Config) unknown() (out []Verdict) {
	names := []string{}
	for _, s := range c.Schedules {
		names = append(names, s.Name)
	}
	for _, name := range slices.Concat(names, []string{CodexTask}) {
		out = append(out, Verdict{Task: name, Verdict: Unknown, Reason: "check_failed", Launch: true})
	}
	return
}
