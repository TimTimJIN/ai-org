// Command schedcheck compares a prediction with what scheduled runs found.
// It starts and stops nothing and calls no model.
package main

import (
	"ai-org/native/extensions/progress"
	"ai-org/native/extensions/schedcheck"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "schedcheck:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("check, health or report is needed")
	}
	switch args[0] {
	case "record":
		return record(args[1:], time.Now())
	case "daily", "pending", "posted", "markdown", "corrections", "corrected":
		return dailyCommand(args, out, time.Now())
	}
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	f.SetOutput(io.Discard)
	config := f.String("config", "", "settings of the turn command")
	log := f.String("log", "", "log of predictions")
	quiet := f.Bool("quiet", false, "print nothing, for a hook")
	claude := f.String("claude", "", "folder of conversations of Claude Code")
	codex := f.String("codex", "", "home of Codex")
	codexTask := f.String("codex-task", "", "ID of the automation of Codex to compare")
	days := f.Int("days", 7, "days of the daily totals")
	since := f.String("since", "", "start of the comparison (RFC 3339), else the first prediction")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 || *days < 1 || *days > 60 {
		return errors.New("invalid arguments")
	}
	o := options{log: *log, claude: *claude, codex: *codex, codexTask: *codexTask, days: *days, now: time.Now()}
	if (o.codex == "") != (o.codexTask == "") || o.codexTask != "" && !uuid.MatchString(o.codexTask) {
		return errors.New("-codex and the ID in -codex-task go together")
	}
	if *since != "" {
		var err error
		if o.since, err = time.Parse(time.RFC3339, *since); err != nil {
			return err
		}
	}
	c, err := schedcheck.ReadConfig(*config)
	if err != nil {
		return err
	}
	switch args[0] {
	case "check":
		r := schedcheck.Check(c, time.Now, geminiOpen)
		line, err := json.Marshal(r)
		if err != nil {
			return err
		}
		line = append(line, '\n')
		if !*quiet {
			if _, err = out.Write(line); err != nil {
				return err
			}
		}
		if *log != "" {
			return add(*log, line)
		}
		return nil
	case "health":
		_, h, err := predictions(c, o)
		if err != nil {
			return err
		}
		if err = json.NewEncoder(out).Encode(h); err == nil && !h.Working {
			err = errors.New("the check does not work")
		}
		return err
	case "report":
		return report(c, o, out)
	}
	return errors.New("check, health or report is needed")
}

var uuid = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

type options struct {
	log, claude, codex, codexTask string
	days                          int
	since, now                    time.Time
}

// quietTime is how long a conversation is silent before it counts as over.
const quietTime = 10 * time.Minute

// add writes one line at once, so lines of several conversations stay whole.
func add(path string, line []byte) error {
	h, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = h.Write(line)
	return errors.Join(err, h.Close())
}

func geminiOpen() (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "tasklist", "/fo", "csv", "/nh").Output()
	return bytes.Contains(bytes.ToLower(b), []byte(`"gemini.exe"`)), err
}

type result struct {
	unreadableIDs  map[string]bool
	UnreadableRows int                   `json:"unreadable_ledger_rows"`
	Unmatched      int                   `json:"unmatched_ledger_rows"`
	Since          *time.Time            `json:"compared_since"`
	Health         schedcheck.Health     `json:"health"`
	Compared       []schedcheck.Compared `json:"compared"`
	Daily          schedcheck.Daily      `json:"daily"`
	// SkippedLines had no usable count of tokens. They change only the totals.
	SkippedLines int `json:"skipped_token_lines"`
	SkippedLog   int `json:"skipped_run_log_lines"`
	// UnreadableDaily counts lost records of the daily totals, by task. The
	// comparison counts its own, so the length of the totals cannot change it.
	UnreadableDaily map[string]int `json:"unreadable_daily"`
}

func tasks(c schedcheck.Config) (out []string) {
	for _, s := range c.Schedules {
		out = append(out, s.Name)
	}
	return append(out, schedcheck.CodexTask)
}

func predictions(c schedcheck.Config, o options) ([]schedcheck.Record, schedcheck.Health, error) {
	var records []schedcheck.Record
	bad := 0
	if o.log != "" {
		raw, err := os.ReadFile(o.log)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, schedcheck.Health{}, err
		}
		for line := range bytes.Lines(raw) {
			if p, err := schedcheck.ReadRecord(line); err != nil {
				bad++
			} else if p.At.IsZero() || !p.At.Before(o.since) { // Without a time it is invalid, not old.
				records = append(records, p)
			}
		}
	}
	good, h := schedcheck.Examine(records, bad, tasks(c), o.now)
	return good, h, nil
}

