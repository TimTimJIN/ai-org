package main

import (
	"ai-org/native/extensions/schedcheck"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const ledgerName = "phase2-codex-runs.jsonl"

var ledgerCase = regexp.MustCompile(`^case-[0-9a-f]{32}$`)
var ledgerItem = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._〜-]{0,63}$`)
var badIdentity = errors.New("invalid identified ledger event")
var invalidEntry = errors.New("invalid Codex ledger entry")

type entry struct {
	Model   string    `json:"model"`
	Event   string    `json:"event"`
	Session string    `json:"session_id"`
	At      time.Time `json:"at"`
	Case    string    `json:"case"`
	Item    string    `json:"item,omitempty"`
	Reason  string    `json:"reason,omitempty"`
	Day     string    `json:"day,omitempty"`
	Minutes *float64  `json:"minutes,omitempty"`
}

func (e entry) valid() bool {
	if e.Model != "Codex" || !uuid.MatchString(e.Session) || !ledgerCase.MatchString(e.Case) || e.At.IsZero() {
		return false
	}
	if e.Day != "" && e.Day != date(e.At) || e.Minutes != nil && (e.Event != "end" || *e.Minutes < 0) {
		return false
	}
	switch e.Event {
	case "start", "end":
		return ledgerItem.MatchString(e.Item) && e.Reason == ""
	case "wait":
		return e.Item == "" && (e.Reason == "busy" || e.Reason == "quota" || e.Reason == "no_work" || e.Reason == "hold")
	case "stop", "decision":
		return e.Item == "" && e.Reason == ""
	}
	return false
}

// A single non-work observation may precede work, even on another case.
func sequence(rows []entry) bool {
	if len(rows) == 0 || !rows[0].valid() || rows[0].Event == "end" {
		return false
	}
	if len(rows) == 1 {
		return true
	}
	if rows[0].Event != "start" {
		if rows[1].At.Before(rows[0].At) || rows[1].Event != "start" {
			return false
		}
		rows = rows[1:]
	}
	if !rows[0].valid() || len(rows) > 2 {
		return false
	}
	if len(rows) == 1 {
		return true
	}
	a, b := rows[0], rows[1]
	return b.valid() && b.Event == "end" && a.Case == b.Case && a.Item == b.Item && !b.At.Before(a.At) && (b.Minutes == nil || *b.Minutes == b.At.Sub(a.At).Minutes())
}

// Keep only the chronological prefix before a subsequent turn. A clock
// reversal makes it impossible to trust that split.
func runRows(rows []entry, s schedcheck.Session) []entry {
	n := len(rows)
	for i, e := range rows {
		if e.At.IsZero() || i > 0 && e.At.Before(rows[i-1].At) {
			return nil
		}
		if !s.Cutoff.IsZero() && !e.At.Before(s.Cutoff) && i < n {
			n = i
		}
	}
	return rows[:n]
}

// The lower bound limits diagnostics only. Matching needs the entire sequence,
// but cannot certify evidence dated later than the scan.
type ledgerWindow struct {
	missing        func(time.Time)
	from, now      time.Time
	unreadable     map[string]bool
	unreadableRows int
}

// A filename is evidence of presence only, never proof of a run.
func fileSession(path string) string {
	name := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(path), ".zst"), ".jsonl")
	if len(name) >= 36 {
		key := name[len(name)-36:]
		if uuid.MatchString(key) && (len(name) == 36 || name[len(name)-37] == '-') {
			return key
		}
	}
	return ""
}

type ledgerData struct {
	window *ledgerWindow
	legacy []schedcheck.Work
	groups map[string][]entry
}

// Never let an explicit but unusable ID fall back to temporal matching.
func (l *ledgerData) add(line []byte) error {
	old, err := schedcheck.Ledger(bytes.NewReader(line))
	if len(bytes.TrimSpace(line)) == 0 {
		return nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(line, &fields) != nil || fields == nil {
		return invalidEntry
	}
	var e entry
	decode := json.Unmarshal(line, &e)
	// Extract the key independently: an invalid time can stop struct decoding before the ID.
	var key string
	keyed := false
	for k := range fields {
		if strings.EqualFold(k, "session_id") {
			keyed = true
			_ = json.Unmarshal(fields[k], &key)
		}
	}
	if keyed {
		if l.groups == nil {
			l.groups = map[string][]entry{}
		}
		d := json.NewDecoder(bytes.NewReader(line))
		d.DisallowUnknownFields()
		if err != nil || decode != nil || d.Decode(&e) != nil || !e.valid() {
			err = badIdentity
			e.Event = ""
		}
		l.groups[key] = append(l.groups[key], e)
		return err
	}
	var legacy struct {
		Model, Event string
		At           time.Time
	}
	if json.Unmarshal(line, &legacy) != nil {
		return invalidEntry
	}
	if e.Model == "Codex" && (e.Event == "wait" || e.Event == "stop" || e.Event == "decision") {
		return badIdentity
	}
	if err != nil || e.Model == "Codex" && e.Event == "start" && (len(old) != 1 || strings.TrimSpace(old[0].Item) == "") {
		return invalidEntry
	}
	l.legacy = append(l.legacy, old...)
	return nil
}

func (l ledgerData) settle(all []schedcheck.Session, daily bool) (unmatched int) {
	if daily {
		for i, w := range l.legacy {
			l.legacy[i].Item = fingerprint(w.Item)
		}
	}
	overlaps := schedcheck.Settle(all, l.legacy)
	counts := map[string]int{}
	for _, s := range all {
		counts[s.Session]++
	}
	groups := map[string][]entry{}
	for key, rows := range l.groups {
		if daily {
			key = fingerprint(key)
		}
		w := l.window
		if counts[key] == 0 || w != nil && w.unreadable[key] {
			for _, e := range rows {
				if !e.valid() || w != nil && (e.At.Before(w.from) || e.At.After(w.now)) {
					continue
				}
				if w != nil && w.unreadable[key] {
					w.unreadableRows++
				} else {
					unmatched++
					if w != nil && w.missing != nil {
						w.missing(e.At)
					}
				}
			}
		}
		groups[key] = rows
	}
	for i := range all {
		s := &all[i]
		// Keep the full moving interval for legacy competition above.
		if s.Task == schedcheck.CodexTask {
			if w := l.window; w != nil && (s.At.After(w.now) || s.Cutoff.After(w.now) || s.Shown.After(w.now) || w.unreadable[s.Session]) {
				s.Outcome, s.Item, s.Shown = "", "", time.Time{}
				continue
			}
			if s.Cutoff.After(s.At) {
				s.Running = false
			}
		}
		rows, ok := groups[s.Session]
		if !ok || s.Task != schedcheck.CodexTask {
			continue
		}
		rows = runRows(rows, *s)
		if rows != nil && len(rows) == 0 {
			continue
		}
		conflict := overlaps[i] != 0
		s.Outcome, s.Item, s.Shown = "", "", time.Time{}
		if conflict || counts[s.Session] != 1 || !sequence(rows) {
			continue
		}
		last := rows[len(rows)-1].At
		if rows[0].At.Before(s.At) || last.After(s.End) || l.window != nil && last.After(l.window.now) {
			continue
		}
		e := rows[0]
		if len(rows) > 1 && rows[1].Event == "start" {
			e = rows[1]
		}
		if e.Event != "start" && (s.Running || !s.Timely(e.At)) {
			continue
		}
		s.Shown = e.At
		switch e.Event {
		case "start":
			s.Outcome, s.Item = schedcheck.Go, e.Item
			if daily {
				s.Item = fingerprint(e.Item)
			}
		case "wait":
			s.Outcome = schedcheck.Wait
		case "stop", "decision":
			s.Outcome = schedcheck.Hold
		}
	}
	return unmatched
}

func record(args []string, now time.Time) error {
	f := flag.NewFlagSet("record", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	config := f.String("config", "", "turn config")
	home := f.String("codex", "", "Codex home")
	task := f.String("codex-task", "", "automation ID")
	e := entry{Model: "Codex", Session: os.Getenv("CODEX_THREAD_ID"), At: now, Day: date(now)}
	f.StringVar(&e.Case, "case", "", "case ID")
	f.StringVar(&e.Event, "event", "", "start, end, wait, stop or decision")
	f.StringVar(&e.Item, "item", "", "work item")
	f.StringVar(&e.Reason, "reason", "", "busy, quota, no_work or hold")
	if f.Parse(args) != nil || f.NArg() != 0 || !e.valid() || *config == "" || *home == "" || !uuid.MatchString(*task) {
		return invalidEntry
	}
	if os.Getenv("CODEX_SESSION_ID") != e.Session {
		return invalidEntry
	}
	c, err := schedcheck.ReadConfig(*config)
	if err != nil {
		return err
	}
	var match string
	err = filepath.WalkDir(filepath.Join(*home, "sessions"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() && strings.HasSuffix(d.Name(), "-"+e.Session+".jsonl") {
			if match != "" {
				return errors.New("ambiguous conversation")
			}
			match = path
		}
		return nil
	})
	if err != nil {
		return err
	}
	if match == "" {
		return errors.New("missing conversation")
	}
	h, err := os.Open(match)
	if err != nil {
		return err
	}
	defer h.Close()
	a, by, _, err := schedcheck.CodexRun(h)
	if err != nil || !a.Cutoff.IsZero() || by != *task || a.Session != e.Session || now.Before(a.At) {
		return errors.New("unverified scheduled conversation")
	}
	if (e.Event == "start" || e.Event == "end") && !codexOwner(c.Data, e.Case) {
		return errors.New("active Codex owner required")
	}
	return appendEntry(filepath.Join(filepath.Dir(c.Folder()), ledgerName), e, a.At)
}

func appendEntry(path string, e entry, began time.Time) error {
	lock, err := lockDaily(path + ".lock")
	if err != nil {
		return err
	}
	defer lock.Close()
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	raw, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	if len(raw) == 0 || raw[len(raw)-1] != '\n' {
		return errors.New("empty or incomplete ledger")
	}
	var l ledgerData
	for line := range bytes.Lines(raw) {
		var row entry
		if l.add(line) != nil || json.Unmarshal(line, &row) != nil || row.At.IsZero() || row.Model == "" || row.Event == "" {
			return invalidEntry
		}
		if row.Session == "" && (row.Event != "start" && row.Event != "end" || strings.TrimSpace(row.Item) == "") {
			return invalidEntry
		}
	}
	for _, events := range l.groups {
		if !sequence(events) {
			return invalidEntry
		}
	}
	rows := l.groups[e.Session]
	if !sequence(append(rows, e)) || e.At.Before(began) || len(rows) > 0 && rows[0].At.Before(began) {
		return errors.New("duplicate or inconsistent ledger event")
	}
	if e.Event == "end" {
		minutes := e.At.Sub(rows[len(rows)-1].At).Minutes()
		e.Minutes = &minutes
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if _, err = f.Write(append(data, '\n')); err != nil {
		return err
	}
	return f.Sync()
}
