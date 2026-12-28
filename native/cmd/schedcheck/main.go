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
	"strings"
	"time"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "schedcheck:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("check or report is needed")
	}
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	f.SetOutput(io.Discard)
	config := f.String("config", "", "settings of the turn command")
	log := f.String("log", "", "log of predictions")
	quiet := f.Bool("quiet", false, "print nothing, for a hook")
	claude := f.String("claude", "", "folder of conversations of Claude Code")
	codex := f.String("codex", "", "home of Codex")
	days := f.Int("days", 7, "days to report")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 || *days < 1 || *days > 60 {
		return errors.New("invalid arguments")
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
	case "report":
		return report(c, *log, *claude, *codex, *days, out)
	}
	return errors.New("check or report is needed")
}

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
	Compared []schedcheck.Compared `json:"compared"`
	Daily    schedcheck.Daily      `json:"daily"`
	// Unread counts files and lines that could not be used.
	Unread int `json:"unread"`
}

func report(c schedcheck.Config, log, claude, codex string, days int, out io.Writer) error {
	now := time.Now()
	y, m, d := now.Date()
	from := time.Date(y, m, d-days+1, 0, 0, 0, 0, time.Local)
	var r result
	var records []schedcheck.Record
	if log != "" {
		raw, err := os.ReadFile(log)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		for line := range bytes.Lines(raw) {
			var p schedcheck.Record
			if json.Unmarshal(line, &p) != nil || p.At.IsZero() {
				r.Unread++
				continue
			}
			records = append(records, p)
		}
	}
	names := map[string]bool{}
	for _, s := range c.Schedules {
		names[s.Name] = true
	}
	var sessions []schedcheck.Session
	collect := func(root string, claudeLog bool) error {
		if root == "" {
			return nil
		}
		return filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.IsDir() || !strings.HasSuffix(path, ".jsonl") {
				return nil
			}
			if info, err := e.Info(); err != nil || info.ModTime().Before(from) {
				return nil
			}
			s, ok, bad := session(path, claudeLog)
			r.Unread += bad
			if ok && !s.At.Before(from) && (!claudeLog || names[s.Task]) {
				sessions = append(sessions, s)
			}
			return nil
		})
	}
	if err := collect(claude, true); err != nil {
		return err
	}
	if codex != "" {
		if err := collect(filepath.Join(codex, "sessions"), false); err != nil {
			return err
		}
		raw, err := os.ReadFile(filepath.Join(filepath.Dir(c.Folder()), "phase2-codex-runs.jsonl"))
		if err != nil {
			return err
		}
		work, err := schedcheck.Ledger(bytes.NewReader(raw))
		if err != nil {
			return err
		}
		for i := range sessions {
			if s := &sessions[i]; s.Task == schedcheck.CodexTask {
				settle(s, work, now)
			}
		}
	}
	var runs []schedcheck.Actual
	for _, s := range sessions {
		runs = append(runs, s.Actual)
	}
	logged, bad, err := runLog(filepath.Join(c.Folder(), "runlog.jsonl"))
	if err != nil {
		return err
	}
	r.Unread += bad
	r.Compared = schedcheck.Compare(records, runs)
	r.Daily = schedcheck.Summarize(sessions, logged, time.Local)
	e := json.NewEncoder(out)
	e.SetIndent("", " ")
	return e.Encode(r)
}

func session(path string, claude bool) (s schedcheck.Session, ok bool, bad int) {
	h, err := os.Open(path)
	if err != nil {
		return s, false, 1
	}
	defer h.Close()
	if claude {
		s.Actual, ok, err = schedcheck.ClaudeRun(h)
	} else {
		s.Actual, ok, err = schedcheck.CodexRun(h)
	}
	if err != nil || !ok {
		if err != nil {
			bad = 1
		}
		return s, false, bad
	}
	if _, err = h.Seek(0, io.SeekStart); err != nil {
		return s, false, 1
	}
	read := progress.ReadCodex
	if claude {
		read = progress.ReadClaude
	}
	calls, skipped, err := read(bufio.NewReader(h))
	if err != nil {
		return s, false, 1
	}
	s.End = s.At
	for _, c := range calls {
		s.Tokens.Add(schedcheck.Tokens{CacheRead: c.CacheRead, CacheWrite: c.CacheWrite, Input: c.Input, Output: c.Output})
		if c.At.After(s.End) {
			s.End = c.At
		}
	}
	return s, true, skipped
}

// settle takes the outcome of Codex from its ledger by time, which is an
// estimate. A run that may still be going on is left open.
func settle(s *schedcheck.Session, work []schedcheck.Work, now time.Time) {
	for _, w := range work {
		if !w.Start.Before(s.At) && !w.Start.After(s.End) {
			s.Outcome, s.Item = schedcheck.Go, w.Item
			return
		}
	}
	if now.Sub(s.End) > 10*time.Minute {
		s.Outcome = schedcheck.Wait
	}
}

func runLog(path string) (out []schedcheck.Logged, bad int, err error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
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