// report keeps two periods apart: the comparison runs from the first
// prediction, or from -since, and the daily totals cover the last days.
func report(c schedcheck.Config, o options, out io.Writer) error {
	y, m, d := o.now.Date()
	daily := time.Date(y, m, d-o.days+1, 0, 0, 0, 0, time.Local)
	from, compared := daily, daily
	r := result{UnreadableDaily: map[string]int{}}
	records, health, err := predictions(c, o)
	if err != nil {
		return err
	}
	r.Health = health
	start := o.since
	if start.IsZero() && len(records) > 0 {
		start = records[0].At
	}
	if !start.IsZero() {
		r.Since, compared = &start, start
		if compared.Before(from) {
			from = compared
		}
	}
	unreadable, pending := map[string]int{}, map[string]int{}
	names := tasks(c)
	claude, codex, err := r.collect(o, from, names, func(last time.Time, task string, moving bool) {
		// The start of a run, or the last change of a file without a readable one.
		if !last.Before(compared) {
			if moving {
				pending[task]++
			} else {
				unreadable[task]++
			}
		}
		if !moving && !last.Before(daily) {
			r.UnreadableDaily[task]++
		}
	})
	if err != nil {
		return err
	}
	if o.codex != "" {
		raw, err := os.ReadFile(filepath.Join(filepath.Dir(c.Folder()), ledgerName))
		if err != nil {
			return err
		}
		var l ledgerData
		for line := range bytes.Lines(raw) {
			if err := l.add(line); err == badIdentity {
				unreadable[schedcheck.CodexTask]++
			} else if err != nil {
				return err
			}
		}
		l.window = &ledgerWindow{from: from, now: o.now, unreadable: r.unreadableIDs, missing: func(at time.Time) {
			// A ledger row may be the only remaining evidence of a lost run.
			if !at.Before(compared) {
				unreadable[schedcheck.CodexTask]++
			}
		}}
		r.Unmatched = l.settle(codex, false)
		r.UnreadableRows = l.window.unreadableRows
	}
	sessions := claude
	for _, s := range codex {
		if s.Task == schedcheck.CodexTask {
			sessions = append(sessions, s)
		}
	}
	e := schedcheck.Evidence{Tasks: names, Records: records, Health: health, Unreadable: unreadable, Pending: pending, Since: start, Now: o.now}
	var recent []schedcheck.Session
	for _, s := range sessions {
		e.Runs = append(e.Runs, s.Actual)
		if !s.At.Before(daily) {
			recent = append(recent, s)
		}
	}
	logged, bad, err := runLog(filepath.Join(c.Folder(), "runlog.jsonl"))
	if err != nil {
		return err
	}
	r.SkippedLog = bad
	r.Compared = schedcheck.Compare(e)
	r.Daily = schedcheck.Summarize(recent, logged, time.Local)
	enc := json.NewEncoder(out)
	enc.SetIndent("", " ")
	return enc.Encode(r)
}

// collect reads the conversations. Those of Codex include every conversation,
// so that a start in the ledger is not given to the wrong one.
func (r *result) collect(o options, from time.Time, names []string, unreadable func(time.Time, string, bool)) (claude, codex []schedcheck.Session, err error) {
	walk := func(root string, use func(string, fs.FileInfo)) error {
		return filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.IsDir() || !strings.HasSuffix(path, ".jsonl") && !packed(path) {
				return nil
			}
			// The folder entry may be late while a tool keeps the file open.
			info, err := os.Stat(path)
			if err != nil {
				return err
			}
			if !newest(path, info, from, o.now).Before(from) {
				use(path, info)
			}
			return nil
		})
	}
	// Without a readable run, any time in the file may be the one of a run.
	lost := func(info fs.FileInfo, at time.Time, tasks ...string) {
		for _, t := range tasks { // Its next line may still be being written.
			unreadable(at, t, o.now.Sub(info.ModTime()) < quietTime)
		}
	}
	if o.claude != "" {
		if err = walk(o.claude, func(path string, info fs.FileInfo) {
			var s schedcheck.Session
			var ok bool
			skipped, err := session(path, progress.ReadClaude, &s, func(h io.Reader) (err error) {
				s.Actual, ok, err = schedcheck.ClaudeRun(h, names[0])
				return
			})
			if err != nil {
				lost(info, newest(path, info, o.now, o.now), names[:len(names)-1]...) // It may be a run of any schedule.
			} else if ok && !s.At.Before(from) && slices.Contains(names[:len(names)-1], s.Task) {
				r.SkippedLines += skipped
				s.Running = o.now.Sub(info.ModTime()) < quietTime
				claude = append(claude, s)
			}
		}); err != nil {
			return
		}
	}
	if o.codex == "" {
		return
	}
	r.unreadableIDs = map[string]bool{}
	for _, folder := range []string{"sessions", "archived_sessions"} {
		root := filepath.Join(o.codex, folder)
		if _, e := os.Stat(root); errors.Is(e, fs.ErrNotExist) && folder != "sessions" {
			continue
		}
		if err = walk(root, func(path string, info fs.FileInfo) {
			var s schedcheck.Session
			by, doubt := "", time.Time{}
			skipped, err := session(path, progress.ReadCodex, &s, func(h io.Reader) (err error) {
				s.Actual, by, doubt, err = schedcheck.CodexRun(h)
				return
			})
			if err != nil || by == "?" {
				for _, key := range []string{s.Session, fileSession(path)} {
					if key != "" {
						r.unreadableIDs[key] = true
					}
				}
			}
			if err != nil {
				lost(info, newest(path, info, o.now, o.now), schedcheck.CodexTask)
				return
			}
			if by == "?" {
				lost(info, doubt, schedcheck.CodexTask)
			}
			s.Task, s.Running = "", o.now.Sub(info.ModTime()) < quietTime
			if by == o.codexTask && !s.At.Before(from) {
				r.SkippedLines += skipped
				s.Task = schedcheck.CodexTask
			}
			codex = append(codex, s)
		}); err != nil {
			return
		}
	}
	return
}

// packed tells whether a file is a conversation that Codex has compressed. It
// does so after some days. Nothing here can read one, so it counts as unreadable.
func packed(path string) bool { return strings.HasSuffix(path, ".jsonl.zst") }

// stamp finds a time also in a broken line, under every form of the key that the
// decoder accepts: letters of another case, or written as an escape.
var stamp = regexp.MustCompile(`"` + forms("timestamp") + `"\s*:\s*("(?:[^"\\]|\\.)*")`)

func forms(key string) (out string) {
	for _, r := range key {
		same := []string{}
		for o := unicode.SimpleFold(r); ; o = unicode.SimpleFold(o) {
			same = append(same, fmt.Sprintf(`%c|\\u(?i:%04x)`, o, o))
			if o == r {
				break
			}
		}
		out += "(?:" + strings.Join(same, "|") + ")"
	}
	return
}

// newest is the last time that a file shows, by its change or by a line in it. A
// copy or a wrong clock can make the change older than the lines. It reads the
// lines only if the change is before enough. A file that cannot be read may hold
// anything up to now.
func newest(path string, info fs.FileInfo, enough, now time.Time) time.Time {
	last := info.ModTime()
	if !last.Before(enough) || packed(path) {
		return last
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return now
	}
	return newestStamp(raw, last)
}

func newestStamp(raw []byte, last time.Time) time.Time {
	// A broken value may reach into the next key, so the search goes on right
	// after the start of each key and not after its value.
	for {
		m := stamp.FindSubmatchIndex(raw)
		if m == nil {
			break
		}
		var text string
		err := json.Unmarshal(raw[m[2]:m[3]], &text)
		raw = raw[m[0]+1:]
		if err != nil {
			continue
		}
		if at, err := time.Parse(time.RFC3339, text); err == nil && at.After(last) {
			last = at
		}
	}
	return last
}

func session(path string, read func(io.Reader) ([]progress.Call, int, error), s *schedcheck.Session, first func(io.Reader) error) (skipped int, err error) {
	if packed(path) {
		return 0, errors.New("compressed")
	}
	h, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer h.Close()
	return readSession(h, read, s, first)
}

func readSession(h io.ReadSeeker, read func(io.Reader) ([]progress.Call, int, error), s *schedcheck.Session, first func(io.Reader) error) (skipped int, err error) {
	if err = first(h); err != nil {
		return 0, err
	}
	if _, err = h.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	calls, skipped, err := read(bufio.NewReader(h))
	if err != nil {
		return 0, err
	}
	s.End = s.At
	for _, c := range calls {
		s.Tokens.Add(schedcheck.Tokens{CacheRead: c.CacheRead, CacheWrite: c.CacheWrite, Input: c.Input, Output: c.Output})
		if c.At.After(s.End) {
			s.End = c.At
		}
	}
	return
}

func runLog(path string) (out []schedcheck.Logged, bad int, err error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	return parseLog(raw)
}

func parseLog(raw []byte) (out []schedcheck.Logged, bad int, err error) {
	for line := range bytes.Lines(raw) {
		var l struct{ Start, Item, Summary string }
		if json.Unmarshal(line, &l) != nil {
			bad++
			continue
		}
		at, e := time.ParseInLocation("2006-01-02 15:04", l.Start, time.Local)
		if e != nil {
			bad++
			continue
		}
		out = append(out, schedcheck.Logged{Item: l.Item, Summary: l.Summary, Start: at})
	}
	return
}
